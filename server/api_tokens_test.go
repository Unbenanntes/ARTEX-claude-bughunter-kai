package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/server/perm"
)

// memAPITokens is an in-memory apiTokenStore over a memSessions user table.
type memAPITokens struct {
	mu      sync.Mutex
	users   *memSessions
	rows    map[string]*db.APIToken // by hash
	next    int64
	touches int
	err     error
}

func newMemAPITokens(users *memSessions) *memAPITokens {
	return &memAPITokens{users: users, rows: map[string]*db.APIToken{}}
}

func (m *memAPITokens) CreateAPIToken(userID int64, name, scope, hash string) (*db.APIToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.users.mu.Lock()
	u := m.users.userByID(userID)
	m.users.mu.Unlock()
	if u == nil || u.DisabledAt != nil {
		return nil, db.ErrUserDisabled
	}
	m.next++
	row := &db.APIToken{ID: m.next, UserID: userID, Username: u.Username, Name: name, Scope: scope, CreatedAt: time.Now()}
	m.rows[hash] = row
	c := *row
	return &c, nil
}

func (m *memAPITokens) ListAPITokens() ([]db.APIToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []db.APIToken{}
	for _, r := range m.rows {
		out = append(out, *r)
	}
	return out, m.err
}

func (m *memAPITokens) GetAPITokenByHash(hash string) (*db.APIToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	r, ok := m.rows[hash]
	if !ok {
		return nil, nil
	}
	c := *r
	m.users.mu.Lock()
	u := m.users.userByID(r.UserID)
	m.users.mu.Unlock()
	c.UserDisabled = u == nil || u.DisabledAt != nil
	return &c, nil
}

func (m *memAPITokens) TouchAPIToken(id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	for _, r := range m.rows {
		if r.ID == id {
			now := time.Now()
			r.LastUsedAt = &now
			m.touches++
			return true, nil
		}
	}
	return false, nil
}

func (m *memAPITokens) DeleteAPIToken(id int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return false, m.err
	}
	for h, r := range m.rows {
		if r.ID == id {
			delete(m.rows, h)
			return true, nil
		}
	}
	return false, nil
}

// apiTokenTestServer is a server without a database with a session token for
// ARTEX and an in-memory API token store.
func apiTokenTestServer(t *testing.T) (*Server, string, *memAPITokens) {
	t.Helper()
	s, tok := cookieTestServer(t)
	store := newMemAPITokens(s.sessions.(*memSessions))
	s.apiTokens = store
	return s, tok, store
}

// tokenRoutes is a route table with the routes the scope tests need, each
// answering 204, behind requireAuth and requirePerm as in production.
func tokenRoutes(s *Server) http.Handler {
	mux := newAPIMux()
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }
	for _, p := range []string{
		"GET /api/tasks",
		"POST /api/tasks",
		"GET /api/tasks/{id}",
		"DELETE /api/tasks/{id}",
		"GET /api/tasks/{id}/credentials",
		"POST /api/traffic/ingest",
		"GET /api/traffic/stream",
		"POST /api/exploration/findings/{id}/retests",
		"POST /api/mcp",
		"GET /api/me",
	} {
		s.handle(mux, p, perm.Authenticated, ok)
	}
	s.handle(mux, "GET /api/api-tokens", perm.Authenticated, s.listAPITokens)
	s.handle(mux, "POST /api/api-tokens", perm.Authenticated, s.createAPIToken)
	s.handle(mux, "DELETE /api/api-tokens/{id}", perm.Authenticated, s.deleteAPIToken)
	s.handle(mux, "GET /api/auth/status", perm.Public, ok)
	return s.requireAuth(s.requirePerm(mux))
}

// createToken creates an API token through the API with the session token.
func createToken(t *testing.T, h http.Handler, session, name, scope string) (string, int64) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name, "scope": scope})
	r := httptest.NewRequest("POST", "/api/api-tokens", strings.NewReader(string(body)))
	r.Header.Set("Authorization", "Bearer "+session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("create %s token: status=%d body=%s", scope, rec.Code, rec.Body.String())
	}
	var out struct {
		Token    string `json:"token"`
		APIToken struct {
			ID    int64  `json:"id"`
			Name  string `json:"name"`
			Scope string `json:"scope"`
		} `json:"api_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^artex_pat_[A-Za-z0-9_-]{43}$`).MatchString(out.Token) || out.APIToken.Scope != scope || out.APIToken.Name != name {
		t.Fatalf("created %+v", out)
	}
	return out.Token, out.APIToken.ID
}

func bearer(method, path, tok string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	return r
}

