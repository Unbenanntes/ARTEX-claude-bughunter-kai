package traffic

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// hostLog is a test server handler that answers and remembers the Host of
// every request it gets.
type hostLog struct {
	name  string
	mu    sync.Mutex
	hosts []string
}

func (h *hostLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.hosts = append(h.hosts, r.Host)
	h.mu.Unlock()
	_, _ = fmt.Fprintf(w, "%s %s %s", h.name, r.Proto, r.Host)
}

func (h *hostLog) seen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.hosts)
}

// doHost sends GET rawURL with the Host header (HTTP/1) or :authority
// (HTTP/2) set to host, and returns the status and body.
func doHost(t *testing.T, c *http.Client, rawURL, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	resp, err := c.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// testTunnelHostCheck allows vhost.example for task 7 only, as a task whose
// scope holds that name would.
func testTunnelHostCheck(taskID, target, name string) bool {
	return taskID == "7" && target == "target.example" && name == "vhost.example"
}

// Inside an intercepted TLS tunnel of a pinned connection, over HTTP/1.1 and
// HTTP/2, a request may name the tunnel target or a host the task policy
// allows (it then travels over the tunnel, as a virtual-host test needs);
// any other name is refused with 403 and reaches no server. Each request
// opens its own tunnel: go-mitmproxy keys its upstream client by the request's
// host, so a second name on one tunnel shares the connection unreliably, as it
// did before this check.
func TestTunnelInnerHostChecked(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "http1", true: "http2"}[h2], func(t *testing.T) {
			target := &hostLog{name: "target"}
			srv := httptest.NewUnstartedServer(target)
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			defer srv.Close()
			other := &hostLog{name: "other"}
			otherSrv := httptest.NewTLSServer(other)
			defer otherSrv.Close()
			pin := &pinRoutes{routes: map[string]string{
				"target.example:443": strings.TrimPrefix(srv.URL, "https://"),
				"out.example:443":    strings.TrimPrefix(otherSrv.URL, "https://"),
			}}
			tr, _, proxyURL := startProxy(t)
			tr.SetTunnelHostCheck(testTunnelHostCheck)
			client := pinnedClientForTask(t, tr, proxyURL, "7", pin)
			client.Transport.(*http.Transport).ForceAttemptHTTP2 = h2
			client.Transport.(*http.Transport).DisableKeepAlives = true
			proto := "HTTP/1.1"
			if h2 {
				proto = "HTTP/2.0"
			}

			for _, tc := range []struct {
				host, want string
				code       int
			}{
				{"target.example", "target " + proto + " target.example", 200},
				{"vhost.example", "target " + proto + " vhost.example", 200},
				{"out.example", "", http.StatusForbidden},
				{"Target.Example.", "target " + proto + " Target.Example.", 200},
			} {
				code, body := doHost(t, client, "https://target.example/x", tc.host)
				if code != tc.code || (tc.want != "" && body != tc.want) {
					t.Errorf("Host %s: %d %q, want %d %q", tc.host, code, body, tc.code, tc.want)
				}
			}
			if got := target.seen(); slices.Contains(got, "out.example") {
				t.Errorf("the tunnel target got a request for out.example: %q", got)
			}
			if got := other.seen(); len(got) != 0 {
				t.Errorf("out.example was reached: %q", got)
			}
			for _, addr := range pin.seen() {
				if addr != "target.example:443" {
					t.Errorf("the pin dialled %s", addr)
				}
			}
		})
	}
}

// Without a policy check (none installed, or no task to ask about) a pinned
// connection refuses another name in a tunnel. A connection without a policy
// leg (an operator's browser on the open proxy) forwards it as before.
func TestTunnelInnerHostFailsClosed(t *testing.T) {
	target := &hostLog{name: "target"}
	srv := httptest.NewTLSServer(target)
	defer srv.Close()
	pin := &pinRoutes{routes: map[string]string{"target.example:443": strings.TrimPrefix(srv.URL, "https://")}}
	tr, _, proxyURL := startProxy(t)

	if code, body := doHost(t, pinnedClientForTask(t, tr, proxyURL, "7", pin), "https://target.example/", "vhost.example"); code != http.StatusForbidden {
		t.Fatalf("no check installed: %d %q, want 403", code, body)
	}
	tr.SetTunnelHostCheck(testTunnelHostCheck)
	if code, body := doHost(t, pinnedClient(t, tr, proxyURL, pin), "https://target.example/", "vhost.example"); code != http.StatusForbidden {
		t.Fatalf("pin without a task: %d %q, want 403", code, body)
	}

	// The open proxy has no policy: the request goes to the tunnel target as sent.
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	code, body := doHost(t, proxyClient(t, tr, proxyURL), "https://localhost:"+port+"/", "unrelated.example")
	if code != 200 || body != "target HTTP/1.1 unrelated.example" {
		t.Fatalf("connection without a leg: %d %q", code, body)
	}
}

