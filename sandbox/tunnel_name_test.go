package sandbox

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// clientHello returns the first flight a crypto/tls client sends for cfg.
func clientHello(t *testing.T, cfg *tls.Config) []byte {
	t.Helper()
	c, s := net.Pipe()
	defer s.Close()
	go func() {
		_ = tls.Client(c, cfg).Handshake()
		c.Close()
	}()
	_ = s.SetReadDeadline(time.Now().Add(5 * time.Second))
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(s, hdr); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, binary.BigEndian.Uint16(hdr[3:]))
	if _, err := io.ReadFull(s, body); err != nil {
		t.Fatal(err)
	}
	return append(hdr, body...)
}

// splitRecord re-frames one TLS record as two, each carrying half the payload.
func splitRecord(rec []byte) []byte {
	payload := rec[5:]
	half := len(payload) / 2
	frame := func(p []byte) []byte {
		h := []byte{rec[0], rec[1], rec[2], 0, 0}
		binary.BigEndian.PutUint16(h[3:], uint16(len(p)))
		return append(h, p...)
	}
	return append(frame(payload[:half]), frame(payload[half:])...)
}

func TestClassifyTunnelPreamble(t *testing.T) {
	hello := clientHello(t, &tls.Config{ServerName: "evil.example", InsecureSkipVerify: true})
	noSNI := clientHello(t, &tls.Config{InsecureSkipVerify: true})
	cases := []struct {
		name  string
		in    []byte
		kind  string
		names []string
		done  bool
		err   bool
	}{
		{"tls sni", hello, "tls", []string{"evil.example"}, true, false},
		{"tls sni split across records", splitRecord(hello), "tls", []string{"evil.example"}, true, false},
		{"tls truncated", hello[:len(hello)-10], "tls", nil, false, false},
		{"tls header only", hello[:3], "tls", nil, false, false},
		{"tls without sni", noSNI, "tls", nil, true, false},
		{"tls not a client hello", []byte{0x16, 0x03, 0x01, 0x00, 0x04, 0x02, 0x00, 0x00, 0x00}, "tls", nil, true, true},
		{"tls oversized record", []byte{0x16, 0x03, 0x01, 0xff, 0xff}, "tls", nil, true, true},
		{"tls garbage body", []byte{0x16, 0x03, 0x01, 0x00, 0x06, 0x01, 0x00, 0x00, 0x02, 0x03, 0x03}, "tls", nil, true, true},
		{"http host", []byte("GET / HTTP/1.1\r\nHost: Evil.Example:8080\r\n\r\n"), "http", []string{"Evil.Example"}, true, false},
		{"http absolute form", []byte("GET http://evil.example/ HTTP/1.1\r\nHost: ok.example\r\n\r\n"), "http", []string{"evil.example", "ok.example"}, true, false},
		{"http ipv6 host", []byte("POST / HTTP/1.1\r\nHost: [2001:db8::1]:80\r\n\r\n"), "http", []string{"2001:db8::1"}, true, false},
		{"http lf only", []byte("GET / HTTP/1.1\nHost: evil.example\n\n"), "http", []string{"evil.example"}, true, false},
		{"http 1.0 no host", []byte("GET / HTTP/1.0\r\n\r\n"), "http", nil, true, false},
		{"http head incomplete", []byte("GET / HTTP/1.1\r\nHost: evil"), "http", nil, false, false},
		{"http two hosts", []byte("GET / HTTP/1.1\r\nHost: a.example\r\nHost: b.example\r\n\r\n"), "http", nil, true, true},
		{"method prefix", []byte("GE"), "", nil, false, false},
		{"ssh banner", []byte("SSH-2.0-OpenSSH_9.6 Ubuntu\r\n"), "", nil, true, false},
		{"binary", []byte{0x00, 0x01, 0x02}, "", nil, true, false},
		{"h2 preface", []byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"), "", nil, true, false},
	}
	for _, c := range cases {
		kind, names, done, err := classifyTunnelPreamble(c.in)
		if kind != c.kind || !slices.Equal(names, c.names) || done != c.done || (err != nil) != c.err {
			t.Errorf("%s: kind=%q names=%q done=%v err=%v, want %q %q %v err=%v", c.name, kind, names, done, err, c.kind, c.names, c.done, c.err)
		}
	}
}

func TestTunnelNameAllowed(t *testing.T) {
	pol, err := NewEgressPolicy("t", []string{"allowed.example"}, []string{"198.51.100.0/24"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pol.SetDeny([]DenyRule{{Kind: "exact_domain", Pattern: "blocked.allowed.example"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		target, name string
		want         bool
	}{
		{"allowed.example", "", true},
		{"allowed.example", "ALLOWED.example.", true},
		{"cdn.example", "cdn.example", true}, // the target itself, whatever the scope said about it
		{"allowed.example", "www.allowed.example", true},
		{"allowed.example", "evil.example", false},
		{"allowed.example", "blocked.allowed.example", false},
		{"198.51.100.7", "198.51.100.7", true},
		{"198.51.100.7", "198.51.100.8", true},
		{"198.51.100.7", "203.0.113.1", false},
		{"[2001:db8::1]", "2001:db8::1", true},
		{"198.51.100.7", "evil.example", false},
	} {
		if got := tunnelNameAllowed(pol, c.target, c.name); got != c.want {
			t.Errorf("tunnelNameAllowed(%q, %q) = %v, want %v", c.target, c.name, got, c.want)
		}
	}
}

// directProxy serves an egress proxy without capture on pol and returns its
// address and a SOCKS5 address.
func directProxy(t *testing.T, pol *EgressPolicy) (httpAddr, socksAddr string) {
	t.Helper()
	ep := NewEgressProxy(pol)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: ep, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	sln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = sln.Close() })
	go func() { _ = ep.ServeSOCKS5(ctx, sln) }()
	return ln.Addr().String(), sln.Addr().String()
}

func waitAudit(t *testing.T, logFile, decision, host string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, e := range auditEntries(t, logFile) {
			if e.Decision == decision && e.Host == host {
				return
			}
		}
	}
	t.Fatalf("no %s audit entry for %s: %+v", decision, host, auditEntries(t, logFile))
}

// A CONNECT or SOCKS5 tunnel to an allowed name is refused when the TLS SNI
// or the HTTP Host sent into it names a host the policy does not allow, the
// CDN fronting case. A name the policy allows, the target's own name and a
// server-first protocol still pass.
func TestEgressProxyTunnelNameCheck(t *testing.T) {
	pol, logFile := captureTestPolicy(t)
	proxyAddr, socksAddr := directProxy(t, pol)

	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tls-target")
	}))
	defer secure.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain-target")
	}))
	defer plain.Close()
	_, securePort, _ := net.SplitHostPort(strings.TrimPrefix(secure.URL, "https://"))
	_, plainPort, _ := net.SplitHostPort(strings.TrimPrefix(plain.URL, "http://"))

	pu, _ := url.Parse("http://" + proxyAddr)
	get := func(sni string) (string, error) {
		client := &http.Client{Transport: &http.Transport{
			Proxy:             http.ProxyURL(pu),
			TLSClientConfig:   &tls.Config{ServerName: sni, InsecureSkipVerify: true},
			DisableKeepAlives: true,
		}, Timeout: 10 * time.Second}
		resp, err := client.Get("https://allowed.example:" + securePort + "/")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	for _, sni := range []string{"", "allowed.example", "www.allowed.example"} {
		if body, err := get(sni); err != nil || body != "tls-target" {
			t.Fatalf("SNI %q: %q %v", sni, body, err)
		}
	}
	if body, err := get("evil.example"); err == nil {
		t.Fatalf("SNI evil.example through a CONNECT to allowed.example: %q", body)
	}
	waitAudit(t, logFile, EgressDecisionDenySNIMismatch, "evil.example")

	// Plain HTTP sent into a CONNECT tunnel.
	connectHTTP := func(host string) (string, error) {
		c, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
		if err != nil {
			return "", err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		fmt.Fprintf(c, "CONNECT allowed.example:%s HTTP/1.1\r\nHost: allowed.example:%s\r\n\r\n", plainPort, plainPort)
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil || resp.StatusCode != 200 {
			return "", fmt.Errorf("CONNECT: %v %v", resp, err)
		}
		fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host)
		resp, err = http.ReadResponse(br, nil)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	if body, err := connectHTTP("allowed.example"); err != nil || body != "plain-target" {
		t.Fatalf("Host allowed.example: %q %v", body, err)
	}
	if body, err := connectHTTP("evil.example"); err == nil {
		t.Fatalf("Host evil.example through a CONNECT to allowed.example: %q", body)
	}
	waitAudit(t, logFile, EgressDecisionDenyHostMismatch, "evil.example")

	// SOCKS5 with a domain target.
	socksTLS := func(sni string) error {
		c, err := net.DialTimeout("tcp", socksAddr, 5*time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = c.Write([]byte{0x05, 0x01, 0x00})
		reply := make([]byte, 2)
		if _, err := io.ReadFull(c, reply); err != nil {
			return err
		}
		port, _ := strconv.Atoi(securePort)
		name := "allowed.example"
		req := append([]byte{0x05, 0x01, 0x00, 0x03, byte(len(name))}, name...)
		req = binary.BigEndian.AppendUint16(req, uint16(port))
		_, _ = c.Write(req)
		resp := make([]byte, 10)
		if _, err := io.ReadFull(c, resp); err != nil || resp[1] != 0x00 {
			return fmt.Errorf("SOCKS5 reply %v %v", resp, err)
		}
		tc := tls.Client(c, &tls.Config{ServerName: sni, InsecureSkipVerify: true})
		return tc.Handshake()
	}
	if err := socksTLS("allowed.example"); err != nil {
		t.Fatalf("SOCKS5 SNI allowed.example: %v", err)
	}
	if err := socksTLS("evil.example"); err == nil {
		t.Fatal("SOCKS5 SNI evil.example through allowed.example completed a handshake")
	}
	waitAudit(t, logFile, EgressDecisionDenySNIMismatch, "evil.example")

	// A server-first protocol gets its banner through before the client speaks.
	bannerLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bannerLn.Close()
	go func() {
		for {
			c, err := bannerLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.WriteString(c, "220 banner\r\n")
				line, _ := bufio.NewReader(c).ReadString('\n')
				_, _ = io.WriteString(c, "echo "+line)
			}()
		}
	}()
	_, bannerPort, _ := net.SplitHostPort(bannerLn.Addr().String())
	c, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second)) // well under tunnelPreambleTimeout
	fmt.Fprintf(c, "CONNECT allowed.example:%s HTTP/1.1\r\nHost: allowed.example\r\n\r\n", bannerPort)
	br := bufio.NewReader(c)
	if resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect}); err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT banner: %v %v", resp, err)
	}
	if line, err := br.ReadString('\n'); err != nil || line != "220 banner\r\n" {
		t.Fatalf("banner = %q %v", line, err)
	}
	_, _ = io.WriteString(c, "HELO x\r\n")
	if line, err := br.ReadString('\n'); err != nil || line != "echo HELO x\r\n" {
		t.Fatalf("echo = %q %v", line, err)
	}
}
