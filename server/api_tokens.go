package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/server/perm"
)

// Scoped API tokens (security review L7). An operator creates a named token
// with one scope (perm.TokenScopes) for a client that should not hold a full
// operator session: the browser extension gets traffic:ingest, a read-only
// MCP client gets read. The token is shown once at creation; the database
// keeps only its SHA-256 (api_tokens, fork migration 0003). A token acts for
// the user who created it, is refused while that user is disabled, and is
// revoked by deleting it. Its scope is enforced by requirePerm on every
// authenticated route; it is never accepted from a cookie (authenticate),
// cannot sign out, change a password or manage API tokens.
//
// Tokens are "artex_pat_" plus 32 random bytes in unpadded base64url. The
// prefix tells them apart from session JWTs (which start with "eyJ") and
// makes a leaked token easy to find with a secret scanner.

const (
	apiTokenPrefix = "artex_pat_"
	apiTokenRandom = 32
	// apiTokenLen is the length of every token this server issues.
	apiTokenLen = len(apiTokenPrefix) + (apiTokenRandom*8+5)/6
)

// apiTokenStore is the part of *db.DB that backs API tokens. A field on
// Server so tests can run without PostgreSQL.
type apiTokenStore interface {
	CreateAPIToken(userID int64, name, scope, hash string) (*db.APIToken, error)
	ListAPITokens() ([]db.APIToken, error)
	GetAPITokenByHash(hash string) (*db.APIToken, error)
	TouchAPIToken(id int64) (bool, error)
	DeleteAPIToken(id int64) (bool, error)
}

func (s *Server) apiTokenStore() apiTokenStore {
	if s.apiTokens != nil {
		return s.apiTokens
	}
	if s.m != nil && s.m.pg != nil {
		return s.m.pg
	}
	return nil
}

// isAPIToken reports whether tok has the API token shape. Anything else is
// read as a session JWT.
func isAPIToken(tok string) bool {
	return strings.HasPrefix(tok, apiTokenPrefix)
}

// newAPIToken returns a fresh token and its stored hash.
func newAPIToken() (token, hash string, err error) {
	buf := make([]byte, apiTokenRandom)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token = apiTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	return token, apiTokenHash(token), nil
}

// apiTokenHash is the hex SHA-256 of tok. A plain hash is enough: the token
// carries 256 random bits, so there is nothing to brute-force.
func apiTokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// wellFormedAPIToken reports whether tok could be one this server issued, so
// a malformed value is refused without a database read.
func wellFormedAPIToken(tok string) bool {
	if len(tok) != apiTokenLen || !isAPIToken(tok) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(tok[len(apiTokenPrefix):])
	return err == nil
}

// principalForAPIToken returns the principal of an API token: its user, its
// scope and AuthAPIToken. A missing token, or one whose user is disabled,
// gets errInvalidSession; a store error is returned as it is (503).
func (s *Server) principalForAPIToken(tok string) (Principal, error) {
	if !wellFormedAPIToken(tok) {
		return Principal{}, errInvalidSession
	}
	hash := apiTokenHash(tok)
	now := time.Now()
	if p, ok := s.apiTokCache.fresh(hash, now); ok {
		return p, nil
	}
	store := s.apiTokenStore()
	if store == nil {
		return Principal{}, errNoSessionStore
	}
	gen := s.apiTokCache.generation()
	row, err := store.GetAPITokenByHash(hash)
	if err != nil {
		logSessionStoreError("api token lookup", err)
		return Principal{}, err
	}
	if row == nil || row.UserDisabled || !perm.ValidTokenScope(perm.Scope(row.Scope)) {
		return Principal{}, errInvalidSession
	}
	if s.apiTokCache.touchDue(hash, now) {
		if ok, err := store.TouchAPIToken(row.ID); err != nil {
			s.apiTokCache.forget(hash)
			logSessionStoreError("api token touch", err)
			return Principal{}, err
		} else if !ok { // deleted since the read
			s.apiTokCache.forget(hash)
			return Principal{}, errInvalidSession
		}
	}
	p := Principal{
		UserID:     row.UserID,
		Username:   row.Username,
		Method:     AuthAPIToken,
		Scope:      perm.Scope(row.Scope),
		APITokenID: row.ID,
		IssuedAt:   row.CreatedAt,
	}
	s.apiTokCache.remember(hash, p, gen, now)
	return p, nil
}

// apiTokenCache trusts a token found valid for sessionRecheck without another
// read, and writes last_used_at at most once per sessionTouchInterval, as
// sessionCache does for sessions. A deletion in this process bumps gen and
// drops every entry; one made by another process takes effect within
// sessionRecheck.
type apiTokenCache struct {
	mu      sync.Mutex
	gen     uint64
	entries map[string]apiTokenCacheEntry // by token hash
}

