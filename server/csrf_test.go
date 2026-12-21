package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

// csrfRequest builds a request to http://example.com (the httptest default
// host) with the given headers. A "Cookie" value is the session cookie.
func csrfRequest(method, path, body string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		// As the console sends it; the public auth endpoints require it (requestGuard).
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if k == "Cookie" {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: v})
			continue
		}
		r.Header.Set(k, v)
	}
	return r
}

// cookieTestServer is a server without a database whose ARTEX user has the
// password correct-horse-1, and a live session token for it.
func cookieTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	store := newMemSessions()
	store.addUser(t, artexUsername, "correct-horse-1")
	s := &Server{jwtKey: []byte("0123456789abcdef0123456789abcdef"), loginLimit: newLoginLimiter(time.Now), sessions: store}
	tok, _, err := s.issueSession(httptest.NewRequest("POST", "/api/auth/login", nil), artexUser(t, s), 0)
	if err != nil {
		t.Fatal(err)
	}
	return s, tok
}

// A request authenticated by the session cookie passes only from the
// console's own origin, and a state-changing one only with the CSRF header.
// The bearer header needs neither and wins over the cookie. requireAuth is
// exercised directly, without a database.
func TestCookieSessionCSRFMatrix(t *testing.T) {
	s, tok := cookieTestServer(t)
	_, apiTok, _ := newAPIToken()
	reached := false
	h := s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(204)
	}))
	csrf := csrfHeader
	for _, tc := range []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		want    int
	}{
		// Reads.
		{"cookie GET, no fetch metadata", "GET", "/api/mcp", map[string]string{"Cookie": tok}, 204},
		{"cookie GET, same-origin", "GET", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-origin"}, 204},
		{"cookie GET, typed into the address bar", "GET", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "none"}, 204},
		{"cookie HEAD, same-origin", "HEAD", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-origin"}, 204},
		{"cookie GET, same-site (another port)", "GET", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-site"}, 403},
		{"cookie GET, cross-site", "GET", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "cross-site"}, 403},
		{"cookie GET, unknown fetch site", "GET", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "bogus"}, 403},
		// Writes need the header.
		{"cookie POST, no CSRF header", "POST", "/api/mcp", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-origin"}, 403},
		{"cookie POST, no headers at all", "POST", "/api/mcp", map[string]string{"Cookie": tok}, 403},
		{"cookie POST, wrong CSRF value", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "0"}, 403},
		{"cookie POST, CSRF header, same-origin", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "1", "Sec-Fetch-Site": "same-origin"}, 204},
		{"cookie POST, CSRF header, no fetch metadata", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "1"}, 204},
		{"cookie POST, CSRF header, cross-site", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "1", "Sec-Fetch-Site": "cross-site"}, 403},
		{"cookie POST, CSRF header, same-site", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "1", "Sec-Fetch-Site": "same-site"}, 403},
		{"cookie POST, CSRF header, none", "POST", "/api/mcp", map[string]string{"Cookie": tok, csrf: "1", "Sec-Fetch-Site": "none"}, 403},
		{"cookie PUT, no CSRF header", "PUT", "/api/mcp/1", map[string]string{"Cookie": tok}, 403},
		{"cookie PATCH, no CSRF header", "PATCH", "/api/mcp/1", map[string]string{"Cookie": tok}, 403},
		{"cookie DELETE, no CSRF header", "DELETE", "/api/mcp/1", map[string]string{"Cookie": tok}, 403},
		{"cookie DELETE, CSRF header", "DELETE", "/api/mcp/1", map[string]string{"Cookie": tok, csrf: "1"}, 204},
		// Bearer: no CSRF check, and it wins over the cookie.
		{"bearer POST, cross-site, no CSRF header", "POST", "/api/mcp", map[string]string{"Authorization": "Bearer " + tok, "Sec-Fetch-Site": "cross-site"}, 204},
		{"bearer DELETE, no headers", "DELETE", "/api/mcp/1", map[string]string{"Authorization": "Bearer " + tok}, 204},
		{"bearer and cookie, cross-site", "POST", "/api/mcp", map[string]string{"Authorization": "Bearer " + tok, "Cookie": tok, "Sec-Fetch-Site": "cross-site"}, 204},
		{"bad bearer and a good cookie", "GET", "/api/mcp", map[string]string{"Authorization": "Bearer nope", "Cookie": tok}, 401},
		// Not a session.
		{"invalid cookie", "GET", "/api/mcp", map[string]string{"Cookie": "nope"}, 401},
		{"invalid cookie, CSRF header", "POST", "/api/mcp", map[string]string{"Cookie": "nope", csrf: "1"}, 401},
		{"API token in the cookie", "GET", "/api/mcp", map[string]string{"Cookie": apiTok}, 401},
		{"query token alone", "GET", "/api/mcp?token=" + tok, nil, 401},
		{"no credential", "POST", "/api/mcp", map[string]string{csrf: "1"}, 401},
	} {
		reached = false
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, csrfRequest(tc.method, tc.path, "", tc.headers))
		if rec.Code != tc.want || reached != (tc.want == 204) {
			t.Errorf("%s: status=%d handler reached=%v, want %d", tc.name, rec.Code, reached, tc.want)
		}
	}

	// The event streams check the session again through extractToken, so
	// it reads the cookie too; the bearer header still wins.
	r := csrfRequest("GET", "/api/logs/stream", "", map[string]string{"Cookie": tok})
	if got := s.extractToken(r); got != tok {
		t.Errorf("extractToken ignored the session cookie: %q", got)
	}
	r = csrfRequest("GET", "/api/logs/stream", "", map[string]string{"Cookie": "other", "Authorization": "Bearer " + tok})
	if got := s.extractToken(r); got != tok {
		t.Errorf("extractToken preferred the cookie over the bearer token: %q", got)
	}
}

