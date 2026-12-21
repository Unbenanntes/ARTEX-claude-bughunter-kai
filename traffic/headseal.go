package traffic

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Captured header blocks at rest. exchange_bodies.req_head and resp_head hold
// the Cookie, Authorization and session headers of targets and test accounts,
// so they are sealed with AES-256-GCM under the traffic store key: a random
// 32-byte key kept in PostgreSQL as the secret setting traffic_store_key, itself
// sealed under the panel secret key (db.TrafficStoreKey). Rotating the panel key
// re-seals that one setting and nothing here.
//
// A sealed value is "tenc:v1:<base64(nonce||ciphertext)>" with AAD
// "traffic.exchange_bodies.<column>\x00<exchange id>", so a head copied onto
// another row or column does not open. An empty head stays empty.
//
// Rows recorded before encryption are plaintext and read as such; once a key is
// enabled, a background pass seals them (sealLegacyHeads) and rebuilds their
// full-text entries without credential header values (ftsHead). A sealed value
// that does not open is an error, never returned as-is, and so is a sealed
// value read with no key enabled.
//
// Bodies are not sealed: see docs/operations/backups-and-updates.md.

const headSealPrefix = "tenc:v1:"

type headColumn string

const (
	headReq  headColumn = "req_head"
	headResp headColumn = "resp_head"
)

// headBox seals and opens captured header blocks with one key.
type headBox struct {
	aead cipher.AEAD
}

func newHeadBox(key []byte) (*headBox, error) {
	if len(key) != 32 {
		return nil, errors.New("traffic store key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &headBox{aead: aead}, nil
}

func headAAD(col headColumn, id string) []byte {
	return []byte("traffic.exchange_bodies." + string(col) + "\x00" + id)
}

func isSealedHead(v string) bool { return strings.HasPrefix(v, headSealPrefix) }

func (b *headBox) seal(col headColumn, id, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return headSealPrefix + base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plain), headAAD(col, id))), nil
}

func (b *headBox) open(col headColumn, id, v string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, headSealPrefix))
	n := b.aead.NonceSize()
	if err != nil || len(raw) < n {
		return "", fmt.Errorf("open %s of exchange %s: malformed ciphertext", col, id)
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], headAAD(col, id))
	if err != nil {
		return "", fmt.Errorf("open %s of exchange %s: authentication failed (wrong traffic store key or altered value)", col, id)
	}
	return string(plain), nil
}

// ErrHeadKeyMissing is returned when a sealed header block is read before
// EnableHeadEncryption loaded the traffic store key.
var ErrHeadKeyMissing = errors.New("captured headers are encrypted but no traffic store key is loaded")

// sealHead seals a header block for exchange id. With no key enabled (tests, a
// store opened without the panel database) it is stored as before, in clear.
func (t *Traffic) sealHead(col headColumn, id, plain string) (string, error) {
	b := t.heads.Load()
	if b == nil {
		return plain, nil
	}
	return b.seal(col, id, plain)
}

// openHead returns the plaintext of a stored header block. A legacy plaintext
// value passes through; a sealed one must open under the enabled key.
func (t *Traffic) openHead(col headColumn, id, v string) (string, error) {
	if !isSealedHead(v) {
		return v, nil
	}
	b := t.heads.Load()
	if b == nil {
		return "", ErrHeadKeyMissing
	}
	return b.open(col, id, v)
}

// openHeads opens both header blocks of one exchange in place.
func (t *Traffic) openHeads(id string, req, resp *string) error {
	var err error
	if *req, err = t.openHead(headReq, id, *req); err != nil {
		return err
	}
	*resp, err = t.openHead(headResp, id, *resp)
	return err
}

// sealHeads seals both header blocks of one exchange.
func (t *Traffic) sealHeads(id, req, resp string) (string, string, error) {
	sr, err := t.sealHead(headReq, id, req)
	if err != nil {
		return "", "", fmt.Errorf("seal request head: %w", err)
	}
	ss, err := t.sealHead(headResp, id, resp)
	if err != nil {
		return "", "", fmt.Errorf("seal response head: %w", err)
	}
	return sr, ss, nil
}

