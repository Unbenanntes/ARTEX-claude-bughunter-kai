package server

import (
	"net/http"
	"net/netip"
	"strings"
)

// contentSecurityPolicy returns the policy with scriptSrc as its script-src
// sources. The session is an HttpOnly cookie no script can read
// (session_cookie.go), but a script that runs in the console can still act
// with it: the policy keeps every script, request, worker and image on this
// origin, so injected markup can neither load code from elsewhere nor send
// data off-origin with fetch, an image or a form.
//
//   - script-src: 'self' everywhere; the console documents add the SHA-256 of
//     each of their inline scripts (Next's bootstrap and the theme boot
//     script, see documentCSP), so no other inline script runs.
//   - style-src needs 'unsafe-inline': React writes style attributes and the
//     UI kit injects <style> elements.
//   - img-src: Markdown from agent and target text could otherwise beacon data
//     out with an image URL; data: and blob: carry screenshots and previews.
//   - worker-src: the graph layout runs in a Web Worker started from a chunk
//     or a blob URL.
//   - connect-src 'self': API calls and SSE streams are same-origin in the
//     embedded console. `next dev` serves the documents itself, without this
//     header, so its direct SSE connection to :8787 is not affected.
func contentSecurityPolicy(scriptSrc string) string {
	return strings.Join([]string{
		"default-src 'self'",
		"script-src " + scriptSrc,
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"worker-src 'self' blob:",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'self'",
	}, "; ")
}

// withFrameAncestors returns csp with the operator's ARTEX_FRAME_ANCESTORS
// origins in place of the 'self'-only frame-ancestors; the rest of the policy
// is unchanged. A parent on another site can show the console but the session
// cookie is SameSite=Strict, so signing in works only when the parent is on the
// same site as the console (session_cookie.go).
func (s *Server) withFrameAncestors(csp string) string {
	if s.frameAncestors == "" {
		return csp
	}
	return strings.Replace(csp, "frame-ancestors 'self'", "frame-ancestors "+s.frameAncestors, 1)
}

// baseCSP is the policy of every response that is not a console document.
var baseCSP = contentSecurityPolicy("'self'")

// Security headers are split in two layers so the API and the operator console
// each get what applies to them.

// securityHeaders applies the response headers that are safe for every response,
// including the JSON API. It wraps the whole handler tree so no route can forget
// them: a missing nosniff on a JSON reply is exactly the kind of gap that only
// shows up on the one route nobody remembered.
//
// It also runs requestGuard (Host allowlist, JSON-only public auth endpoints)
// after the headers are set, so the refusals carry them too.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	guarded := requestGuard(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// Do not leak workspace paths and task ids to third parties.
		h.Set("Referrer-Policy", "same-origin")
		// An explicitly configured parent origin replaces the self-only default.
		// X-Frame-Options has no equivalent allow-list (ALLOW-FROM is obsolete), so
		// it must be omitted when the CSP list is the thing doing the allowing.
		if s.frameAncestors == "" {
			// The API is JSON, but a proxied error page must still not be framed.
			h.Set("X-Frame-Options", "SAMEORIGIN")
		}
		// Console documents replace this with their own script hashes
		// (serveWebAsset); see contentSecurityPolicy.
		h.Set("Content-Security-Policy", s.withFrameAncestors(baseCSP))
		if s.isHTTPS(r) {
			// Ignored by browsers over plain HTTP, so it only takes effect behind
			// the TLS-terminating proxy this deployment is documented to use.
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		guarded.ServeHTTP(w, r)
	})
}

// consoleHeaders applies the headers that only make sense on documents, on top of
// the ones securityHeaders already set. Called from the console route.
func consoleHeaders(h http.Header) {
	// The console needs no device APIs; keep them from being promptable.
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	// Separate the console's browsing context from the tabs it opens.
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// isHTTPS reports whether the request reached us over TLS, either directly or
// through a trusted proxy that says so. X-Forwarded-Proto is only believed when
// the peer is in ARTEX_TRUSTED_PROXIES, the same rule clientIP uses: a direct
// client could otherwise claim HTTPS and get a header it cannot back up.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if r.Header.Get("X-Forwarded-Proto") != "https" {
		return false
	}
	peer, err := netip.ParseAddr(peerIP(r))
	if err != nil {
		return false
	}
	return isTrusted(peer, s.trustedProxies)
}
