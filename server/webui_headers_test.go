package server

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// sharedHeaders apply to every response, API included.
var sharedHeaders = map[string]string{
	"X-Content-Type-Options":  "nosniff",
	"Referrer-Policy":         "same-origin",
	"X-Frame-Options":         "SAMEORIGIN",
	"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'self'",
}

// consoleOnlyHeaders must stay off the API: they are document headers.
var consoleOnlyHeaders = map[string]string{
	"Permissions-Policy":           "camera=(), microphone=(), geolocation=(), payment=(), usb=()",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
}

func TestSharedHeadersEverywhere(t *testing.T) {
	handler := (&Server{}).Handler()

	for _, path := range []string{"/", "/settings/", "/api/health", "/api/stats"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		sent := res.Result().Header
		for name, want := range sharedHeaders {
			if got := sent.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}
}

func TestConsoleOnlyHeaders(t *testing.T) {
	handler := (&Server{}).Handler()

	for _, path := range []string{"/", "/settings/"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		sent := res.Result().Header
		for name, want := range consoleOnlyHeaders {
			if got := sent.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}

	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	sent := res.Result().Header
	for name := range consoleOnlyHeaders {
		if got := sent.Get(name); got != "" {
			t.Errorf("api: unexpected %s = %q", name, got)
		}
	}
}

// HSTS is only sent when the request is known to be HTTPS; over plain HTTP it is
// inert and would only add noise. X-Forwarded-Proto is believed only from a
// trusted proxy, so a direct client cannot claim HTTPS on its own.
func TestHSTSOnlyOverHTTPS(t *testing.T) {
	handler := (&Server{}).Handler()

	plain := httptest.NewRecorder()
	handler.ServeHTTP(plain, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := plain.Result().Header.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("http: HSTS = %q, want none", got)
	}

	tlsReq := httptest.NewRequest(http.MethodGet, "/", nil)
	tlsReq.TLS = &tls.ConnectionState{}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, tlsReq)
	if got := res.Result().Header.Get("Strict-Transport-Security"); got == "" {
		t.Error("direct TLS: no HSTS header")
	}
}

// A trusted proxy saying HTTPS earns the header; an untrusted peer saying the
// same must not.
func TestHSTSFromTrustedProxy(t *testing.T) {
	trusted := &Server{trustedProxies: mustTrusted(t, "127.0.0.1/32")}
	handler := trusted.Handler()

	proxied := httptest.NewRequest(http.MethodGet, "/", nil)
	proxied.RemoteAddr = "127.0.0.1:5555"
	proxied.Header.Set("X-Forwarded-Proto", "https")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, proxied)
	if got := res.Result().Header.Get("Strict-Transport-Security"); got == "" {
		t.Error("trusted proxy: no HSTS header")
	}

	untrusted := (&Server{}).Handler()
	spoof := httptest.NewRequest(http.MethodGet, "/", nil)
	spoof.RemoteAddr = "127.0.0.1:5555"
	spoof.Header.Set("X-Forwarded-Proto", "https")
	res = httptest.NewRecorder()
	untrusted.ServeHTTP(res, spoof)
	if got := res.Result().Header.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("untrusted peer: HSTS = %q, want none", got)
	}
}

// The console renders Markdown from agent and target text. Without img-src a
// Markdown image pointing off-origin is fetched as soon as it renders, which
// leaks whatever the URL carries; the policy keeps images on this origin.
func TestConsoleCSPImgSrc(t *testing.T) {
	handler := (&Server{}).Handler()

	for _, path := range []string{"/", "/settings/", "/function/findings/detail/"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		csp := res.Result().Header.Get("Content-Security-Policy")
		directives := map[string]string{}
		for _, d := range strings.Split(csp, ";") {
			d = strings.TrimSpace(d)
			name, _, _ := strings.Cut(d, " ")
			directives[name] = d
		}
		if got, want := directives["img-src"], "img-src 'self' data: blob:"; got != want {
			t.Errorf("%s: CSP img-src = %q, want %q (full policy %q)", path, got, want, csp)
		}
		if got, want := directives["frame-ancestors"], "frame-ancestors 'self'"; got != want {
			t.Errorf("%s: CSP frame-ancestors = %q, want %q (full policy %q)", path, got, want, csp)
		}
	}
}

// The policy keeps scripts, requests and form posts on this origin: with the
// session token in localStorage, an injected script that could load code or
// send data elsewhere owns the session.
func TestCSPBlocksOffOriginScriptsAndRequests(t *testing.T) {
	handler := (&Server{}).Handler()
	for _, path := range []string{"/", "/api/health"} {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		directives := map[string]string{}
		for _, d := range strings.Split(res.Result().Header.Get("Content-Security-Policy"), ";") {
			d = strings.TrimSpace(d)
			name, _, _ := strings.Cut(d, " ")
			directives[name] = d
		}
		for name, want := range map[string]string{
			"default-src": "default-src 'self'",
			"script-src":  "script-src 'self'",
			"connect-src": "connect-src 'self'",
			"object-src":  "object-src 'none'",
			"base-uri":    "base-uri 'none'",
			"form-action": "form-action 'self'",
		} {
			if got := directives[name]; got != want {
				t.Errorf("%s: %s = %q, want %q", path, name, got, want)
			}
		}
	}
}

// An exported console document allows exactly its own inline scripts, by hash;
// a script with a src attribute is covered by 'self'.
func TestDocumentCSPHashesInlineScripts(t *testing.T) {
	html := []byte(`<!DOCTYPE html><html><head><script>boot()</script>` +
		`<script src="/_next/static/chunks/a.js" async=""></script>` +
		`<SCRIPT type="text/javascript">(self.__next_f=self.__next_f||[]).push([0])</SCRIPT>` +
		`<script>boot()</script></head><body></body></html>`)
	csp := documentCSP(html)
	sum := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
	}
	want := "script-src 'self' " + sum("boot()") + " " + sum("(self.__next_f=self.__next_f||[]).push([0])") + ";"
	if !strings.Contains(csp, want) {
		t.Errorf("documentCSP = %q, want it to contain %q", csp, want)
	}
	if strings.Count(csp, "'sha256-") != 2 || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("documentCSP = %q, want exactly the two distinct inline script hashes", csp)
	}
	if got := documentCSP([]byte("<html></html>")); got != baseCSP {
		t.Errorf("document without inline scripts: %q, want the base policy", got)
	}
}

// serveWebAsset sends an HTML document with its own policy and leaves the
// shared one on other assets.
func TestServeWebAssetDocumentCSP(t *testing.T) {
	fsys := fstest.MapFS{
		"csp-test/index.html": {Data: []byte("<html><head><script>boot()</script></head></html>")},
		"csp-test/app.js":     {Data: []byte("console.log(1)")},
	}
	h := (&Server{}).securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveWebAsset(w, r, fsys, strings.TrimPrefix(r.URL.Path, "/"), false, nil)
	}))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/csp-test/index.html", nil))
	if got := res.Result().Header.Get("Content-Security-Policy"); got != documentCSP(fsys["csp-test/index.html"].Data) || !strings.Contains(got, "'sha256-") {
		t.Errorf("document CSP = %q", got)
	}
	res = httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/csp-test/app.js", nil))
	if got := res.Result().Header.Get("Content-Security-Policy"); got != baseCSP {
		t.Errorf("asset CSP = %q, want the base policy", got)
	}
}
