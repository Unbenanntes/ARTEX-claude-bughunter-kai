package sandbox

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

// Egress audit decisions of the tunnel name check (checkTunnelName).
const (
	// EgressDecisionDenySNIMismatch records a tunnel whose TLS ClientHello
	// names (SNI) a host other than the tunnel target that the policy does not
	// allow: a shared address (a CDN edge) would route it to that host.
	EgressDecisionDenySNIMismatch = "deny_sni_mismatch"
	// EgressDecisionDenyHostMismatch is the same for the Host header of a
	// plain HTTP/1 request sent into a tunnel.
	EgressDecisionDenyHostMismatch = "deny_host_mismatch"
	// EgressDecisionDenyTunnelPreamble records a tunnel whose first bytes start
	// a TLS handshake or an HTTP request the proxy could not read a name from
	// (malformed, larger than maxTunnelPreamble, or slower than
	// tunnelPreambleTimeout): it is refused rather than passed unchecked.
	EgressDecisionDenyTunnelPreamble = "deny_tunnel_preamble"
)

const (
	// tunnelPreambleTimeout bounds the wait for the rest of a ClientHello or
	// an HTTP request head once its first byte has arrived. The wait for the
	// first byte is not bounded: a server-first protocol (SSH, SMTP, MySQL)
	// sends its banner first, and the tunnel relays it meanwhile.
	tunnelPreambleTimeout = 10 * time.Second
	// maxTunnelPreamble caps the bytes read before the name is known. A
	// ClientHello is a few KiB even with post-quantum key shares.
	maxTunnelPreamble = 64 << 10
)

var errTunnelPreamble = errors.New("unreadable tunnel preamble")

// tunnelHTTPMethods are the request methods that mark a tunnel's first bytes
// as an HTTP/1 request head. Anything else is passed without a name check.
var tunnelHTTPMethods = []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH", "TRACE", "CONNECT",
	"PROPFIND", "PROPPATCH", "MKCOL", "COPY", "MOVE", "LOCK", "UNLOCK", "SEARCH", "REPORT"}

// tunnelPreamble is what readTunnelPreamble read from a client.
type tunnelPreamble struct {
	peeked []byte   // every byte read, to send upstream before the rest
	kind   string   // "tls", "http", or "" for another protocol
	names  []string // the SNI, or the request target host and Host header; none when the client sent none
}

// readTunnelPreamble reads the first bytes a client sends into a tunnel until
// it knows whether they start a TLS ClientHello or an HTTP/1 request, and if
// so the host name they address. c is the client connection (for the read
// deadline) and r reads it (a bufio.Reader may hold bytes already). An error
// means the bytes start one of the two but no name could be read; the caller
// must refuse the tunnel.
func readTunnelPreamble(c net.Conn, r io.Reader) (tunnelPreamble, error) {
	var pre tunnelPreamble
	buf := make([]byte, 0, 4096)
	chunk := make([]byte, 4096)
	deadlineSet := false
	defer func() {
		if deadlineSet {
			_ = c.SetReadDeadline(time.Time{})
		}
	}()
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		pre.peeked = buf
		if n > 0 && !deadlineSet {
			_ = c.SetReadDeadline(time.Now().Add(tunnelPreambleTimeout))
			deadlineSet = true
		}
		if len(buf) > 0 {
			kind, names, done, perr := classifyTunnelPreamble(buf)
			pre.kind = kind
			if perr != nil {
				return pre, perr
			}
			if done {
				pre.names = names
				return pre, nil
			}
			if len(buf) >= maxTunnelPreamble {
				return pre, errTunnelPreamble
			}
		}
		if err != nil {
			if len(buf) == 0 {
				// The client closed or failed before sending anything:
				// nothing to check, and nothing to relay.
				return pre, nil
			}
			return pre, errTunnelPreamble
		}
	}
}