// HeadEncryptionEnabled reports whether captured header blocks are sealed.
func (t *Traffic) HeadEncryptionEnabled() bool { return t != nil && t.heads.Load() != nil }

// EnableHeadEncryption loads the traffic store key: from here on every header
// block written is sealed, and sealed blocks open. The key must open the
// newest sealed block already stored, so a store copied from another install,
// or a store key that was lost and regenerated, fails here rather than on every
// read. Plaintext rows left by earlier versions are then sealed in the
// background. Call it once, before the proxy starts.
func (t *Traffic) EnableHeadEncryption(key []byte) error {
	box, err := newHeadBox(key)
	if err != nil {
		return err
	}
	// Only a store that ever had a key enabled can hold sealed heads: a first
	// upgrade skips the check, which would otherwise scan every row.
	if t.metaInt(metaHeadSealVersion) > 0 {
		if err := t.checkHeadKey(box); err != nil {
			return err
		}
	} else if _, err := t.db.Exec(`INSERT OR REPLACE INTO store_meta(key,value) VALUES(?,'1')`, metaHeadSealVersion); err != nil {
		return fmt.Errorf("mark traffic store sealed: %w", err)
	}
	if !t.heads.CompareAndSwap(nil, box) {
		return errors.New("traffic header encryption is already enabled")
	}
	t.reaping.Go(func() { t.sealLegacyHeads(box) })
	return nil
}

func (t *Traffic) checkHeadKey(box *headBox) error {
	var id, req, resp string
	err := t.db.QueryRow(`SELECT id, req_head, resp_head FROM exchange_bodies
WHERE req_head LIKE 'tenc:v1:%' OR resp_head LIKE 'tenc:v1:%' ORDER BY rowid DESC LIMIT 1`).Scan(&id, &req, &resp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check traffic store key: %w", err)
	}
	for _, c := range []struct {
		col headColumn
		v   string
	}{{headReq, req}, {headResp, resp}} {
		if !isSealedHead(c.v) {
			continue
		}
		if _, err := box.open(c.col, id, c.v); err != nil {
			return fmt.Errorf("the traffic store key does not open the stored captured headers (was the traffic directory restored without its database, or traffic_store_key removed?): %w", err)
		}
	}
	return nil
}

// Legacy plaintext migration.

const (
	// metaHeadSealVersion is set the first time a key is enabled: the store may
	// hold sealed heads from then on (format headSealPrefix).
	metaHeadSealVersion = "head_seal_version"
	// metaHeadSealCursor is the exchange_bodies rowid the legacy pass has sealed
	// up to. Rows past it are checked on the next start, so a row written in
	// clear by a run without the key is sealed by the next run with it.
	metaHeadSealCursor = "head_seal_cursor"
	// headSealBatch bounds one locked step of the legacy pass: recording waits
	// on the write lock while it runs.
	headSealBatch = 64
	// headSealPause yields the write lock between batches.
	headSealPause = 20 * time.Millisecond
)

const storeMetaSchema = `CREATE TABLE IF NOT EXISTS store_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);`

