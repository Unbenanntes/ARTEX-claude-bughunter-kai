package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The embedded profile is Docker's default, byte for byte, as published in
// github.com/moby/profiles at seccomp/v0.3.0. Updating it is a reviewed change.
func TestDockerDefaultSeccompIsPinned(t *testing.T) {
	sum := sha256.Sum256(dockerDefaultSeccomp)
	if got, want := hex.EncodeToString(sum[:]), "6416b47770785a41ac59073cdc77d9fe98517df2799dc83ef207e622de3053f6"; got != want {
		t.Fatalf("sandbox/seccomp/docker-default.json sha256 = %s, want %s", got, want)
	}
}

type seccompRule struct {
	Names  []string `json:"names"`
	Action string   `json:"action"`
	Args   []struct {
		Index    int    `json:"index"`
		Value    uint64 `json:"value"`
		ValueTwo uint64 `json:"valueTwo"`
		Op       string `json:"op"`
	} `json:"args"`
	Includes struct {
		Caps   []string `json:"caps"`
		Arches []string `json:"arches"`
	} `json:"includes"`
	Excludes struct {
		Caps   []string `json:"caps"`
		Arches []string `json:"arches"`
	} `json:"excludes"`
}

func seccompRules(t *testing.T, raw []byte) (string, []seccompRule) {
	t.Helper()
	var p struct {
		DefaultAction string        `json:"defaultAction"`
		Syscalls      []seccompRule `json:"syscalls"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p.DefaultAction, p.Syscalls
}

// The browser profile differs from Docker's default only in what Chromium's
// namespace sandbox needs: clone and unshare may create user, PID and network
// namespaces (not mount, cgroup, UTS or IPC ones), and chroot is allowed.
func TestBrowserSeccompProfileAddsOnlyChromiumSandboxNamespaces(t *testing.T) {
	derived, err := browserSeccompProfile()
	if err != nil {
		t.Fatal(err)
	}
	baseAction, base := seccompRules(t, dockerDefaultSeccomp)
	action, rules := seccompRules(t, []byte(derived))
	if action != baseAction || action != "SCMP_ACT_ERRNO" {
		t.Fatalf("default action %q, want Docker's %q", action, baseAction)
	}
	if len(rules) != len(base)+2 {
		t.Fatalf("derived profile has %d rules, want Docker's %d plus unshare and chroot", len(rules), len(base))
	}
	changed := 0
	for i := range base {
		if !slices.Equal(base[i].Names, rules[i].Names) || base[i].Action != rules[i].Action {
			t.Fatalf("rule %d changed: %+v -> %+v", i, base[i], rules[i])
		}
		a, _ := json.Marshal(base[i])
		b, _ := json.Marshal(rules[i])
		if string(a) == string(b) {
			continue
		}
		changed++
		if !slices.Equal(rules[i].Names, []string{"clone"}) || len(rules[i].Includes.Arches) > 0 {
			t.Fatalf("rule %d (%v) changed; only the clone flag rule may", i, rules[i].Names)
		}
		if !slices.Contains(rules[i].Excludes.Caps, "CAP_SYS_ADMIN") {
			t.Fatalf("clone rule lost its CAP_SYS_ADMIN exclusion: %+v", rules[i])
		}
	}
	if changed != 1 {
		t.Fatalf("%d rules changed, want exactly the clone flag rule", changed)
	}
	extra := rules[len(base):]
	if !slices.Equal(extra[0].Names, []string{"unshare"}) || !slices.Equal(extra[1].Names, []string{"chroot"}) {
		t.Fatalf("added rules = %v, %v; want unshare, chroot", extra[0].Names, extra[1].Names)
	}
	for _, r := range []seccompRule{rules[slices.IndexFunc(rules, func(r seccompRule) bool {
		return slices.Equal(r.Names, []string{"clone"}) && len(r.Args) == 1 && r.Args[0].Value == browserDeniedNamespaces
	})], extra[0]} {
		if len(r.Args) != 1 || r.Args[0].Op != "SCMP_CMP_MASKED_EQ" || r.Args[0].Index != 0 || r.Args[0].ValueTwo != 0 {
			t.Fatalf("%v: want one masked-equal flag check on argument 0, got %+v", r.Names, r.Args)
		}
		mask := r.Args[0].Value
		for name, flag := range map[string]uint64{"NEWNS": cloneNewNS, "NEWCGROUP": cloneNewCgroup, "NEWUTS": cloneNewUTS, "NEWIPC": cloneNewIPC} {
			if mask&flag == 0 {
				t.Errorf("%v: CLONE_%s is not refused", r.Names, name)
			}
		}
		for name, flag := range map[string]uint64{"NEWUSER": cloneNewUser, "NEWPID": cloneNewPID, "NEWNET": cloneNewNet} {
			if mask&flag != 0 {
				t.Errorf("%v: CLONE_%s is refused; Chromium's sandbox needs it", r.Names, name)
			}
		}
	}
	// Mount and the other administration calls stay CAP_SYS_ADMIN-only.
	for _, r := range rules {
		if slices.Contains(r.Names, "mount") && len(r.Includes.Caps) == 0 {
			t.Fatalf("mount allowed without CAP_SYS_ADMIN: %+v", r)
		}
	}
}

func TestBrowserChromiumArgs(t *testing.T) {
	args := browserChromiumArgs("42", true, "")
	for _, want := range []string{"--headless=new", "--remote-debugging-pipe", "--proxy-server=http://artex-egress-42:3128",
		"--proxy-bypass-list=<-loopback>", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp"} {
		if !slices.Contains(args, want) {
			t.Errorf("args lack %q: %v", want, args)
		}
	}
	for _, a := range args {
		if a == "--no-sandbox" || strings.HasPrefix(a, "--remote-debugging-port") || strings.HasPrefix(a, "--remote-debugging-address") ||
			a == "--ignore-certificate-errors" || strings.HasPrefix(a, "--ignore-certificate-errors-spki-list") {
			t.Errorf("unexpected %q with the sandbox on and capture off", a)
		}
	}
	if args[len(args)-1] != "about:blank" {
		t.Errorf("last argument %q, want about:blank", args[len(args)-1])
	}
	off := browserChromiumArgs("42", false, "c3BraQ==")
	if !slices.Contains(off, "--no-sandbox") || !slices.Contains(off, "--ignore-certificate-errors-spki-list=c3BraQ==") || slices.Contains(off, "--ignore-certificate-errors") {
		t.Errorf("sandbox off + capture args = %v", off)
	}
}

func dockerFrame(stream byte, p []byte) []byte {
	hdr := make([]byte, 8)
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(p)))
	return append(hdr, p...)
}

func TestDemuxBrowserStreamSplitsMessagesAcrossFrames(t *testing.T) {
	var in bytes.Buffer
	in.Write(dockerFrame(1, []byte(`{"id":1}`+"\x00"+`{"id"`)))
	in.Write(dockerFrame(2, []byte("chromium says hi\n")))
	in.Write(dockerFrame(1, []byte(`:2}`+"\x00\x00")))
	var msgs []string
	var stderr bytes.Buffer
	err := demuxBrowserStream(&in, func(m []byte) error { msgs = append(msgs, string(m)); return nil }, func(p []byte) { stderr.Write(p) })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(msgs, []string{`{"id":1}`, `{"id":2}`}) {
		t.Fatalf("messages = %q", msgs)
	}
	if stderr.String() != "chromium says hi\n" {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestDemuxBrowserStreamRefusesAnOversizedMessage(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 1<<20)
	r, w := io.Pipe()
	go func() {
		for i := 0; i <= MaxBrowserMessageBytes>>20; i++ {
			if _, err := w.Write(dockerFrame(1, big)); err != nil {
				return
			}
		}
		w.Close()
	}()
	err := demuxBrowserStream(r, func([]byte) error { t.Fatal("no message expected"); return nil }, nil)
	r.Close()
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want a size refusal", err)
	}
}

// fakeBrowserBackend is a Backend that can open browser sessions: the
// "container" echoes every DevTools message back on stdout.
type fakeBrowserBackend struct {
	*fakeBackend
	mu     sync.Mutex
	req    BrowserRequest
	closed chan struct{}
	err    error
}

func (f *fakeBrowserBackend) Browser(_ context.Context, taskID string, req BrowserRequest) (*BrowserSession, error) {
	f.mu.Lock()
	f.req = req
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	runner, chromium := net.Pipe()
	go fakeChromium(chromium)
	var once sync.Once
	return &BrowserSession{Conn: runner, Sandbox: true, Close: func() {
		runner.Close()
		once.Do(func() { close(f.closed) })
	}}, nil
}

// fakeChromium reads NUL-terminated messages and answers each with
// {"echo":<message>} framed as Docker stdout, plus a stderr line.
func fakeChromium(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	_, _ = c.Write(dockerFrame(2, []byte("DevTools listening on pipe\n")))
	for {
		msg, err := br.ReadBytes(0)
		if err != nil {
			return
		}
		out := fmt.Appendf(nil, `{"echo":%s}`, msg[:len(msg)-1])
		// Split the reply over two frames, as Docker may.
		half := len(out) / 2
		if _, err := c.Write(dockerFrame(1, out[:half])); err != nil {
			return
		}
		if _, err := c.Write(dockerFrame(1, append(out[half:], 0))); err != nil {
			return
		}
	}
}

func newBrowserRunner(t *testing.T, backend Backend) (*httptest.Server, *Client) {
	t.Helper()
	rs, err := NewRunnerServer("super-runner-tok", "test", backend)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(rs.Handler())
	t.Cleanup(srv.Close)
	return srv, NewClient(srv.URL, "super-runner-tok")
}

func TestBrowserSessionRelaysDevToolsMessages(t *testing.T) {
	fb := &fakeBrowserBackend{fakeBackend: newFakeBackend(), closed: make(chan struct{})}
	_, c := newBrowserRunner(t, fb)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, sandboxed, err := c.OpenBrowser(ctx, "42", BrowserRequest{ScopeDomains: []string{"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if !sandboxed {
		t.Error("session should report Chromium's sandbox")
	}
	fb.mu.Lock()
	if !slices.Equal(fb.req.ScopeDomains, []string{"example.com"}) {
		t.Errorf("backend got scope %v", fb.req.ScopeDomains)
	}
	fb.mu.Unlock()
	for i := 1; i <= 3; i++ {
		if err := ws.WriteMessage(websocket.TextMessage, fmt.Appendf(nil, `{"id":%d}`, i)); err != nil {
			t.Fatal(err)
		}
		_, got, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf(`{"echo":{"id":%d}}`, i); string(got) != want {
			t.Fatalf("reply %q, want %q", got, want)
		}
	}
	ws.Close()
	select {
	case <-fb.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the panel socket did not end the session")
	}
}

func TestBrowserSessionEndsOnANulByte(t *testing.T) {
	fb := &fakeBrowserBackend{fakeBackend: newFakeBackend(), closed: make(chan struct{})}
	_, c := newBrowserRunner(t, fb)
	ws, _, err := c.OpenBrowser(context.Background(), "42", BrowserRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.WriteMessage(websocket.TextMessage, []byte("{\"id\":1}\x00{\"id\":2}"))
	select {
	case <-fb.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("a message with a NUL byte did not end the session")
	}
}

func TestBrowserEndpointRefusals(t *testing.T) {
	fb := &fakeBrowserBackend{fakeBackend: newFakeBackend(), closed: make(chan struct{})}
	srv, c := newBrowserRunner(t, fb)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/tasks/42/browser"

	// No token.
	_, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated dial: err %v, resp %v", err, resp)
	}
	// A browser page (any Origin) is refused even with the token.
	hdr := http.Header{"Authorization": {"Bearer super-runner-tok"}, "Origin": {"http://evil.example"}}
	_, resp, err = websocket.DefaultDialer.Dial(wsURL, hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("dial with Origin: err %v, resp %v", err, resp)
	}
	// The request cannot name an image, mounts or anything else.
	hdr.Del("Origin")
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatal(err)
	}
	_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"image":"alpine","binds":["/:/host"]}`))
	var ready BrowserReady
	if err := ws.ReadJSON(&ready); err != nil {
		t.Fatal(err)
	}
	ws.Close()
	if ready.OK || ready.Status != http.StatusBadRequest {
		t.Fatalf("unknown fields: %+v, want a 400 refusal", ready)
	}
	// An invalid capture state is refused like an exec request's.
	if _, _, err := c.OpenBrowser(context.Background(), "42", BrowserRequest{Capture: &ExecCapture{Token: "not a token", CACertPEM: "x"}}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("invalid capture: err %v, want ErrBadRequest", err)
	}
	// Scope entries are filtered as for an exec: an invalid entry never
	// reaches the backend.
	if ws, _, err := c.OpenBrowser(context.Background(), "42", BrowserRequest{ScopeCIDRs: []string{"10.0.0.0/8,0.0.0.0/0", "203.0.113.0/24"}}); err != nil {
		t.Fatal(err)
	} else {
		ws.Close()
	}
	fb.mu.Lock()
	gotCIDRs := fb.req.ScopeCIDRs
	fb.mu.Unlock()
	if !slices.Equal(gotCIDRs, []string{"203.0.113.0/24"}) {
		t.Fatalf("backend got CIDRs %v, want only the valid one", gotCIDRs)
	}
	// A bad task id never reaches the backend.
	if _, _, err := c.OpenBrowser(context.Background(), "../x", BrowserRequest{}); err == nil {
		t.Fatal("invalid task id accepted")
	}
	// Backend errors keep their kind.
	fb.err = fmt.Errorf("%w: no such image", ErrDockerUnavailable)
	if _, _, err := c.OpenBrowser(context.Background(), "42", BrowserRequest{}); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("backend failure: err %v, want ErrDockerUnavailable", err)
	}
	// A backend without browser support (Kubernetes) is refused before the upgrade.
	_, c2 := newBrowserRunner(t, newFakeBackend())
	if _, _, err := c2.OpenBrowser(context.Background(), "42", BrowserRequest{}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("non-Docker backend: err %v, want ErrBadRequest", err)
	}
}

