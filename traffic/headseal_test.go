package traffic

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	sealCookie = "sid=cookie-secret-4711"
	sealBearer = "Bearer bearer-secret-0815"
	sealSetCk  = "sess=setcookie-secret-42; Path=/; HttpOnly"
)

func headKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

// recordSecretFlow records one exchange whose heads carry credentials and a
// harmless custom header, and returns its id.
func recordSecretFlow(t *testing.T, tr *Traffic, host string) string {
	t.Helper()
	f := newFlow(host, "POST", "/login", []byte(`{"u":"alice"}`), []byte(`{"ok":true}`))
	f.Request.Header.Set("Cookie", sealCookie)
	f.Request.Header.Set("Authorization", sealBearer)
	f.Request.Header.Set("X-Harmless", "plainmarker-header")
	f.Response.Header.Set("Set-Cookie", sealSetCk)
	tr.record(f)
	if tr.ftsq != nil {
		tr.ftsq.wait()
	}
	var id string
	if err := tr.db.QueryRow(`SELECT id FROM exchanges WHERE host=? ORDER BY rowid DESC LIMIT 1`, host).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func storedHeads(t *testing.T, tr *Traffic, id string) (string, string) {
	t.Helper()
	var req, resp string
	if err := tr.db.QueryRow(`SELECT req_head, resp_head FROM exchange_bodies WHERE id=?`, id).Scan(&req, &resp); err != nil {
		t.Fatal(err)
	}
	return req, resp
}

func bodySearch(t *testing.T, tr *Traffic, term string) int {
	t.Helper()
	_, total, err := tr.Page(PageQuery{Body: term, RespMin: -1, RespMax: -1}, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return total
}

func assertNoSecretAtRest(t *testing.T, req, resp string) {
	t.Helper()
	for _, s := range []string{"cookie-secret-4711", "bearer-secret-0815", "setcookie-secret-42", "plainmarker-header"} {
		if strings.Contains(req+resp, s) {
			t.Fatalf("plaintext %q stored in a sealed head", s)
		}
	}
}

func TestHeadSealRoundTrip(t *testing.T) {
	tr, _ := openTraffic(t)
	if err := tr.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	id := recordSecretFlow(t, tr, "seal.example")

	req, resp := storedHeads(t, tr, id)
	if !isSealedHead(req) || !isSealedHead(resp) {
		t.Fatalf("heads not sealed at rest: %q / %q", req, resp)
	}
	assertNoSecretAtRest(t, req, resp)

	gotReq, gotResp, err := tr.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Cookie: " + sealCookie, "Authorization: " + sealBearer, "X-Harmless: plainmarker-header"} {
		if !strings.Contains(gotReq, want) {
			t.Fatalf("Get request lacks %q:\n%s", want, gotReq)
		}
	}
	if !strings.Contains(gotResp, "Set-Cookie: "+sealSetCk) {
		t.Fatalf("Get response lacks Set-Cookie:\n%s", gotResp)
	}

	// Evidence binding reads the heads in clear.
	var ev EvidenceExchange
	if err := tr.ReadEvidence(t.Context(), []string{id}, func(e EvidenceExchange) error {
		ev = e
		_, _ = io.Copy(io.Discard, e.Request)
		_, _ = io.Copy(io.Discard, e.Response)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ev.ReqHead, sealCookie) || !strings.Contains(ev.RespHead, sealSetCk) {
		t.Fatalf("evidence heads not opened: %q / %q", ev.ReqHead, ev.RespHead)
	}

	// HAR export carries the opened headers.
	doc, _, err := tr.ExportHAR(PageQuery{Host: "seal.example", RespMin: -1, RespMax: -1}, HARExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Log.Entries) != 1 || findHeaderValue(doc.Log.Entries[0].Request.Headers, "Authorization") != sealBearer {
		t.Fatalf("HAR export lacks the opened Authorization header: %+v", doc.Log.Entries)
	}

	// Passive analysis sees the opened heads (it fingerprints the actor by them).
	if _, err := tr.Surface(t.Context(), "seal.example", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Signals(t.Context(), "seal.example", 10); err != nil {
		t.Fatal(err)
	}

	// Full-text search: header names and other values stay searchable,
	// credential values are not in the index.
	if n := bodySearch(t, tr, "plainmarker-header"); n != 1 {
		t.Fatalf("search for a harmless header value found %d, want 1", n)
	}
	if n := bodySearch(t, tr, "Authorization: Bearer"); n != 1 {
		t.Fatalf("search for the Authorization scheme found %d, want 1", n)
	}
	for _, s := range []string{"cookie-secret-4711", "bearer-secret-0815", "setcookie-secret-42"} {
		if n := bodySearch(t, tr, s); n != 0 {
			t.Fatalf("credential header value %q is in the full-text index", s)
		}
	}
}

func TestHeadSealReplayRecordsSealed(t *testing.T) {
	// A replay is recorded through writeViews like any capture; the replayed
	// request is rebuilt from Get, which must yield a parseable head.
	tr, _ := openTraffic(t)
	if err := tr.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	id := recordSecretFlow(t, tr, "replay.example")
	reqRaw, _, err := tr.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	_, headers := parseStoredRequestHead(reqRaw)
	if findHeaderValue(headers, "Cookie") != sealCookie {
		t.Fatalf("replay source head does not parse: %q", reqRaw)
	}
}

func TestHeadSealLegacyPlaintextRowsReadableAndMigrated(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	legacy := recordSecretFlow(t, tr, "legacy.example")
	req, _ := storedHeads(t, tr, legacy)
	if isSealedHead(req) || !strings.Contains(req, "cookie-secret-4711") {
		t.Fatalf("without a key the head should be stored as before, got %q", req)
	}
	if n := bodySearch(t, tr, "plainmarker-header"); n != 1 {
		t.Fatalf("legacy row not searchable: %d", n)
	}
	tr.Close()

	// Legacy rows read as-is under a key, before the migration touches them.
	tr, err = Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	box, err := newHeadBox(headKey(t))
	if err != nil {
		t.Fatal(err)
	}
	tr.heads.Store(box)
	if r, _, err := tr.Get(legacy); err != nil || !strings.Contains(r, sealCookie) {
		t.Fatalf("legacy plaintext row unreadable under a key: %v %q", err, r)
	}
	tr.heads.Store(nil)
	tr.Close()

	// Enabling the key seals the legacy rows in the background and rebuilds
	// their full-text entries without credential values.
	key := headKey(t)
	tr, err = Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if err := tr.EnableHeadEncryption(key); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		req, resp := storedHeads(t, tr, legacy)
		if isSealedHead(req) && isSealedHead(resp) {
			assertNoSecretAtRest(t, req, resp)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("legacy heads were not sealed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r, _, err := tr.Get(legacy); err != nil || !strings.Contains(r, sealCookie) {
		t.Fatalf("migrated row unreadable: %v %q", err, r)
	}
	if n := bodySearch(t, tr, "plainmarker-header"); n != 1 {
		t.Fatalf("migrated row no longer searchable by a harmless header: %d", n)
	}
	if n := bodySearch(t, tr, `"ok":true`); n != 1 {
		t.Fatalf("migrated row no longer searchable by body: %d", n)
	}
	if n := bodySearch(t, tr, "cookie-secret-4711"); n != 0 {
		t.Fatalf("migrated row still has its cookie value in the full-text index")
	}
	if c := tr.metaInt(metaHeadSealCursor); c == 0 {
		t.Fatal("migration cursor not recorded")
	}
	// A row recorded after the migration is sealed directly.
	fresh := recordSecretFlow(t, tr, "fresh.example")
	if r, _ := storedHeads(t, tr, fresh); !isSealedHead(r) {
		t.Fatal("new row not sealed")
	}
}

func TestHeadSealWrongKeyFailsClosed(t *testing.T) {
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	id := recordSecretFlow(t, tr, "wrong.example")
	tr.Close()

	tr, err = Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	// The startup check refuses a key that does not open the stored heads.
	if err := tr.EnableHeadEncryption(headKey(t)); err == nil {
		t.Fatal("a wrong traffic store key was accepted")
	}
	if tr.HeadEncryptionEnabled() {
		t.Fatal("a refused key was left enabled")
	}
	// No key: a sealed head is an error, never the ciphertext.
	if _, _, err := tr.Get(id); !errors.Is(err, ErrHeadKeyMissing) {
		t.Fatalf("Get without a key: %v", err)
	}
	// A wrong key that slipped past the check still fails every reader.
	box, _ := newHeadBox(headKey(t))
	tr.heads.Store(box)
	if r, p, err := tr.Get(id); err == nil {
		t.Fatalf("Get with a wrong key returned %q / %q", r, p)
	}
	if _, _, err := tr.ExportHAR(PageQuery{Host: "wrong.example", RespMin: -1, RespMax: -1}, HARExportOptions{}); err == nil {
		t.Fatal("HAR export with a wrong key succeeded")
	}
	if err := tr.ReadEvidence(t.Context(), []string{id}, func(EvidenceExchange) error { return nil }); err == nil {
		t.Fatal("evidence read with a wrong key succeeded")
	}
	if _, err := tr.Signals(t.Context(), "wrong.example", 10); err == nil {
		t.Fatal("signal scan with a wrong key succeeded")
	}
	if _, err := tr.ExportHosts([]string{"wrong.example"}, t.TempDir()); err == nil {
		t.Fatal("archive export with a wrong key succeeded")
	}
}

func TestHeadSealBoundToRowAndColumn(t *testing.T) {
	tr, _ := openTraffic(t)
	if err := tr.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	a := recordSecretFlow(t, tr, "a.example")
	b := recordSecretFlow(t, tr, "b.example")
	reqA, _ := storedHeads(t, tr, a)
	if _, err := tr.db.Exec(`UPDATE exchange_bodies SET req_head=? WHERE id=?`, reqA, b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tr.Get(b); err == nil {
		t.Fatal("a head moved onto another exchange opened")
	}
	if _, err := tr.db.Exec(`UPDATE exchange_bodies SET resp_head=? WHERE id=?`, reqA, a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tr.Get(a); err == nil {
		t.Fatal("a request head moved into the response column opened")
	}
}

func TestHeadSealArchiveAcrossKeys(t *testing.T) {
	src, _ := openTraffic(t)
	if err := src.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	id := recordSecretFlow(t, src, "arch.example")
	out := filepath.Join(t.TempDir(), "traffic")
	if n, err := src.ExportHosts([]string{"arch.example"}, out); err != nil || n != 1 {
		t.Fatalf("export: %d %v", n, err)
	}
	dst, _ := openTraffic(t)
	if err := dst.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	if n, err := dst.ImportArchive(out); err != nil || n != 1 {
		t.Fatalf("import: %d %v", n, err)
	}
	req, resp := storedHeads(t, dst, id)
	if !isSealedHead(req) || !isSealedHead(resp) {
		t.Fatal("imported heads not sealed")
	}
	assertNoSecretAtRest(t, req, resp)
	if r, _, err := dst.Get(id); err != nil || !strings.Contains(r, sealCookie) {
		t.Fatalf("imported row unreadable: %v %q", err, r)
	}
	if n := bodySearch(t, dst, "bearer-secret-0815"); n != 0 {
		t.Fatal("imported credential value is in the full-text index")
	}
}

func TestHeadSealHARImport(t *testing.T) {
	src, _ := openTraffic(t)
	recordSecretFlow(t, src, "har.example")
	doc, _, err := src.ExportHAR(PageQuery{Host: "har.example", RespMin: -1, RespMax: -1}, HARExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := openTraffic(t)
	if err := dst.EnableHeadEncryption(headKey(t)); err != nil {
		t.Fatal(err)
	}
	res, err := dst.ImportHAR(raw, HARImportOptions{})
	if err != nil || res.Imported != 1 {
		t.Fatalf("HAR import: %+v %v", res, err)
	}
	var id string
	if err := dst.db.QueryRow(`SELECT id FROM exchanges`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	req, resp := storedHeads(t, dst, id)
	if !isSealedHead(req) || !isSealedHead(resp) {
		t.Fatal("HAR-imported heads not sealed")
	}
	if r, _, err := dst.Get(id); err != nil || !strings.Contains(r, sealBearer) {
		t.Fatalf("HAR-imported row unreadable: %v %q", err, r)
	}
}

func TestFTSHeadRedactsCredentialValues(t *testing.T) {
	head := "GET /x HTTP/1.1\nHost: a.example\nCookie: a=1; b=2\nAuthorization: Basic dXNlcjpwYXNz\nX-Api-Key: k123\nX-CSRF-Token: c456\nWWW-Authenticate: Basic realm=\"x\"\nAccept: */*\n"
	got := ftsHead(head)
	for _, leak := range []string{"=1", "=2", "dXNlcjpwYXNz", "k123", "c456"} {
		if strings.Contains(got, leak) {
			t.Fatalf("ftsHead kept %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"GET /x HTTP/1.1", "Host: a.example", "Cookie: a=[redacted]; b=[redacted]", "Authorization: Basic [redacted]", "X-Api-Key: [redacted]", "WWW-Authenticate: Basic realm=\"x\"", "Accept: */*"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("ftsHead dropped %q:\n%s", keep, got)
		}
	}
	if ftsHead("HTTP 200\nSet-Cookie: s=v; Path=/\n") != "HTTP 200\nSet-Cookie: s=[redacted]\n" {
		t.Fatalf("Set-Cookie: %q", ftsHead("HTTP 200\nSet-Cookie: s=v; Path=/\n"))
	}
}

func TestHeadBoxRejectsTamperedValue(t *testing.T) {
	box, err := newHeadBox(headKey(t))
	if err != nil {
		t.Fatal(err)
	}
	v, err := box.seal(headReq, "1-0001", "GET / HTTP/1.1\nCookie: x\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := box.open(headReq, "1-0001", v); err != nil || got != "GET / HTTP/1.1\nCookie: x\n" {
		t.Fatalf("round trip: %q %v", got, err)
	}
	raw := []byte(v)
	raw[len(raw)-3] ^= 1
	if _, err := box.open(headReq, "1-0001", string(raw)); err == nil {
		t.Fatal("tampered value opened")
	}
	if e, _ := box.seal(headReq, "1-0001", ""); e != "" {
		t.Fatal("empty head should stay empty")
	}
	if !bytes.HasPrefix([]byte(v), []byte(headSealPrefix)) {
		t.Fatal("missing version prefix")
	}
}