// Each scope reaches exactly its routes; a session reaches all of them.
func TestAPITokenScopeMatrix(t *testing.T) {
	s, session, _ := apiTokenTestServer(t)
	h := tokenRoutes(s)
	tokens := map[string]string{"session": session}
	for _, sc := range perm.TokenScopes {
		tokens[string(sc)], _ = createToken(t, h, session, "t-"+string(sc), string(sc))
	}
	type req struct{ method, path string }
	allowed := map[string][]req{
		"read": {{"GET", "/api/tasks"}, {"HEAD", "/api/tasks"}, {"GET", "/api/tasks/1"}, {"GET", "/api/traffic/stream"}, {"GET", "/api/me"}},
		"mcp": {{"GET", "/api/tasks"}, {"HEAD", "/api/tasks"}, {"GET", "/api/tasks/1"}, {"GET", "/api/traffic/stream"}, {"GET", "/api/me"},
			{"POST", "/api/tasks"}, {"POST", "/api/exploration/findings/7/retests"}},
		"traffic:ingest": {{"POST", "/api/traffic/ingest"}},
	}
	all := []req{
		{"GET", "/api/tasks"}, {"HEAD", "/api/tasks"}, {"POST", "/api/tasks"}, {"GET", "/api/tasks/1"}, {"DELETE", "/api/tasks/1"},
		{"GET", "/api/tasks/1/credentials"}, {"POST", "/api/traffic/ingest"}, {"GET", "/api/traffic/stream"},
		{"POST", "/api/exploration/findings/7/retests"}, {"POST", "/api/mcp"}, {"GET", "/api/me"},
	}
	for who, tok := range tokens {
		for _, rq := range all {
			want := 204
			if who != "session" {
				want = 403
				for _, a := range allowed[who] {
					if a == rq {
						want = 204
					}
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bearer(rq.method, rq.path, tok))
			if rec.Code != want {
				t.Errorf("%s: %s %s = %d, want %d (%s)", who, rq.method, rq.path, rec.Code, want, strings.TrimSpace(rec.Body.String()))
			}
		}
		// Token management needs a session (the session itself is not
		// tried here: its DELETE would revoke a token under test); public
		// routes stay public.
		for _, rq := range []req{{"GET", "/api/api-tokens"}, {"POST", "/api/api-tokens"}, {"DELETE", "/api/api-tokens/1"}} {
			if who == "session" {
				break
			}
			rec := httptest.NewRecorder()
			r := bearer(rq.method, rq.path, tok)
			if rq.method == "POST" {
				r = httptest.NewRequest("POST", rq.path, strings.NewReader(`{"name":"x","scope":"read"}`))
				r.Header.Set("Authorization", "Bearer "+tok)
			}
			h.ServeHTTP(rec, r)
			if rec.Code != 403 {
				t.Errorf("%s: %s %s = %d, want 403", who, rq.method, rq.path, rec.Code)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer("GET", "/api/auth/status", tok))
		if rec.Code != 204 {
			t.Errorf("%s: public route = %d", who, rec.Code)
		}
	}
	// An API token cannot sign out (change-password needs PostgreSQL; see
	// TestCookieCSRFThroughRealMux).
	for _, sc := range perm.TokenScopes {
		rec := httptest.NewRecorder()
		s.authLogout(rec, bearer("POST", "/api/auth/logout", tokens[string(sc)]))
		if rec.Code != 403 {
			t.Errorf("%s token logout: status=%d, want 403", sc, rec.Code)
		}
	}
}

// The scope rules name real routes: if a route the MCP server or the
// extension needs is renamed, this fails instead of the client.
func TestAPITokenScopesMatchRouteTable(t *testing.T) {
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef")}
	mux := s.apiRoutes()
	counts := map[perm.Scope]int{}
	for pattern := range mux.perms {
		method, _, _ := strings.Cut(pattern, " ")
		for _, sc := range perm.TokenScopes {
			if sc.Allows(method, pattern) {
				counts[sc]++
			}
		}
	}
	if counts[perm.ScopeTrafficIngest] != 1 || !perm.ScopeTrafficIngest.Allows("POST", "POST /api/traffic/ingest") {
		t.Errorf("traffic:ingest allows %d routes, want exactly POST /api/traffic/ingest", counts[perm.ScopeTrafficIngest])
	}
	if counts[perm.ScopeMCP] != counts[perm.ScopeRead]+2 {
		t.Errorf("mcp allows %d routes, read %d: want read plus the two MCP writes", counts[perm.ScopeMCP], counts[perm.ScopeRead])
	}
	for _, p := range []string{"POST /api/tasks", "POST /api/exploration/findings/{id}/retests", "GET /api/tasks/{id}/credentials",
		"GET /api/api-tokens", "POST /api/traffic/ingest"} {
		if _, ok := mux.perms[p]; !ok {
			t.Errorf("scope rule names %q, which is not a route", p)
		}
	}
	// Every GET the MCP server calls (cmd/artex-mcp-server) is readable.
	for _, p := range []string{"GET /api/health", "GET /api/tasks", "GET /api/tasks/{id}", "GET /api/exploration/findings",
		"GET /api/tasks/{id}/coverage", "GET /api/tasks/{id}/coverage/frontier", "GET /api/tasks/{id}/egress", "GET /api/report"} {
		if _, ok := mux.perms[p]; !ok {
			t.Errorf("MCP server route %q is not a route", p)
		}
		if !perm.ScopeRead.Allows("GET", p) {
			t.Errorf("read scope refuses %q", p)
		}
	}
}

// The token is shown once: the list has names, scopes and times but neither
// the token nor its hash, and the store holds the hash only.
func TestAPITokenStoredHashedAndListed(t *testing.T) {
	s, session, store := apiTokenTestServer(t)
	h := tokenRoutes(s)
	tok, id := createToken(t, h, session, "extension", "traffic:ingest")
	store.mu.Lock()
	row, ok := store.rows[apiTokenHash(tok)]
	for hash := range store.rows {
		if strings.Contains(hash, tok) || hash == tok {
			t.Error("the store holds the token itself")
		}
	}
	store.mu.Unlock()
	if !ok || row.ID != id {
		t.Fatalf("store has no row under the token's hash")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer("GET", "/api/api-tokens", session))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), tok) || strings.Contains(rec.Body.String(), apiTokenHash(tok)) ||
		strings.Contains(rec.Body.String(), "token_hash") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("list: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Tokens []db.APIToken `json:"tokens"`
		Scopes []string      `json:"scopes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Tokens) != 1 || out.Tokens[0].Name != "extension" ||
		out.Tokens[0].Scope != "traffic:ingest" || out.Tokens[0].Username != artexUsername || len(out.Scopes) != 3 {
		t.Fatalf("list = %+v (%v)", out, err)
	}

	// Use records last_used_at.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearer("POST", "/api/traffic/ingest", tok))
	if rec.Code != 204 {
		t.Fatalf("ingest: %d", rec.Code)
	}
	if store.rows[apiTokenHash(tok)].LastUsedAt == nil {
		t.Error("last_used_at not recorded")
	}

	// Bad requests.
	for _, body := range []string{`{"name":"","scope":"read"}`, `{"name":"x","scope":"admin"}`, `{"name":"x","scope":""}`, `{"name":"a\nb","scope":"read"}`, `not json`} {
		r := httptest.NewRequest("POST", "/api/api-tokens", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+session)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != 400 {
			t.Errorf("create %s: status=%d, want 400", body, rec.Code)
		}
	}
}

// Revoking a token ends it at once in this process; a malformed or unknown
// token, or one whose user is disabled, is refused; a store error is a 503.
func TestAPITokenRevocationAndFailures(t *testing.T) {
	s, session, store := apiTokenTestServer(t)
	h := tokenRoutes(s)
	tok, id := createToken(t, h, session, "mcp", "read")
	get := func(tok string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer("GET", "/api/tasks", tok))
		return rec.Code
	}
	if got := get(tok); got != 204 {
		t.Fatalf("fresh token: %d", got)
	}
	if !s.sessionOK(tok) {
		t.Error("streams would end a live API token")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, bearer("DELETE", "/api/api-tokens/"+itoa(id), session))
	if rec.Code != 204 {
		t.Fatalf("revoke: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := get(tok); got != 401 {
		t.Errorf("revoked token: %d, want 401", got)
	}
	if s.sessionOK(tok) {
		t.Error("a stream would keep a revoked API token")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, bearer("DELETE", "/api/api-tokens/"+itoa(id), session))
	if rec.Code != 404 {
		t.Errorf("second revoke: status=%d, want 404", rec.Code)
	}

	fake, _, _ := newAPIToken()
	for name, bad := range map[string]string{
		"unknown": fake, "short": apiTokenPrefix + "abc", "bad alphabet": apiTokenPrefix + strings.Repeat("*", 43),
	} {
		if got := get(bad); got != 401 {
			t.Errorf("%s token: %d, want 401", name, got)
		}
	}

	tok2, _ := createToken(t, h, session, "second", "read")
	store.users.setDisabled(artexUsername, true)
	s.apiTokCache.revokedAll()
	if got := get(tok2); got != 401 {
		t.Errorf("token of a disabled user: %d, want 401", got)
	}
	store.users.setDisabled(artexUsername, false)
	s.apiTokCache.revokedAll()
	store.mu.Lock()
	store.err = errors.New("db down")
	store.mu.Unlock()
	if got := get(tok2); got != 503 {
		t.Errorf("store error: %d, want 503", got)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
