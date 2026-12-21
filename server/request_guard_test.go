package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func init() {
	// httptest.NewRequest sends Host: example.com, a name the Host allowlist
	// (requestGuard) only accepts when configured. Tests that go through the
	// production handler run as a deployment reached by that name would.
	if os.Getenv(allowedHostsEnv) == "" {
		os.Setenv(allowedHostsEnv, "example.com")
	}
}

func TestHostAllowlist(t *testing.T) {
	a := newHostAllowlist(" Console.Example.org:443 , ,artex.internal.")
	for host, want := range map[string]bool{
		"":                       true,
		"localhost":              true,
		"localhost:8787":         true,
		"LOCALHOST.":             true,
		"app.localhost:3000":     true,
		"127.0.0.1:8787":         true,
		"10.1.2.3":               true,
		"[::1]:8787":             true,
		"[fe80::1]":              true,
		"artex:8787":             true, // Docker service name
		"console.example.org":    true,
		"console.example.org:80": true,
		"artex.internal":         true,
		"attacker.example":       false,
		"attacker.example:8787":  false,
		"127.0.0.1.nip.io":       false,
		"localhost.attacker.com": false,
		"example.org":            false,
	} {
		if got := a.allows(host); got != want {
			t.Errorf("allows(%q) = %v, want %v", host, got, want)
		}
	}
}

// A DNS-rebinding page reaches the server under its own name: every route,
// API and console alike, refuses it with 421 and the shared headers.
func TestRequestGuardRefusesUnknownHost(t *testing.T) {
	t.Setenv(allowedHostsEnv, "console.example.org")
	h := (&Server{}).Handler()
	for _, path := range []string{"/", "/api/health", "/api/auth/status"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "rebind.attacker.example:8787"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s from a foreign host: status %d, want 421", path, res.Code)
		}
		if res.Header().Get("Content-Security-Policy") == "" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: refusal lacks the shared headers: %v", path, res.Header())
		}
	}
	for _, host := range []string{"localhost:8787", "127.0.0.1:8787", "console.example.org", "artex:8787"} {
		r := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		r.Host = host
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code == http.StatusMisdirectedRequest {
			t.Errorf("host %s refused", host)
		}
	}
}

func TestAuthContentTypeOK(t *testing.T) {
	cases := []struct {
		method, path, ctype, body string
		want                      bool
	}{
		{"POST", "/api/auth/login", "application/json", "{}", true},
		{"POST", "/api/auth/login", "application/json; charset=utf-8", "{}", true},
		{"POST", "/api/auth/login", "Application/JSON", "{}", true},
		{"POST", "/api/auth/login", "text/plain", "{}", false},
		{"POST", "/api/auth/login", "text/plain;charset=UTF-8", "{}", false},
		{"POST", "/api/auth/login", "application/x-www-form-urlencoded", "a=b", false},
		{"POST", "/api/auth/login", "multipart/form-data; boundary=x", "", false},
		{"POST", "/api/auth/login", "", "", false},
		{"POST", "/api/auth/init", "text/plain", "{}", false},
		{"POST", "/api/auth/change-password", "", "{}", false},
		{"POST", "/api/auth/logout", "", "", true}, // the console's bodiless logout
		{"POST", "/api/auth/logout", "text/plain", "x", false},
		{"GET", "/api/auth/status", "", "", true},
		{"POST", "/api/tasks", "text/plain", "{}", true}, // authenticated: the bearer header forces a preflight
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		if c.ctype != "" {
			r.Header.Set("Content-Type", c.ctype)
		}
		if got := authContentTypeOK(r); got != c.want {
			t.Errorf("%s %s Content-Type %q body %q: ok = %v, want %v", c.method, c.path, c.ctype, c.body, got, c.want)
		}
	}
}

// A foreign page's text/plain "simple" POST to the login endpoint is refused
// before it reaches the handler, so it cannot use up the caller's login
// attempts. The limiter never sees it.
func TestLoginRejectsSimpleCrossSitePost(t *testing.T) {
	s, _ := loginServer(t, newFakeClock())
	h := s.Handler()
	for range loginMaxAttempts + 2 {
		r := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"ARTEX","password":"wrong"}`))
		r.Header.Set("Content-Type", "text/plain;charset=UTF-8")
		r.Header.Set("Origin", "https://evil.example")
		r.RemoteAddr = "192.0.2.10:1234"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("text/plain login: status %d, want 415", res.Code)
		}
	}
	if wait := s.loginLimit.allow("192.0.2.10"); wait > 0 {
		t.Fatalf("refused requests counted against the login limit (wait %v)", wait)
	}
}
