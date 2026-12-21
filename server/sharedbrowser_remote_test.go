package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/gorilla/websocket"
)

// fakeBrowserContainer stands in for the runner's DevTools relay: every
// WebSocket is one browser container, answering each command.
type fakeBrowserContainer struct {
	srv *httptest.Server

	mu     sync.Mutex
	opened []string // task ids, in order
	reqs   []sandbox.BrowserRequest
	closed int
}

func newFakeBrowserContainer(t *testing.T) *fakeBrowserContainer {
	t.Helper()
	f := &fakeBrowserContainer{}
	up := websocket.Upgrader{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			ws.Close()
			f.mu.Lock()
			f.closed++
			f.mu.Unlock()
		}()
		for {
			_, raw, err := ws.ReadMessage()
			if err != nil {
				return
			}
			var cmd cdpMessage
			if json.Unmarshal(raw, &cmd) != nil {
				return
			}
			result := json.RawMessage(`{}`)
			switch cmd.Method {
			case "Target.attachToBrowserTarget":
				result = json.RawMessage(`{"sessionId":"browser"}`)
			case "Browser.getVersion":
				result = json.RawMessage(`{"product":"task-container"}`)
			}
			reply, _ := json.Marshal(cdpMessage{ID: cmd.ID, SessionID: cmd.SessionID, Result: result})
			if ws.WriteMessage(websocket.TextMessage, reply) != nil {
				return
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBrowserContainer) open(ctx context.Context, taskID string, req sandbox.BrowserRequest) (*websocket.Conn, bool, error) {
	f.mu.Lock()
	f.opened = append(f.opened, taskID)
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(f.srv.URL, "http"), nil)
	return ws, true, err
}

func (f *fakeBrowserContainer) counts() (opened, closed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opened), f.closed
}

func newRemoteBrowser(t *testing.T, f *fakeBrowserContainer, headed bool) *sharedBrowser {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b := newSharedBrowser(ctx, sharedBrowserConfig{
		// A local launch would fail on this path; the remote one never uses it.
		Executable: "/nonexistent/chromium",
		ProfileDir: t.TempDir(),
		Headed:     headed,
		Remote:     f.open,
	})
	t.Cleanup(func() {
		b.Stop()
		cancel()
	})
	return b
}

func taskRunCtx(taskID string, domains ...string) context.Context {
	return agent.WithSandboxRunInfo(context.Background(), agent.SandboxRunInfo{TaskID: taskID, ScopeDomains: domains})
}

func TestSharedBrowserRemoteNeedsATaskSandbox(t *testing.T) {
	f := newFakeBrowserContainer(t)
	b := newRemoteBrowser(t, f, false)
	err := b.Ensure(context.Background(), "session-x", "", "", "h")
	if !errors.Is(err, errSharedBrowserNoTask) {
		t.Fatalf("Ensure without a task sandbox: %v, want errSharedBrowserNoTask", err)
	}
	if opened, _ := f.counts(); opened != 0 || b.Running() {
		t.Fatalf("a browser started without a task (opened %d, running %v)", opened, b.Running())
	}
	hb := newRemoteBrowser(t, f, true)
	if err := hb.Ensure(taskRunCtx("1"), "task-1", "", "", "h"); !errors.Is(err, errSharedBrowserHeadedRemote) {
		t.Fatalf("headed in required mode: %v, want errSharedBrowserHeadedRemote", err)
	}
}