func (t *Traffic) metaInt(key string) int64 {
	var v string
	if err := t.db.QueryRow(`SELECT value FROM store_meta WHERE key=?`, key).Scan(&v); err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

type legacyHeadRow struct {
	bodyRowID          int64
	id                 string
	reqHead, respHead  string // as stored, plaintext
	sealedReq, sealedR string
	ftsRowID           sql.NullInt64
	ftsContent         string
}

// sealLegacyHeads seals the plaintext header blocks stored before encryption
// was enabled, a bounded batch at a time, and rebuilds the full-text entry of
// each so the index no longer carries its credential header values. It stops
// when Close is called and resumes from store_meta on the next start.
func (t *Traffic) sealLegacyHeads(box *headBox) {
	cursor := t.metaInt(metaHeadSealCursor)
	total := 0
	for !t.stopping() {
		next, n, err := t.sealLegacyHeadBatch(box, cursor)
		if err != nil {
			slog.Error("[traffic] sealing captured headers recorded before encryption failed; retried on next start", "err", err)
			return
		}
		total += n
		if next == cursor {
			break
		}
		cursor = next
		select {
		case <-t.closed:
		case <-time.After(headSealPause):
		}
	}
	if total > 0 {
		slog.Info("[traffic] sealed captured headers recorded before encryption", "exchanges", total)
	}
}

// sealLegacyHeadBatch seals the plaintext rows among the next headSealBatch
// rows after cursor. It returns the new cursor and how many rows it sealed.
func (t *Traffic) sealLegacyHeadBatch(box *headBox, cursor int64) (int64, int, error) {
	rows, err := t.db.Query(`SELECT b.rowid, b.id, b.req_head, b.resp_head FROM exchange_bodies b
WHERE b.rowid > ? ORDER BY b.rowid LIMIT ?`, cursor, headSealBatch)
	if err != nil {
		return cursor, 0, err
	}
	next := cursor
	var todo []legacyHeadRow
	for rows.Next() {
		var r legacyHeadRow
		if err := rows.Scan(&r.bodyRowID, &r.id, &r.reqHead, &r.respHead); err != nil {
			rows.Close()
			return cursor, 0, err
		}
		next = r.bodyRowID
		if (r.reqHead != "" && !isSealedHead(r.reqHead)) || (r.respHead != "" && !isSealedHead(r.respHead)) {
			todo = append(todo, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return cursor, 0, err
	}
	if next == cursor {
		return cursor, 0, nil
	}
	// Sealing and rebuilding the index text (blob reads, decompression) happen
	// before the write lock; the update below only lands on rows unchanged since.
	for i := range todo {
		r := &todo[i]
		if r.sealedReq, err = sealHeadIfPlain(box, headReq, r.id, r.reqHead); err != nil {
			return cursor, 0, err
		}
		if r.sealedR, err = sealHeadIfPlain(box, headResp, r.id, r.respHead); err != nil {
			return cursor, 0, err
		}
		if t.fts {
			r.ftsRowID, r.ftsContent = t.legacyFTSContent(r)
		}
	}

	t.wmu.Lock()
	defer t.wmu.Unlock()
	tx, err := t.db.Begin()
	if err != nil {
		return cursor, 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op once committed
	sealed := 0
	for _, r := range todo {
		res, err := tx.Exec(`UPDATE exchange_bodies SET req_head=?, resp_head=? WHERE id=? AND rowid=? AND req_head=? AND resp_head=?`,
			r.sealedReq, r.sealedR, r.id, r.bodyRowID, r.reqHead, r.respHead)
		if err != nil {
			return cursor, 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // replaced or deleted meanwhile; whatever is there now was written by this version
		}
		sealed++
		if !t.fts || !r.ftsRowID.Valid {
			continue
		}
		var cur int64
		if err := tx.QueryRow(`SELECT rowid FROM exchanges WHERE id=?`, r.id).Scan(&cur); err != nil || cur != r.ftsRowID.Int64 {
			continue
		}
		// Not indexed yet: the queue indexes the pending text, so replace that.
		res, err = tx.Exec(`UPDATE ex_fts_pending SET content=? WHERE rowid=? AND id=?`, r.ftsContent, cur, r.id)
		if err != nil {
			return cursor, 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM ex_fts WHERE rowid=?`, cur); err != nil {
			return cursor, 0, err
		}
		if _, err := tx.Exec(`INSERT INTO ex_fts(rowid,content) VALUES(?,?)`, cur, r.ftsContent); err != nil {
			return cursor, 0, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO store_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		metaHeadSealCursor, strconv.FormatInt(next, 10)); err != nil {
		return cursor, 0, err
	}
	if err := tx.Commit(); err != nil {
		return cursor, 0, err
	}
	return next, sealed, nil
}

func sealHeadIfPlain(box *headBox, col headColumn, id, v string) (string, error) {
	if v == "" || isSealedHead(v) {
		return v, nil
	}
	return box.seal(col, id, v)
}

// legacyFTSContent rebuilds the full-text text of a legacy row the way the
// recorder writes it now: URL, redacted heads and the body index text.
func (t *Traffic) legacyFTSContent(r *legacyHeadRow) (sql.NullInt64, string) {
	var rowID sql.NullInt64
	var rawURL string
	var reqBody, respBody []byte
	var reqBlob, respBlob string
	err := t.db.QueryRow(`SELECT e.rowid, e.url, b.req_body, COALESCE(b.req_blob,''), b.resp_body, COALESCE(b.resp_blob,'')
FROM exchange_bodies b JOIN exchanges e ON e.id=b.id WHERE b.id=?`, r.id).Scan(&rowID, &rawURL, &reqBody, &reqBlob, &respBody, &respBlob)
	if err != nil {
		return sql.NullInt64{}, ""
	}
	reqHeader, respHeader := archiveBodyHeaders(ArchiveExchange{ReqHead: r.reqHead, RespHead: r.respHead})
	reqIdx, err := t.archiveIndex(storedBody{inline: reqBody, hash: reqBlob}, reqHeader)
	if err != nil {
		reqIdx = ""
	}
	respIdx, err := t.archiveIndex(storedBody{inline: respBody, hash: respBlob}, respHeader)
	if err != nil {
		respIdx = ""
	}
	return rowID, strings.Join([]string{rawURL, ftsHead(r.reqHead), reqIdx, ftsHead(r.respHead), respIdx}, "\n")
}

// Full-text text of a header block.

// ftsHead is the text a header block contributes to the full-text index: the
// block with the values of credential headers dropped. The index is a
// trigram index over the text, from which the text can be read back, so
// indexing these values would undo sealing the heads. Header names, the
// request and status lines, and every other header value stay searchable;
// Cookie and Set-Cookie keep their cookie names.
func ftsHead(head string) string {
	if head == "" {
		return ""
	}
	lines := strings.Split(head, "\n")
	changed := false
	for i, line := range lines {
		colon := strings.IndexByte(line, ':')
		if i == 0 || colon <= 0 {
			continue // request or status line, or not a header
		}
		name := strings.TrimSpace(line[:colon])
		if !credentialHeader(name) {
			continue
		}
		lines[i] = name + ": " + redactedHeaderValue(name, line[colon+1:])
		changed = true
	}
	if !changed {
		return head
	}
	return strings.Join(lines, "\n")
}

const redactedValue = "[redacted]"

func redactedHeaderValue(name, value string) string {
	switch strings.ToLower(name) {
	case "cookie":
		var names []string
		for part := range strings.SplitSeq(value, ";") {
			if k, _, ok := strings.Cut(part, "="); ok && strings.TrimSpace(k) != "" {
				names = append(names, strings.TrimSpace(k)+"="+redactedValue)
			}
		}
		if len(names) == 0 {
			return redactedValue
		}
		return strings.Join(names, "; ")
	case "set-cookie":
		first, _, _ := strings.Cut(value, ";")
		if k, _, ok := strings.Cut(first, "="); ok && strings.TrimSpace(k) != "" {
			return strings.TrimSpace(k) + "=" + redactedValue
		}
		return redactedValue
	case "authorization", "proxy-authorization":
		// Keep the scheme (Basic, Bearer, Digest, ...): it says what kind of
		// credential the request carried without carrying it.
		v := strings.TrimSpace(value)
		if scheme, _, ok := strings.Cut(v, " "); ok && scheme != "" && len(scheme) <= 32 {
			return scheme + " " + redactedValue
		}
		return redactedValue
	}
	return redactedValue
}

// credentialHeader reports whether a header carries a credential: cookies,
// authorization, and the API key, token, session, secret and password headers
// applications invent.
func credentialHeader(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "cookie", "set-cookie", "cookie2", "set-cookie2", "authorization", "proxy-authorization":
		return true
	case "www-authenticate", "proxy-authenticate":
		return false // a challenge, not a credential: stays searchable
	}
	for _, s := range []string{"token", "secret", "passw", "session", "apikey", "api-key", "api_key", "auth", "credential", "signature", "csrf", "xsrf"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}