// classifyTunnelPreamble looks at the first bytes of a tunnel. done is false
// while more bytes are needed to decide; kind is set as soon as it is known.
func classifyTunnelPreamble(b []byte) (kind string, names []string, done bool, err error) {
	if b[0] == 0x16 { // TLS handshake record
		name, done, err := parseClientHelloSNI(b)
		if name != "" {
			names = []string{name}
		}
		return "tls", names, done, err
	}
	switch httpMethodPrefix(b) {
	case 0:
		return "", nil, true, nil
	case 1:
		return "", nil, false, nil
	}
	end, sep := bytes.Index(b, []byte("\r\n\r\n")), 4
	if lf := bytes.Index(b, []byte("\n\n")); lf >= 0 && (end < 0 || lf < end) {
		end, sep = lf, 2
	}
	if end < 0 {
		return "http", nil, false, nil // the head is not complete yet
	}
	head := b[:end+sep]
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(head)))
	if err != nil {
		return "http", nil, true, errTunnelPreamble
	}
	// A server may route on the request target of an absolute-form request
	// or on the Host header; both must be allowed. ReadRequest folds the
	// header into req.Host, so it is read again from the head.
	tp := textproto.NewReader(bufio.NewReader(bytes.NewReader(head)))
	_, _ = tp.ReadLine()
	hdr, _ := tp.ReadMIMEHeader()
	for _, h := range []string{req.URL.Host, hdr.Get("Host")} {
		if hh, _, err := net.SplitHostPort(h); err == nil {
			h = hh
		}
		if h = strings.TrimSuffix(strings.Trim(h, "[]"), "."); h != "" {
			names = append(names, h)
		}
	}
	return "http", names, true, nil
}

// httpMethodPrefix is 2 when b starts with a tunnelHTTPMethods method and a
// space, 1 when b is still a prefix of one, and 0 otherwise.
func httpMethodPrefix(b []byte) int {
	maybe := false
	for _, m := range tunnelHTTPMethods {
		tok := m + " "
		if len(b) >= len(tok) {
			if string(b[:len(tok)]) == tok {
				return 2
			}
		} else if tok[:len(b)] == string(b) {
			maybe = true
		}
	}
	if maybe {
		return 1
	}
	return 0
}

// parseClientHelloSNI reads the server_name of the TLS ClientHello at the start
// of b, which may span several handshake records. done is false while the
// ClientHello is incomplete; name is "" for a ClientHello without SNI.
func parseClientHelloSNI(b []byte) (name string, done bool, err error) {
	// Reassemble the handshake message from the records.
	var msg []byte
	for len(b) > 0 {
		if len(b) < 5 {
			return "", false, nil
		}
		if b[0] != 0x16 || b[1] != 0x03 {
			return "", true, errTunnelPreamble
		}
		n := int(binary.BigEndian.Uint16(b[3:5]))
		if n == 0 || n > 1<<14 {
			return "", true, errTunnelPreamble
		}
		if len(b) < 5+n {
			return "", false, nil
		}
		msg = append(msg, b[5:5+n]...)
		b = b[5+n:]
		if len(msg) >= 4 {
			if msg[0] != 0x01 { // ClientHello
				return "", true, errTunnelPreamble
			}
			if l := int(msg[1])<<16 | int(msg[2])<<8 | int(msg[3]); len(msg) >= 4+l {
				return clientHelloSNI(msg[4 : 4+l])
			}
		}
	}
	return "", false, nil
}

// clientHelloSNI reads the host_name entry of the server_name extension
// (RFC 6066) from a complete ClientHello body.
func clientHelloSNI(h []byte) (string, bool, error) {
	s := cryptobyte(h)
	var sessionID, suites, compression, exts cryptobyte
	if !s.skip(2+32) || !s.readU8Prefixed(&sessionID) || !s.readU16Prefixed(&suites) || !s.readU8Prefixed(&compression) {
		return "", true, errTunnelPreamble
	}
	if len(s) == 0 {
		return "", true, nil // no extensions
	}
	if !s.readU16Prefixed(&exts) || len(s) != 0 {
		return "", true, errTunnelPreamble
	}
	for len(exts) > 0 {
		var typ uint16
		var body cryptobyte
		if !exts.readU16(&typ) || !exts.readU16Prefixed(&body) {
			return "", true, errTunnelPreamble
		}
		if typ != 0 { // server_name
			continue
		}
		var list cryptobyte
		if !body.readU16Prefixed(&list) || len(body) != 0 {
			return "", true, errTunnelPreamble
		}
		for len(list) > 0 {
			var nameType uint8
			var host cryptobyte
			if !list.readU8(&nameType) || !list.readU16Prefixed(&host) {
				return "", true, errTunnelPreamble
			}
			if nameType == 0 { // host_name
				if len(host) == 0 {
					return "", true, errTunnelPreamble
				}
				return strings.TrimSuffix(string(host), "."), true, nil
			}
		}
		return "", true, nil
	}
	return "", true, nil
}

// cryptobyte is a minimal length-prefixed reader for the ClientHello.
type cryptobyte []byte

func (s *cryptobyte) skip(n int) bool {
	if len(*s) < n {
		return false
	}
	*s = (*s)[n:]
	return true
}