type apiTokenCacheEntry struct {
	p           Principal
	activeUntil time.Time
	touched     time.Time
}

func (c *apiTokenCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *apiTokenCache) fresh(hash string, now time.Time) (Principal, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[hash]
	if !ok || !now.Before(e.activeUntil) {
		return Principal{}, false
	}
	return e.p, true
}

func (c *apiTokenCache) touchDue(hash string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[hash]
	if ok && now.Sub(e.touched) < sessionTouchInterval {
		return false
	}
	e.touched = now
	c.put(hash, e)
	return true
}

func (c *apiTokenCache) remember(hash string, p Principal, gen uint64, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	e := c.entries[hash]
	e.p, e.activeUntil = p, now.Add(sessionRecheck)
	c.put(hash, e)
}

// put stores e; c.mu is held. A full cache is emptied: at worst every token
// is read and touched once more.
func (c *apiTokenCache) put(hash string, e apiTokenCacheEntry) {
	if c.entries == nil || len(c.entries) >= sessionCacheMax {
		c.entries = make(map[string]apiTokenCacheEntry)
	}
	c.entries[hash] = e
}

func (c *apiTokenCache) forget(hash string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, hash)
}

// revokedAll drops every entry and bumps gen, after a token was deleted.
func (c *apiTokenCache) revokedAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.entries = nil
}

// sessionPrincipal returns the request's principal when it is a session, not
// an API token. Token management, logout and change-password need one.
func sessionPrincipal(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := requestPrincipal(r)
	if !ok {
		writeErr(w, 401, "Unauthorized")
		return Principal{}, false
	}
	if p.Method == AuthAPIToken {
		writeErr(w, 403, "API tokens cannot manage API tokens; sign in to the console")
		return Principal{}, false
	}
	return p, true
}

// apiTokenStoreOr503 returns the token store or answers 503.
func (s *Server) apiTokenStoreOr503(w http.ResponseWriter) apiTokenStore {
	store := s.apiTokenStore()
	if store == nil {
		writeErr(w, 503, errDataSourceUnavailable)
	}
	return store
}

// GET /api/api-tokens — every API token: id, name, scope, user, created and
// last used. Never the token or its hash.
func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := sessionPrincipal(w, r); !ok {
		return
	}
	store := s.apiTokenStoreOr503(w)
	if store == nil {
		return
	}
	rows, err := store.ListAPITokens()
	if err != nil {
		logSessionStoreError("listing api tokens", err)
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"tokens": rows, "scopes": perm.TokenScopes})
}

// POST /api/api-tokens {name, scope} — creates a token for the signed-in user
// and answers 201 with the token itself, the only time it is shown.
func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	p, ok := sessionPrincipal(w, r)
	if !ok {
		return
	}
	var req struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, "Invalid request format")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := db.ValidAPITokenName(req.Name); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !perm.ValidTokenScope(perm.Scope(req.Scope)) {
		writeErr(w, 400, "Unknown scope")
		return
	}
	if p.UserID == 0 {
		writeErr(w, 403, "This session has no user to create a token for")
		return
	}
	store := s.apiTokenStoreOr503(w)
	if store == nil {
		return
	}
	tok, hash, err := newAPIToken()
	if err != nil {
		writeErr(w, 500, "Token generation failed")
		return
	}
	row, err := store.CreateAPIToken(p.UserID, req.Name, req.Scope, hash)
	if err != nil {
		if errors.Is(err, db.ErrUserDisabled) {
			writeErr(w, 403, "Account is disabled")
			return
		}
		if errors.Is(err, db.ErrAPITokenInvalid) {
			writeErr(w, 400, err.Error())
			return
		}
		logSessionStoreError("creating an api token", err)
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, map[string]any{"token": tok, "api_token": row})
}

// DELETE /api/api-tokens/{id} — revokes a token: 204, or 404 when there is
// none. Requests already admitted with it finish; streams opened with it end
// at their next session check.
func (s *Server) deleteAPIToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := sessionPrincipal(w, r); !ok {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "Invalid token id")
		return
	}
	store := s.apiTokenStoreOr503(w)
	if store == nil {
		return
	}
	deleted, err := store.DeleteAPIToken(id)
	if err != nil {
		logSessionStoreError("deleting an api token", err)
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	s.apiTokCache.revokedAll()
	if !deleted {
		writeErr(w, 404, "API token not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
