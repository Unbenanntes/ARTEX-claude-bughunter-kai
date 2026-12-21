package traffic

import (
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// addrConn is a net.Conn with fixed addresses, for sameHostConn.
type addrConn struct {
	net.Conn
	local, remote net.Addr
}

func (c addrConn) LocalAddr() net.Addr  { return c.local }
func (c addrConn) RemoteAddr() net.Addr { return c.remote }

func tcpAddr(t *testing.T, s string) net.Addr {
	t.Helper()
	a, err := net.ResolveTCPAddr("tcp", s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestSameHostConn(t *testing.T) {
	cases := []struct {
		local, remote string
		want          bool
	}{
		{"127.0.0.1:8788", "127.0.0.1:50000", true},
		{"[::1]:8788", "[::1]:50000", true},
		{"[::ffff:127.0.0.1]:8788", "[::ffff:127.0.0.1]:50000", true},
		// A client in this network namespace dialling the container address.
		{"172.18.0.5:8788", "172.18.0.5:50000", true},
		// The Docker host through a published port arrives from the gateway.
		{"172.18.0.5:8788", "172.18.0.1:50000", false},
		// Another container on a shared network.
		{"172.18.0.5:8788", "172.18.0.7:50000", false},
	}
	for _, c := range cases {
		conn := addrConn{local: tcpAddr(t, c.local), remote: tcpAddr(t, c.remote)}
		if got := sameHostConn(conn); got != c.want {
			t.Errorf("local %s remote %s: sameHostConn = %v, want %v", c.local, c.remote, got, c.want)
		}
	}
	if sameHostConn(nil) {
		t.Error("nil conn: sameHostConn = true")
	}
}

func TestCaptureProxyOpenFromEnv(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "off": false, "1": true, "TRUE": true, "yes": true, "maybe": false} {
		t.Setenv(CaptureProxyOpenEnv, v)
		if got := captureProxyOpenFromEnv(); got != want {
			t.Errorf("%s=%q: open = %v, want %v", CaptureProxyOpenEnv, v, got, want)
		}
	}
}

// An unauthenticated client connection that is not from this host is refused
// unless the proxy is opened explicitly; a local one, and a remote one with
// valid task credentials, are admitted as before.
func TestAdmitRefusesUnauthenticatedRemoteClients(t *testing.T) {
	const remote, local = "172.18.0.1:40000", "127.0.0.1:40001"
	newTraffic := func(open bool) *Traffic {
		tr := &Traffic{taskAuthKey: []byte("test-task-auth-key"), openProxy: open}
		tr.conns.Store(connKey(remote), "remote-conn")
		tr.conns.Store(connKey(local), "local-conn")
		tr.localConns.Store("local-conn", struct{}{})
		return tr
	}
	request := func(peer, proxyAuth string) *http.Request {
		r := httptest.NewRequest("CONNECT", "http://target.example:443", nil)
		r.RemoteAddr = peer
		if proxyAuth != "" {
			r.Header.Set("Proxy-Authorization", proxyAuth)
		}
		return r
	}

	tr := newTraffic(false)
	if ok, err := tr.admit(nil, request(remote, "")); ok || err == nil {
		t.Errorf("remote without credentials: admit = %v, %v; want refused", ok, err)
	}
	if ok, err := tr.admit(nil, request(remote, "Basic "+base64.StdEncoding.EncodeToString([]byte("artex-task:bogus.sig")))); ok || err == nil {
		t.Errorf("remote with forged credentials: admit = %v, %v; want refused", ok, err)
	}
	if ok, err := tr.admit(nil, request(local, "")); !ok || err != nil {
		t.Errorf("local without credentials: admit = %v, %v; want admitted", ok, err)
	}

	u, err := url.Parse(tr.TaskProxyURL("http://127.0.0.1:8788", "42", false))
	if err != nil || u.User == nil {
		t.Fatalf("TaskProxyURL: %v %v", u, err)
	}
	pass, _ := u.User.Password()
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pass))
	if ok, err := tr.admit(nil, request(remote, auth)); !ok || err != nil {
		t.Errorf("remote with task credentials: admit = %v, %v; want admitted", ok, err)
	}

	open := newTraffic(true)
	if ok, err := open.admit(nil, request(remote, "")); !ok || err != nil {
		t.Errorf("%s=1, remote without credentials: admit = %v, %v; want admitted", CaptureProxyOpenEnv, ok, err)
	}
}