func (s *cryptobyte) readU8(v *uint8) bool {
	if len(*s) < 1 {
		return false
	}
	*v = (*s)[0]
	*s = (*s)[1:]
	return true
}

func (s *cryptobyte) readU16(v *uint16) bool {
	if len(*s) < 2 {
		return false
	}
	*v = binary.BigEndian.Uint16(*s)
	*s = (*s)[2:]
	return true
}

func (s *cryptobyte) readU8Prefixed(out *cryptobyte) bool {
	var n uint8
	if !s.readU8(&n) || len(*s) < int(n) {
		return false
	}
	*out = (*s)[:n]
	*s = (*s)[n:]
	return true
}

func (s *cryptobyte) readU16Prefixed(out *cryptobyte) bool {
	var n uint16
	if !s.readU16(&n) || len(*s) < int(n) {
		return false
	}
	*out = (*s)[:n]
	*s = (*s)[n:]
	return true
}

// tunnelNameAllowed reports whether a tunnel to target may carry a request
// for name: name is empty, is target itself (case and a trailing dot aside),
// or is allowed by pol on its own (scope domain or CIDR, block rules first),
// checked without resolving it.
func tunnelNameAllowed(pol *EgressPolicy, target, name string) bool {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" {
		return true
	}
	target = strings.TrimSuffix(strings.Trim(strings.TrimSpace(target), "[]"), ".")
	if strings.EqualFold(name, target) {
		return true
	}
	if a, err := netip.ParseAddr(name); err == nil {
		if t, err := netip.ParseAddr(target); err == nil && t.Unmap() == a.Unmap() {
			return true
		}
	}
	return pol.HostInScope(name)
}

// TunnelNameAllowed is tunnelNameAllowed for a check made outside this
// package: the recording proxy asks it about each request it reads from an
// intercepted tunnel, where this package only sees the first.
func (p *EgressPolicy) TunnelNameAllowed(target, name string) bool {
	return tunnelNameAllowed(p, target, name)
}

// checkTunnelName reads the first bytes the client sends into a tunnel to
// host:port and refuses the tunnel when they name another host the policy
// does not allow: the SNI of a TLS ClientHello, or the Host of an HTTP/1
// request. The policy checked the tunnel target only, and a shared address
// (a CDN edge) routes by that name, so without this check an in-scope target
// could front for any host on the same edge. Other protocols, and TLS or HTTP
// without a name, pass. It returns the reader the tunnel must relay from (the
// bytes read, then r) and whether to relay at all; a refusal is logged with its
// own decision. Only the first ClientHello or request head of a tunnel is
// read: the Host of a request inside TLS, or of a later request on a kept-alive
// plaintext tunnel, is not seen here.
func checkTunnelName(pol *EgressPolicy, c net.Conn, r io.Reader, host string, port int, addr netip.Addr, protocol string) (io.Reader, bool) {
	pre, err := readTunnelPreamble(c, r)
	if err != nil {
		pol.logDecision(host, port, addr.String(), protocol, EgressDecisionDenyTunnelPreamble, 0)
		return nil, false
	}
	for _, name := range pre.names {
		if !tunnelNameAllowed(pol, host, name) {
			decision := EgressDecisionDenySNIMismatch
			if pre.kind == "http" {
				decision = EgressDecisionDenyHostMismatch
			}
			pol.logDecision(name, port, addr.String(), protocol, decision, 0)
			return nil, false
		}
	}
	return io.MultiReader(bytes.NewReader(pre.peeked), r), true
}

// relayCheckedTunnel is relayBidirectional with checkTunnelName on the
// client's first bytes. The upstream's bytes are relayed at once, so a
// server-first protocol gets its banner to the client; the client's are relayed
// only once the check passed. ok is false when the check refused the tunnel:
// both connections are then closed and the refusal is already logged.
func relayCheckedTunnel(pol *EgressPolicy, client net.Conn, clientBuf io.Reader, upstream net.Conn, host string, port int, addr netip.Addr, protocol string) (n int64, ok bool) {
	var wg sync.WaitGroup
	var c2u, u2c int64
	ok = true
	wg.Add(2)
	go func() {
		defer wg.Done()
		r, allowed := checkTunnelName(pol, client, clientBuf, host, port, addr, protocol)
		if !allowed {
			ok = false
			_ = upstream.Close()
			_ = client.Close()
			return
		}
		c2u, _ = io.Copy(upstream, r)
		if tc, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		u2c, _ = io.Copy(client, upstream)
		if tc, ok := client.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	return c2u + u2c, ok
}
