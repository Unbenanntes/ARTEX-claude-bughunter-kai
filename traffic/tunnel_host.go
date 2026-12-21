package traffic

import (
	"net"
	"net/netip"
	"strings"

	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

// TunnelHostCheck reports whether the policy of task taskID lets a tunnel to
// target carry a request for name: the rule of the sandbox egress proxy's
// tunnel name check (sandbox.EgressPolicy.TunnelNameAllowed), which only sees
// the first ClientHello or request head of a tunnel. The panel sets it
// (SetTunnelHostCheck) with the task's current scope and block rules.
type TunnelHostCheck func(taskID, target, name string) bool

// SetTunnelHostCheck installs the check innerRequestRoute asks about a request
// inside a TLS tunnel that names another host than the tunnel target. Without
// one, such a request on a connection with a policy leg is refused.
func (t *Traffic) SetTunnelHostCheck(fn TunnelHostCheck) {
	if fn == nil {
		t.tunnelHostCheck.Store(nil)
		return
	}
	t.tunnelHostCheck.Store(&fn)
}

func (t *Traffic) tunnelHostAllowed(taskID, target, name string) bool {
	fn := t.tunnelHostCheck.Load()
	return fn != nil && taskID != "" && (*fn)(taskID, target, name)
}

// innerRequestRoute decides how a request (not a CONNECT) of a client
// connection goes upstream. go-mitmproxy sends it over the upstream
// connection it keeps for the client connection (ServerConn: the tunnel
// target, dialled when the CONNECT arrived, or the host:port of the first
// plain-HTTP request) unless the flow asks for the separate client, which
// dials the request's own host:port through the same upstream setting, so
// through the leg of a route that has one.
//
// separate is set for a plain-HTTP request for another host:port
// (otherUpstream) and, on a route with a leg (a sandbox egress proxy's direct
// leg or a panel tool's pin, where the task policy decides every upstream
// connection), for a request ServerConn cannot carry to the host it names: an
// http:// request inside a TLS tunnel, which ServerConn's client would dial
// directly from here, and a request on a plain connection for another
// host:port or for https://, which would start TLS under another name over the
// connection to the first target.
//
// refuse is set, on a route with a leg, for a request inside a TLS tunnel whose
// Host (HTTP/1) or :authority (HTTP/2) names another host than the tunnel
// target and that the task's policy does not allow on its own (TunnelHostCheck):
// it would travel in the target's TLS session to the target's address, and a
// shared address (a CDN edge) routes it by that name. target is then the tunnel
// target's host.
func (t *Traffic) innerRequestRoute(f *mproxy.Flow, r *upstreamRoute) (separate bool, refuse bool, target string) {
	if otherUpstream(f) {
		return true, false, ""
	}
	cc := f.ConnContext
	if r == nil || r.leg == nil || cc.ServerConn == nil || f.Request.URL == nil {
		return false, false, ""
	}
	u := f.Request.URL
	if !cc.ClientConn.Tls {
		port := u.Port()
		if port == "" {
			port = "80"
			if strings.EqualFold(u.Scheme, "https") {
				port = "443"
			}
		}
		return !strings.EqualFold(net.JoinHostPort(u.Hostname(), port), cc.ServerConn.Address), false, ""
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return true, false, ""
	}
	target = hostOnly(cc.ServerConn.Address)
	name := u.Hostname()
	if sameHostName(target, name) || t.tunnelHostAllowed(r.taskID, target, name) {
		return false, false, ""
	}
	return false, true, target
}

// sameHostName compares two host names or IP literals, case, a trailing dot
// and brackets aside.
func sameHostName(a, b string) bool {
	norm := func(s string) string { return strings.TrimSuffix(strings.Trim(strings.TrimSpace(s), "[]"), ".") }
	a, b = norm(a), norm(b)
	if strings.EqualFold(a, b) {
		return true
	}
	x, errA := netip.ParseAddr(a)
	y, errB := netip.ParseAddr(b)
	return errA == nil && errB == nil && x.Unmap() == y.Unmap()
}