// An absolute http:// request inside a TLS tunnel names a connection the
// tunnel does not carry. go-mitmproxy would dial it directly from the panel;
// on a pinned connection it goes through the pin instead, which decides it.
func TestTunnelAbsoluteHTTPRequestUsesThePin(t *testing.T) {
	target := &hostLog{name: "target"}
	srv := httptest.NewTLSServer(target)
	defer srv.Close()
	inner := &hostLog{name: "inner"}
	plain := httptest.NewServer(inner)
	defer plain.Close()
	pin := &pinRoutes{routes: map[string]string{
		"target.example:443": strings.TrimPrefix(srv.URL, "https://"),
		"inner.example:80":   strings.TrimPrefix(plain.URL, "http://"),
	}}
	tr, _, proxyURL := startProxy(t)
	tr.SetTunnelHostCheck(testTunnelHostCheck)

	pem, err := os.ReadFile(tr.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	u, _ := url.Parse(proxyURL)
	send := func(requestTarget, host string) string {
		t.Helper()
		conn, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		release, err := tr.PinUpstream(t.Context(), conn.LocalAddr(), "7", pin.dial)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		fmt.Fprintf(conn, "CONNECT target.example:443 HTTP/1.1\r\nHost: target.example:443\r\n\r\n")
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("CONNECT: %v %v", resp, err)
		}
		tc := tls.Client(conn, &tls.Config{ServerName: "target.example", RootCAs: pool, NextProtos: []string{"http/1.1"}})
		fmt.Fprintf(tc, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", requestTarget, host)
		resp, err = http.ReadResponse(bufio.NewReader(tc), nil)
		if err != nil {
			t.Fatalf("GET %s: %v", requestTarget, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return strconv.Itoa(resp.StatusCode) + " " + string(body)
	}

	if got := send("http://inner.example/a", "inner.example"); got != "200 inner HTTP/1.1 inner.example" {
		t.Fatalf("absolute http:// in the tunnel: %q", got)
	}
	if got := send("http://refused.example/b", "refused.example"); strings.HasPrefix(got, "200") {
		t.Fatalf("a target the pin refuses answered: %q", got)
	}
	// Before this check go-mitmproxy dialled such a request itself: a loopback
	// address of the panel answered without the pin being asked.
	loop := strings.TrimPrefix(plain.URL, "http://")
	if got := send(plain.URL+"/loop", loop); strings.HasPrefix(got, "200") {
		t.Fatalf("a loopback address the pin refuses answered: %q", got)
	}
	want := []string{"target.example:443", "inner.example:80", "target.example:443", "refused.example:80", "target.example:443", loop}
	if got := pin.seen(); !slices.Equal(got, want) {
		t.Fatalf("the pin dialled %q, want %q", got, want)
	}
	if got := target.seen(); len(got) != 0 {
		t.Fatalf("the tunnel target got %q", got)
	}
	if got := inner.seen(); !slices.Equal(got, []string{"inner.example"}) {
		t.Fatalf("the plain server got %q", got)
	}
}

// A sandbox worker's chained connection is intercepted even for a host marked
// for passthrough, so its requests stay checked: a worker could otherwise get
// a host marked on purpose and then send any Host through a raw tunnel.
func TestChainedConnectionIgnoresPassthrough(t *testing.T) {
	target := &hostLog{name: "target"}
	srv := httptest.NewTLSServer(target)
	defer srv.Close()
	leg := startDirectLeg(t, map[string]string{"target.example:443": strings.TrimPrefix(srv.URL, "https://")})
	tr, _, proxyURL := startProxy(t)
	tr.SetTunnelHostCheck(testTunnelHostCheck)
	tr.pass.Store("target.example", time.Now().Add(time.Hour))
	u, _ := url.Parse(proxyURL)
	u.User = url.UserPassword(CaptureMarkerUser, strconv.Itoa(leg.port())+":"+tr.CaptureToken()+":7")
	client := proxyClient(t, tr, u.String())
	client.Transport.(*http.Transport).DisableKeepAlives = true

	if code, body := doHost(t, client, "https://target.example/", "target.example"); code != 200 || body != "target HTTP/1.1 target.example" {
		t.Fatalf("chained request: %d %q", code, body)
	}
	if code, body := doHost(t, client, "https://target.example/", "out.example"); code != http.StatusForbidden {
		t.Fatalf("chained request for out.example: %d %q, want 403", code, body)
	}
	if got := target.seen(); !slices.Equal(got, []string{"target.example"}) {
		t.Fatalf("the target got %q", got)
	}
	waitFor(t, "recorded chained exchange", func() bool {
		ex, err := tr.Search("target.example", 0, 10)
		return err == nil && len(ex) == 1
	})
}