func TestSharedBrowserRemoteRunsInTheTaskContainer(t *testing.T) {
	f := newFakeBrowserContainer(t)
	b := newRemoteBrowser(t, f, false)
	// The row's proxy (the recording proxy on the panel) is not Chromium's:
	// the runner points it at the task's egress proxy.
	if err := b.Ensure(taskRunCtx("12", "example.com"), "task-12", "127.0.0.1:8788", "/nonexistent/ca.pem", "h1"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if !slices.Equal(f.opened, []string{"12"}) || !slices.Equal(f.reqs[0].ScopeDomains, []string{"example.com"}) {
		t.Fatalf("opened %v with %+v", f.opened, f.reqs)
	}
	f.mu.Unlock()
	st := b.Status()
	if !st.Running || !st.Sandboxed || !st.ChromiumSandbox || st.SandboxTask != "12" {
		t.Fatalf("status %+v", st)
	}
	if b.proxy != "" || b.caSPKI != "" {
		t.Fatalf("panel proxy %q / pin %q leaked into the container launch", b.proxy, b.caSPKI)
	}

	// playwright-mcp still gets the panel's loopback, per-run token endpoint,
	// and its commands reach the container's Chromium.
	if refused := b.AgentGate(context.Background(), "h1", "h1", "browser_snapshot"); refused != "" {
		t.Fatal(refused)
	}
	ep, revoke, err := b.IssueMCPEndpoint("h1")
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if !strings.HasPrefix(ep, "ws://127.0.0.1:") || !strings.Contains(ep, "/cdp/") {
		t.Fatalf("MCP endpoint %q is not the loopback token proxy", ep)
	}
	ws, _, err := websocket.DefaultDialer.Dial(ep, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := ws.WriteJSON(map[string]any{"id": 7, "method": "Browser.getVersion"}); err != nil {
		t.Fatal(err)
	}
	var reply cdpMessage
	if err := ws.ReadJSON(&reply); err != nil || reply.ID != 7 || !strings.Contains(string(reply.Result), "task-container") {
		t.Fatalf("reply %+v, %v", reply, err)
	}

	// The same task reuses the container; another task gets its own and the
	// first one's session ends.
	if err := b.Ensure(taskRunCtx("12", "example.com"), "task-12", "", "", "h1"); err != nil {
		t.Fatal(err)
	}
	if opened, _ := f.counts(); opened != 1 {
		t.Fatalf("same task reopened the container (%d opens)", opened)
	}
	b.AgentDone("h1")
	if err := b.Ensure(taskRunCtx("13"), "task-13", "", "", "h2"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		opened, closed := f.counts()
		if opened == 2 && closed >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("switching tasks: opened %d, closed %d", opened, closed)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := b.Status(); st.SandboxTask != "13" {
		t.Fatalf("status task %q, want 13", st.SandboxTask)
	}
}

func TestSharedBrowserRemoteFor(t *testing.T) {
	if sharedBrowserRemoteFor(sandbox.ModeOff, sandbox.NewClient("http://runner", "t")) != nil {
		t.Fatal("sandbox-off mode must keep the panel browser")
	}
	if sharedBrowserRemoteFor(sandbox.ModeRequired, sandbox.NewClient("http://runner", "t")) == nil {
		t.Fatal("required mode with a runner client must use the task container")
	}
	// A client that cannot open browser sessions never means a local browser.
	open := sharedBrowserRemoteFor(sandbox.ModeRequired, nil)
	if open == nil {
		t.Fatal("required mode without a runner client fell back to the panel browser")
	}
	if _, _, err := open(context.Background(), "1", sandbox.BrowserRequest{}); !errors.Is(err, errSharedBrowserNoRunner) {
		t.Fatalf("err %v", err)
	}
}

type policyRunner struct {
	mu    sync.Mutex
	execs []sandbox.ExecRequest
}

func (r *policyRunner) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.execs = append(r.execs, req)
	return sandbox.ExecResponse{}, nil
}

func (r *policyRunner) CancelExec(context.Context, string, string) error { return nil }

// A scope approved or revoked after the container started reaches the task's
// egress proxy before the next browser call.
func TestSharedBrowserRemoteSyncsTheProxyPolicy(t *testing.T) {
	runner := &policyRunner{}
	prev := agent.CurrentSandboxExecutor()
	agent.SetSandboxExecutor(&agent.SandboxExecutor{Mode: sandbox.ModeRequired, Runner: runner})
	t.Cleanup(func() { agent.SetSandboxExecutor(prev) })

	f := newFakeBrowserContainer(t)
	b := newRemoteBrowser(t, f, false)
	var mu sync.Mutex
	domains := []string{"a.example"}
	ctx := agent.WithSandboxRunInfo(context.Background(), agent.SandboxRunInfo{TaskID: "21", ResolveScope: func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(domains), nil
	}})
	if err := b.Ensure(ctx, "task-21", "", "", "h"); err != nil {
		t.Fatal(err)
	}
	if err := b.syncRemotePolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runner.execs) != 0 {
		t.Fatalf("unchanged policy sent %d execs", len(runner.execs))
	}
	mu.Lock()
	domains = []string{"b.example"}
	mu.Unlock()
	if err := b.syncRemotePolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.syncRemotePolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runner.execs) != 1 || !slices.Equal(runner.execs[0].Argv, []string{"true"}) || !slices.Equal(runner.execs[0].ScopeDomains, []string{"b.example"}) {
		t.Fatalf("execs %+v, want one `true` with the new scope", runner.execs)
	}
}