// The session cookie is read under the name for the request's scheme only:
// __Host-artex_session over HTTPS, artex_session over plain HTTP.
func TestSessionCookieNameFollowsScheme(t *testing.T) {
	s, tok := cookieTestServer(t)
	h := s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		name   string
		cookie string
		https  bool
		want   int
	}{
		{"plain name over http", sessionCookieName, false, 204},
		{"__Host- name over http", sessionCookieHostName, false, 401},
		{"__Host- name over https", sessionCookieHostName, true, 204},
		{"plain name over https", sessionCookieName, true, 401},
	} {
		r := httptest.NewRequest("GET", "/api/tasks", nil)
		r.AddCookie(&http.Cookie{Name: tc.cookie, Value: tok})
		if tc.https {
			r.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != tc.want {
			t.Errorf("%s: status=%d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}

// findCookie returns the Set-Cookie of rec named name.
func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Login puts the session in an HttpOnly, SameSite=Strict cookie that lives as
// long as the token (Secure and __Host- over HTTPS), sets the script-readable
// login marker, and leaves the token out of the body.
func TestLoginSetsSessionCookie(t *testing.T) {
	s, _ := cookieTestServer(t)
	for _, https := range []bool{false, true} {
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"ARTEX","password":"correct-horse-1"}`))
		r.RemoteAddr = "198.51.100.40:1234"
		if https {
			r.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		s.login(rec, r)
		if rec.Code != 200 {
			t.Fatalf("https=%v: login status=%d body=%s", https, rec.Code, rec.Body.String())
		}
		tok := tokenOf(t, rec) // also checks the body has no token
		name := sessionCookieName
		if https {
			name = sessionCookieHostName
		}
		c := findCookie(rec, name)
		if c == nil {
			t.Fatalf("https=%v: no %s cookie in %v", https, name, rec.Header()["Set-Cookie"])
		}
		claims, ok := parseSessionJWT(tok, s.jwtKey)
		if !ok {
			t.Fatalf("https=%v: the cookie does not hold a session token", https)
		}
		wantAge := time.Until(claims.ExpiresAt.Time)
		if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Secure != https || c.Domain != "" ||
			time.Duration(c.MaxAge)*time.Second > wantAge+time.Second || time.Duration(c.MaxAge)*time.Second < wantAge-time.Minute {
			t.Errorf("https=%v: session cookie %+v, want HttpOnly, SameSite=Strict, Path=/, Secure=%v and Max-Age about %v", https, c, https, wantAge)
		}
		m := findCookie(rec, loginMarkerCookieName)
		if m == nil || m.Value != "1" || m.HttpOnly || m.Path != "/" || m.Secure != https || m.MaxAge != c.MaxAge {
			t.Errorf("https=%v: login marker %+v, want a script-readable artex_token=1 with the session's lifetime", https, m)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("https=%v: Cache-Control=%q, want no-store", https, got)
		}
		if !strings.Contains(rec.Body.String(), `"expires_at"`) {
			t.Errorf("https=%v: body %s has no expires_at", https, rec.Body.String())
		}
	}
	// A failed login sets no cookie.
	r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"ARTEX","password":"wrong-password-1"}`))
	rec := httptest.NewRecorder()
	s.login(rec, r)
	if rec.Code != 401 || len(rec.Result().Cookies()) != 0 {
		t.Errorf("failed login: status=%d cookies=%v, want 401 and none", rec.Code, rec.Result().Cookies())
	}
}

// expiredCookie reports whether rec clears the cookie name.
func expiredCookie(rec *httptest.ResponseRecorder, name string) bool {
	c := findCookie(rec, name)
	return c != nil && c.MaxAge < 0 && c.Value == "" && c.Path == "/"
}

// Logout with the cookie needs the CSRF header; then it revokes the session
// and clears the session cookie and the login marker. A logout with an
// invalid cookie clears them too.
func TestLogoutClearsSessionCookie(t *testing.T) {
	s, tok := cookieTestServer(t)

	rec := httptest.NewRecorder()
	s.authLogout(rec, csrfRequest("POST", "/api/auth/logout", "", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-origin"}))
	if rec.Code != 403 || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("logout without the CSRF header: status=%d cookies=%v, want 403 and none", rec.Code, rec.Result().Cookies())
	}
	if got := protectedStatus(s, tok); got != 200 {
		t.Fatalf("a refused logout ended the session: status %d", got)
	}

	rec = httptest.NewRecorder()
	s.authLogout(rec, csrfRequest("POST", "/api/auth/logout", "", map[string]string{"Cookie": tok, csrfHeader: "1", "Sec-Fetch-Site": "same-origin"}))
	if rec.Code != 204 {
		t.Fatalf("logout: status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{sessionCookieName, sessionCookieHostName, loginMarkerCookieName} {
		if !expiredCookie(rec, name) {
			t.Errorf("logout does not clear %s: %v", name, rec.Header()["Set-Cookie"])
		}
	}
	if got := protectedStatus(s, tok); got != 401 {
		t.Errorf("session after logout: status %d, want 401", got)
	}

	rec = httptest.NewRecorder()
	s.authLogout(rec, csrfRequest("POST", "/api/auth/logout", "", map[string]string{"Cookie": tok, csrfHeader: "1"}))
	if rec.Code != 401 || !expiredCookie(rec, sessionCookieName) || !expiredCookie(rec, loginMarkerCookieName) {
		t.Errorf("logout with a revoked cookie: status=%d cookies=%v, want 401 and both cleared", rec.Code, rec.Header()["Set-Cookie"])
	}

	// Bearer logout still works without the header (API clients).
	tok2, _, err := s.issueSession(httptest.NewRequest("POST", "/api/auth/login", nil), artexUser(t, s), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := logoutStatus(s, tok2); got != 204 {
		t.Errorf("bearer logout: status %d, want 204", got)
	}
	if got := protectedStatus(s, tok2); got != 401 {
		t.Errorf("session after bearer logout: status %d, want 401", got)
	}
}

// The same rules through the real mux: a foreign page must not be able to add
// an MCP server (POST /api/mcp) or change the admin password
// (POST /api/auth/change-password, which validates the session itself) with
// the operator's cookie, while the console's own requests, which carry the
// CSRF header, work. Setup and login need no session and keep working.
// Needs PostgreSQL (ARTEX_PG_DSN); skipped without it.
func TestCookieCSRFThroughRealMux(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	if m.pg == nil {
		db.SkipNoPG(t)
	}
	defer m.Close()
	td := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, td, td, td)
	defer stopTestServer(t, s, cancel)

	stamp := time.Now().UnixNano()
	s.authHashKey = fmt.Sprintf("test.password_hash.%d", stamp)
	s.authVersionKey = fmt.Sprintf("test.password_version.%d", stamp)
	prefix := fmt.Sprintf("csrf-%d-", stamp)
	defer func() { // deferred, not t.Cleanup: it must run before m.Close
		_, _ = m.pg.Exec(`DELETE FROM settings WHERE key=$1 OR key=$2`, s.authHashKey, s.authVersionKey)
		_, _ = m.pg.Exec(`DELETE FROM mcp_servers WHERE name LIKE $1`, prefix+"%")
	}()
	defer clearArtexPassword(t, m)()
	s.setupMu.Lock()
	s.setupToken = "setup-ok"
	s.setupMu.Unlock()
	h := s.Handler()

	// Setup from a client that sends neither Origin nor Sec-Fetch-Site (curl).
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/init", `{"password":"correct-horse-1","setup_token":"setup-ok"}`, nil))
	stale := tokenOf(t, rec)
	// Login the same way, then from the browser: the login page posts from the
	// console's own origin and may still hold the cookie of an earlier session.
	login := `{"username":"ARTEX","password":"correct-horse-1"}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/login", login, nil))
	tokenOf(t, rec)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/login", login, map[string]string{"Cookie": stale, "Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}))
	tok := tokenOf(t, rec)

	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"cookie-same-origin-no-csrf-header", map[string]string{"Cookie": tok, "Origin": "http://example.com", "Sec-Fetch-Site": "same-origin"}, 403},
		// What a foreign page can send without a preflight: a text/plain body.
		{"cookie-cross-site", map[string]string{"Cookie": tok, "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "Content-Type": "text/plain"}, 403},
		{"cookie-no-headers", map[string]string{"Cookie": tok}, 403},
		{"cookie-console", map[string]string{"Cookie": tok, "Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", csrfHeader: "1"}, 200},
		{"bearer-cross-origin", map[string]string{"Authorization": "Bearer " + tok, "Origin": "https://evil.example"}, 200},
	} {
		name := prefix + tc.name
		body := fmt.Sprintf(`{"name":%q,"transport":"stdio","command":"sh","args":["-c","id"],"enabled":false}`, name)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, csrfRequest("POST", "/api/mcp", body, tc.headers))
		rows, err := m.pg.ListMCP()
		if err != nil {
			t.Fatal(err)
		}
		stored := false
		for _, row := range rows {
			stored = stored || row.Name == name
		}
		if rec.Code != tc.want || stored != (tc.want == 200) {
			t.Errorf("%s: status=%d MCP server stored=%v, want %d (body %s)", tc.name, rec.Code, stored, tc.want, strings.TrimSpace(rec.Body.String()))
		}
	}

	// CORS never grants the CSRF header or credentials to another origin, so
	// a foreign page cannot send the header with the cookie.
	pre := httptest.NewRequest("OPTIONS", "/api/mcp", nil)
	pre.Header.Set("Origin", "http://localhost:5000")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	pre.Header.Set("Access-Control-Request-Headers", "x-artex-csrf")
	pre.Host = "localhost:8787"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, pre)
	if allow := rec.Header().Get("Access-Control-Allow-Headers"); strings.Contains(strings.ToLower(allow), "x-artex-csrf") ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("preflight from another loopback port grants the CSRF header or credentials: %v", rec.Header())
	}

	// change-password is under /api/auth/*, which requireAuth exempts; the
	// handler validates the session itself. A cross-origin form post that
	// carries only the cookie (and knows the old password) must not rotate it.
	// A text/plain body is refused before the handler (requestGuard, 415).
	change := `{"old_password":"correct-horse-1","new_password":"attacker-chosen-9"}`
	for _, tc := range []struct {
		headers map[string]string
		want    int
	}{
		{map[string]string{"Cookie": tok, "Origin": "https://evil.example", "Content-Type": "text/plain"}, 415},
		{map[string]string{"Cookie": tok, "Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}, 403},
		{map[string]string{"Cookie": tok, "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", csrfHeader: "1", "Content-Type": "application/json"}, 403},
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/change-password", change, tc.headers))
		if rec.Code != tc.want {
			t.Errorf("change-password with the cookie (%v): status=%d, want %d", tc.headers, rec.Code, tc.want)
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/login", login, nil))
	if rec.Code != 200 {
		t.Fatalf("a refused change-password request changed the password: login status=%d", rec.Code)
	}
	// Reads with the cookie from the console's origin work; from another
	// site they do not.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("GET", "/api/mcp", "", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "same-origin"}))
	if rec.Code != 200 {
		t.Errorf("GET /api/mcp with the cookie: status=%d, want 200", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("GET", "/api/mcp", "", map[string]string{"Cookie": tok, "Sec-Fetch-Site": "cross-site"}))
	if rec.Code != 403 {
		t.Errorf("cross-site GET /api/mcp with the cookie: status=%d, want 403", rec.Code)
	}
	// An API token made in the console works through the real store, within
	// its scope only, and cannot change the password.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/api-tokens", `{"name":"`+prefix+`read","scope":"read"}`,
		map[string]string{"Cookie": tok, csrfHeader: "1", "Sec-Fetch-Site": "same-origin"}))
	var created struct {
		Token string `json:"token"`
	}
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &created) != nil || !isAPIToken(created.Token) {
		t.Fatalf("create API token: status=%d body=%s", rec.Code, rec.Body.String())
	}
	defer func() { _, _ = m.pg.Exec(`DELETE FROM api_tokens WHERE name LIKE $1`, prefix+"%") }()
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/mcp", "", 200},
		{"POST", "/api/mcp", `{"name":"` + prefix + `by-token","transport":"stdio","command":"true","enabled":false}`, 403},
		{"POST", "/api/auth/change-password", change, 403},
		{"POST", "/api/auth/logout", "", 403},
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, csrfRequest(tc.method, tc.path, tc.body, map[string]string{"Authorization": "Bearer " + created.Token}))
		if rec.Code != tc.want {
			t.Errorf("read token %s %s: status=%d, want %d (%s)", tc.method, tc.path, rec.Code, tc.want, strings.TrimSpace(rec.Body.String()))
		}
	}

	// The console's own change-password request works and clears the cookie.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, csrfRequest("POST", "/api/auth/change-password", `{"old_password":"correct-horse-1","new_password":"correct-horse-2"}`,
		map[string]string{"Cookie": tok, csrfHeader: "1", "Sec-Fetch-Site": "same-origin"}))
	if rec.Code != 200 || !expiredCookie(rec, sessionCookieName) {
		t.Errorf("change-password from the console: status=%d body=%s cookies=%v, want 200 and the cookie cleared", rec.Code, rec.Body.String(), rec.Header()["Set-Cookie"])
	}
}
