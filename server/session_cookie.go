package server

import (
	"net/http"
	"strings"
	"time"
)

// Browser sessions (security review M4). The console no longer holds its
// session token: login and first-time setup put it in an HttpOnly cookie,
// so a script running in the console cannot read it, and the console sends
// no Authorization header. API clients keep sending
// "Authorization: Bearer <token>" (a session token or a scoped API token),
// which always wins over the cookie and needs no CSRF check: a foreign page
// cannot set that header without a CORS preflight, which cors() refuses.
//
// The cookie, set on the login and init responses:
//
//	artex_session=<JWT>; Path=/; Max-Age=<until the token expires>; HttpOnly; SameSite=Strict
//
// Over HTTPS (isHTTPS: TLS, or X-Forwarded-Proto from a trusted proxy) it is
// Secure and named __Host-artex_session, which the browser accepts only with
// Secure, Path=/ and no Domain, so a sibling host cannot plant or shadow it.
// The server reads only the name for the request's scheme.
//
// A cookie comes back on requests a foreign page makes too, so a request
// authenticated by it must pass cookieRequestAllowed:
//
//   - Sec-Fetch-Site, which a browser sets and a page cannot, must be absent,
//     "same-origin", or "none" (typed into the address bar) on a GET or HEAD.
//     "same-site" is refused as well: another port of the same host (a target
//     app under test on localhost, say) is same-site, and SameSite=Strict
//     still sends the cookie there.
//   - Every other method needs the header X-ARTEX-CSRF: 1. A custom header
//     makes a cross-origin request preflighted; cors() never allows the
//     header and never sends Access-Control-Allow-Credentials, so no other
//     origin can send it with the cookie. Old browsers without Fetch Metadata
//     are covered by this rule alone.
//
// A failure answers 403 (writeAuthError). The console sends the header on
// every API call (web/src/lib/api-fetch.ts).
//
// Next to the session cookie the server sets artex_token=1, a non-secret,
// script-readable marker with the same lifetime that tells the Next.js route
// guard (web/src/proxy.ts) and the console's client-side guard that a login
// happened. Logout clears both.

const (
	sessionCookieName     = "artex_session"
	sessionCookieHostName = "__Host-" + sessionCookieName
	loginMarkerCookieName = "artex_token"
	csrfHeader            = "X-ARTEX-CSRF"
	csrfHeaderValue       = "1"
)

// sessionCookieNameFor is the session cookie's name for r's scheme.
func (s *Server) sessionCookieNameFor(r *http.Request) string {
	if s.isHTTPS(r) {
		return sessionCookieHostName
	}
	return sessionCookieName
}

// requestCredential returns the request's credential: the bearer token from
// the Authorization header, else the session cookie for the request's scheme
// (fromCookie). URLs never carry one. A bad bearer token does not fall back
// to the cookie.
func (s *Server) requestCredential(r *http.Request) (tok string, fromCookie bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer "), false
	}
	if c, err := r.Cookie(s.sessionCookieNameFor(r)); err == nil && c.Value != "" {
		return c.Value, true
	}
	return "", false
}

// extractToken returns the request's credential (requestCredential) without
// saying where it came from. The event streams use it to check the session
// again on every event, after authenticate admitted the request.
func (s *Server) extractToken(r *http.Request) string {
	tok, _ := s.requestCredential(r)
	return tok
}

// safeMethod reports whether method must not change state.
func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// cookieRequestAllowed is the CSRF check for a request authenticated by the
// session cookie; see the comment at the top of this file.
func cookieRequestAllowed(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin":
	case "none":
		if !safeMethod(r.Method) {
			return false
		}
	default: // same-site, cross-site, or anything unexpected
		return false
	}
	return safeMethod(r.Method) || r.Header.Get(csrfHeader) == csrfHeaderValue
}

// setSessionCookies puts the session token tok, which expires at exp, in the
// HttpOnly session cookie and sets the login marker with the same lifetime.
func (s *Server) setSessionCookies(w http.ResponseWriter, r *http.Request, tok string, exp time.Time) {
	maxAge := int(time.Until(exp) / time.Second)
	if maxAge <= 0 {
		maxAge = 1
	}
	secure := s.isHTTPS(r)
	http.SetCookie(w, &http.Cookie{
		Name: s.sessionCookieNameFor(r), Value: tok, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name: loginMarkerCookieName, Value: "1", Path: "/", MaxAge: maxAge,
		Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookies expires the session cookie under both names and the
// login marker. A browser ignores the __Host- one over plain HTTP, which is
// harmless.
func (s *Server) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	secure := s.isHTTPS(r)
	for _, c := range []*http.Cookie{
		{Name: sessionCookieName, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode},
		{Name: sessionCookieHostName, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode},
		{Name: loginMarkerCookieName, Secure: secure, SameSite: http.SameSiteLaxMode},
	} {
		c.Path, c.MaxAge = "/", -1
		http.SetCookie(w, c)
	}
}