// browserDocker is a Docker API fake for the browser container: it records
// every create spec and plays Chromium on the attach stream.
type browserDocker struct {
	mu      sync.Mutex
	specs   map[string]map[string]any
	removed []string
	started []string
}

func (f *browserDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/networks":
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"Name": DefaultEgressNet, "Driver": "bridge", "IPAM": map[string]any{"Config": []map[string]string{{"Subnet": "172.30.0.0/24", "Gateway": "172.30.0.1"}}}},
		})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/networks/artex-task-"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Internal": true, "Driver": "bridge", "Options": fakeIsolatedBridgeOptions(),
			"Labels": map[string]string{LabelManagedBy: ManagedByRunner, LabelTask: strings.TrimPrefix(p, "/networks/artex-task-")},
		})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/networks/"):
		_ = json.NewEncoder(w).Encode(map[string]any{"Internal": false, "Labels": map[string]string{}})
	case r.Method == http.MethodPost && p == "/containers/create":
		var spec map[string]any
		_ = json.NewDecoder(r.Body).Decode(&spec)
		name := r.URL.Query().Get("name")
		f.mu.Lock()
		if f.specs == nil {
			f.specs = map[string]map[string]any{}
		}
		f.specs[name] = spec
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": "id-" + name})
	case r.Method == http.MethodDelete && strings.HasPrefix(p, "/containers/"):
		f.mu.Lock()
		f.removed = append(f.removed, strings.TrimPrefix(p, "/containers/"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/start"):
		f.mu.Lock()
		f.started = append(f.started, strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/start"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/attach"):
		if !strings.EqualFold(r.Header.Get("Upgrade"), "tcp") || r.URL.Query().Get("stdin") != "1" {
			http.Error(w, "attach without upgrade or stdin", http.StatusBadRequest)
			return
		}
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		fmt.Fprintf(buf, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.multiplexed-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		_ = buf.Flush()
		fakeChromium(conn)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func (f *browserDocker) spec(name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.specs[name]
}

func TestDockerBrowserContainerSpec(t *testing.T) {
	for _, sandboxed := range []bool{true, false} {
		t.Run(fmt.Sprintf("chromium_sandbox=%v", sandboxed), func(t *testing.T) {
			f := &browserDocker{}
			b := newFakeDockerBackendWithConfig(t, DockerConfig{BrowserChromiumSandbox: sandboxed}, f)
			ws, au := t.TempDir(), t.TempDir()
			b.cfg.WorkspaceRoot, b.cfg.HostWorkspaceRoot = ws, ws
			b.cfg.AuditRoot, b.cfg.HostAuditRoot = au, au
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			sess, err := b.Browser(ctx, "7", BrowserRequest{ScopeDomains: []string{"example.com"}})
			if err != nil {
				t.Fatal(err)
			}
			if sess.Sandbox != sandboxed {
				t.Errorf("session sandbox %v, want %v", sess.Sandbox, sandboxed)
			}
			// The attached stream carries DevTools messages both ways.
			if _, err := sess.Conn.Write([]byte(`{"id":1}` + "\x00")); err != nil {
				t.Fatal(err)
			}
			var got []string
			done := errors.New("done")
			_ = demuxBrowserStream(sess.Conn, func(m []byte) error { got = append(got, string(m)); return done }, nil)
			if !slices.Equal(got, []string{`{"echo":{"id":1}}`}) {
				t.Fatalf("relay got %q", got)
			}

			spec := f.spec("artex-browser-7")
			if spec == nil {
				t.Fatal("no artex-browser-7 container created")
			}
			if spec["Image"] != DefaultBrowserImage || spec["User"] != "10001:10001" {
				t.Errorf("image %v user %v", spec["Image"], spec["User"])
			}
			ep, _ := json.Marshal(spec["Entrypoint"])
			if string(ep) != `["/bin/sh","-c","exec \"$0\" \"$@\" 3\u003c\u00260 4\u003e\u00261 1\u003e\u00262 0\u003c/dev/null","/usr/local/bin/artex-chromium"]` {
				t.Errorf("entrypoint %s", ep)
			}
			cmd, _ := json.Marshal(spec["Cmd"])
			if !strings.Contains(string(cmd), `"--proxy-server=http://artex-egress-7:3128"`) || strings.Contains(string(cmd), "--no-sandbox") == sandboxed {
				t.Errorf("cmd %s", cmd)
			}
			hc, _ := spec["HostConfig"].(map[string]any)
			if hc["NetworkMode"] != "artex-task-7" || hc["ReadonlyRootfs"] != true || hc["Privileged"] != nil {
				t.Errorf("network %v readonly %v privileged %v", hc["NetworkMode"], hc["ReadonlyRootfs"], hc["Privileged"])
			}
			if binds, ok := hc["Binds"]; ok {
				t.Errorf("browser container has binds %v", binds)
			}
			if caps, _ := json.Marshal(hc["CapDrop"]); string(caps) != `["ALL"]` || hc["CapAdd"] != nil || hc["Devices"] != nil {
				t.Errorf("caps drop %s add %v devices %v", caps, hc["CapAdd"], hc["Devices"])
			}
			opts, _ := hc["SecurityOpt"].([]any)
			if len(opts) == 0 || opts[0] != "no-new-privileges:true" {
				t.Errorf("security opts %v", opts)
			}
			hasSeccomp := false
			for _, o := range opts {
				if s, _ := o.(string); strings.HasPrefix(s, "seccomp=") {
					hasSeccomp = true
					if s == "seccomp=unconfined" || !strings.Contains(s, `"unshare"`) {
						t.Errorf("seccomp option is not the derived profile")
					}
				}
			}
			if hasSeccomp != sandboxed {
				t.Errorf("seccomp profile present %v, want %v", hasSeccomp, sandboxed)
			}
			if b.tasks["7"].browserID != "id-artex-browser-7" {
				t.Errorf("browser not tracked: %q", b.tasks["7"].browserID)
			}

			sess.Close()
			f.mu.Lock()
			removed := slices.Contains(f.removed, "id-artex-browser-7")
			f.mu.Unlock()
			if !removed || b.tasks["7"].browserID != "" {
				t.Errorf("closing the session did not remove the container (removed %v, tracked %q)", removed, b.tasks["7"].browserID)
			}
		})
	}
}

// Pausing or deleting a task removes its browser container.
func TestDockerBrowserRemovedOnKillAndDelete(t *testing.T) {
	f := &browserDocker{}
	b := newFakeDockerBackendWithConfig(t, DockerConfig{BrowserChromiumSandbox: true}, f)
	ws, au := t.TempDir(), t.TempDir()
	b.cfg.WorkspaceRoot, b.cfg.HostWorkspaceRoot = ws, ws
	b.cfg.AuditRoot, b.cfg.HostAuditRoot = au, au
	ctx := context.Background()
	sess, err := b.Browser(ctx, "8", BrowserRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Conn.Close()
	_ = b.Kill(ctx, "8")
	f.mu.Lock()
	removed := slices.Contains(f.removed, "id-artex-browser-8")
	f.mu.Unlock()
	if !removed || b.tasks["8"].browserID != "" {
		t.Fatalf("Kill left the browser container (removed %v)", removed)
	}
	sess2, err := b.Browser(ctx, "8", BrowserRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Conn.Close()
	f.mu.Lock()
	f.removed = nil
	f.mu.Unlock()
	if err := b.Delete(ctx, "8"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	removed = slices.Contains(f.removed, "id-artex-browser-8")
	f.mu.Unlock()
	if !removed {
		t.Fatal("Delete left the browser container")
	}
}

// The task browser image runs the panel's Chromium build: the same pinned
// Node base and Playwright release as docker/Dockerfile, installing Chromium
// where the runner starts it, for the worker uid, with no setuid helper.
func TestBrowserDockerfileMatchesPanelPlaywright(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join("..", "docker", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	panel, browser := read("Dockerfile"), read("Dockerfile.browser")
	arg := func(text, name string) string {
		m := regexp.MustCompile(`(?m)^ARG ` + name + `=(\S+)$`).FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("no ARG %s", name)
		}
		return m[1]
	}
	if p, b := arg(panel, "PLAYWRIGHT_VERSION"), arg(browser, "PLAYWRIGHT_VERSION"); p != b {
		t.Errorf("Dockerfile.browser PLAYWRIGHT_VERSION=%s, docker/Dockerfile has %s", b, p)
	}
	from := regexp.MustCompile(`(?m)^FROM (?:--\S+ )*(node:\S+@sha256:[0-9a-f]{64})`)
	pm, bm := from.FindStringSubmatch(panel), from.FindStringSubmatch(browser)
	if pm == nil || bm == nil || pm[1] != bm[1] {
		t.Errorf("Dockerfile.browser base %v, want the panel's pinned Node image %v", bm, pm)
	}
	for _, want := range []string{
		"ln -s \"$chrome\" " + BrowserExecutable,
		"--no-shell chromium",
		"find / -xdev -perm /6000 -type f -exec chmod a-s {} +",
		"USER 10001:10001",
	} {
		if !strings.Contains(browser, want) {
			t.Errorf("Dockerfile.browser missing %q", want)
		}
	}
}
