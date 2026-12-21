package server

import (
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
)

// allowedHostsEnv names extra Host header values the server answers to, on top
// of the names hostAllowlist always accepts. Comma-separated host names; a port
// on an entry is ignored.
const allowedHostsEnv = "ARTEX_ALLOWED_HOSTS"

// hostAllowlist decides which Host headers the server answers. It is the DNS
// rebinding guard: a page on attacker.example that re-resolves its own name to
// 127.0.0.1 reaches this server as a same-origin request, but its Host header
// still says attacker.example. Always accepted:
//
//   - an empty Host (no browser sends one),
//   - IP literals: rebinding needs a name the attacker controls,
//   - localhost and *.localhost: browsers resolve these to loopback themselves,
//   - single-label names without a dot (Docker service names such as artex):
//     public DNS cannot hand a browser one of those,
//   - the names listed in ARTEX_ALLOWED_HOSTS.
//
// A deployment reached by a domain name, a reverse proxy that forwards the
// public Host included, has to list that name. Requests from trusted proxies
// get no exemption: a proxy on 127.0.0.1 shares its address with the browser a
// rebinding page runs in.
type hostAllowlist map[string]bool

func newHostAllowlist(raw string) hostAllowlist {
	out := hostAllowlist{}
	for f := range strings.SplitSeq(raw, ",") {
		if h := normalizeRequestHost(f); h != "" {
			out[h] = true
		}
	}
	return out
}

// normalizeRequestHost lower-cases host, drops a port, IPv6 brackets and a
// trailing dot.
func normalizeRequestHost(host string) string {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func (a hostAllowlist) allows(rawHost string) bool {
	h := normalizeRequestHost(rawHost)
	switch {
	case h == "":
		return true
	case h == "localhost" || strings.HasSuffix(h, ".localhost"):
		return true
	case !strings.Contains(h, "."):
		// Single label, or an IPv6 literal (no dot either).
		return true
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	return a[h]
}

// jsonOnlyAuthPaths are the public auth endpoints. They take no bearer token
// before the session exists, so nothing else forces a CORS preflight: a
// foreign page could send them a text/plain "simple" POST, which counts
// against the caller's login limit (and every client behind one NAT or
// Docker gateway shares that bucket). Requiring application/json makes such a
// request either preflighted, and refused by cors(), or rejected here.
var jsonOnlyAuthPaths = map[string]bool{
	"/api/auth/init":            true,
	"/api/auth/login":           true,
	"/api/auth/change-password": true,
	"/api/auth/logout":          true,
}

// authContentTypeOK reports whether r may reach its handler as far as the
// Content-Type rule goes. Only POST, PUT and PATCH to jsonOnlyAuthPaths are
// checked. logout carries no body, so a bodiless logout is let through; it
// needs the bearer header or, with the session cookie, the CSRF header
// (cookieRequestAllowed), and a simple request can carry neither.
func authContentTypeOK(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return true
	}
	if !jsonOnlyAuthPaths[r.URL.Path] {
		return true
	}
	if r.URL.Path == "/api/auth/logout" && r.ContentLength == 0 {
		return true
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && media == "application/json"
}

// requestGuard refuses requests for a Host the server does not answer to (421)
// and non-JSON bodies on the public auth endpoints (415). securityHeaders runs
// it after setting the shared headers, so the refusals carry them too. The
// allowlist is read from the environment once, when the handler is built.
func requestGuard(next http.Handler) http.Handler {
	hosts := newHostAllowlist(os.Getenv(allowedHostsEnv))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts.allows(r.Host) {
			writeErr(w, http.StatusMisdirectedRequest,
				"Host not allowed; add the host name the console is opened with to "+allowedHostsEnv)
			return
		}
		if !authContentTypeOK(r) {
			writeErr(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		next.ServeHTTP(w, r)
	})
}
