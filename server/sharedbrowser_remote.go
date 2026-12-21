package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/gorilla/websocket"
)

// The shared browser in the task's browser container (ARTEX_SANDBOX=required).
//
// The runner creates the container (sandbox/browser.go) on the task network
// behind the task's egress proxy and relays Chromium's DevTools pipe over a
// WebSocket on runner-net. The panel drives that socket exactly as it drove
// the local pipe: one cdpConn, the token-authenticated loopback CDP proxy for
// playwright-mcp, screencast frames for the live view, leases and operator
// take-over all stay as they are. The panel has no network route into the
// task network: the relay carries DevTools messages to the container's stdin
// and nothing else, and the container listens on no port.

// sharedBrowserRemote opens a browser session in a task's browser container
// (sandbox.Client.OpenBrowser). sandboxed reports Chromium's own sandbox.
type sharedBrowserRemote func(ctx context.Context, taskID string, req sandbox.BrowserRequest) (ws *websocket.Conn, sandboxed bool, err error)

// sandboxBrowserOpener is the runner client's browser session call. The
// SandboxClient interface stays as it is; a client without it (a test fake)
// leaves the shared browser unable to start in required mode, never local.
type sandboxBrowserOpener interface {
	OpenBrowser(ctx context.Context, taskID string, req sandbox.BrowserRequest) (*websocket.Conn, bool, error)
}

// errSharedBrowserNoRunner refuses a required-mode browser when the runner
// client cannot open browser sessions.
var errSharedBrowserNoRunner = errors.New("ARTEX_SANDBOX=required: the shared browser runs in the task's browser container and the runner client cannot open one")

// sharedBrowserRemoteFor returns the remote launcher for a sandbox mode and
// runner client: nil in sandbox-off mode (Chromium runs in the panel), and in
// required mode a launcher that never falls back to a local Chromium.
func sharedBrowserRemoteFor(mode string, client SandboxClient) sharedBrowserRemote {
	if mode != sandbox.ModeRequired {
		return nil
	}
	if opener, ok := client.(sandboxBrowserOpener); ok && opener != nil {
		return opener.OpenBrowser
	}
	return func(context.Context, string, sandbox.BrowserRequest) (*websocket.Conn, bool, error) {
		return nil, false, errSharedBrowserNoRunner
	}
}

// errSharedBrowserHeadedRemote: a headed window needs the panel's display,
// and the task browser container has none.
var errSharedBrowserHeadedRemote = errors.New("shared browser headed mode is not available with ARTEX_SANDBOX=required: Chromium runs headless in the task's browser container; unset -shared-browser-headed / ARTEX_BROWSER_HEADED")

// errSharedBrowserNoTask: in required mode a browser belongs to a task.
var errSharedBrowserNoTask = errors.New("ARTEX_SANDBOX=required: the shared browser runs in a task's sandbox and this run has no task (a standalone chat, or the operator start without a task)")

// remoteLaunch is what a browser session in a task container is opened with.
type remoteLaunch struct {
	taskID string
	req    sandbox.BrowserRequest
	key    string // taskID and capture state: a change needs a new container
	policy string // egress policy fingerprint: a change needs a proxy update
}

func (r *remoteLaunch) launchKey() string {
	if r == nil {
		return ""
	}
	return r.key
}

// remotePolicyFingerprint identifies the egress policy a request carries.
func remotePolicyFingerprint(domains, cidrs []string, deny []sandbox.DenyRule) string {
	raw, _ := json.Marshal([]any{domains, cidrs, deny})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// remoteLaunchFor builds the session request from the run's task sandbox:
// its current approved scope, block rules and the capture state.
func (b *sharedBrowser) remoteLaunchFor(ctx context.Context) (*remoteLaunch, error) {
	if b.cfg.Headed {
		return nil, errSharedBrowserHeadedRemote
	}
	info, ok := agent.SandboxRunInfoFromContext(ctx)
	if !ok {
		return nil, errSharedBrowserNoTask
	}
	info, err := agent.CurrentSandboxRunInfo(ctx)
	if err != nil {
		return nil, err
	}
	r := &remoteLaunch{taskID: info.TaskID, req: sandbox.BrowserRequest{
		ScopeDomains: info.ScopeDomains,
		ScopeCIDRs:   info.ScopeCIDRs,
		DenyRules:    info.DenyRules,
		Capture:      agent.SandboxCaptureState(),
	}}
	r.key = "task=" + info.TaskID
	if c := r.req.Capture; c != nil {
		sum := sha256.Sum256([]byte(c.CACertPEM + "\x00" + c.Token))
		r.key += "|capture=" + hex.EncodeToString(sum[:8])
	}
	r.policy = remotePolicyFingerprint(info.ScopeDomains, info.ScopeCIDRs, info.DenyRules)
	return r, nil
}

// launchRemote opens the task's browser container and adopts its DevTools
// connection. The runner removes the container when the socket closes.
func (b *sharedBrowser) launchRemote(ctx context.Context, scope string, r *remoteLaunch) error {
	ws, sandboxed, err := b.cfg.Remote(ctx, r.taskID, r.req)
	if err != nil {
		return fmt.Errorf("start the task browser container: %w", err)
	}
	conn := newCDPConn(&wsCDPTransport{ws: ws}, b.onEvent)
	b.mu.Lock()
	b.cmd, b.conn, b.profileScope, b.proxy, b.caSPKI = nil, conn, scope, "", ""
	b.remoteTask, b.remoteKey, b.remotePolicy, b.chromiumSandbox = r.taskID, r.key, r.policy, sandboxed
	b.mu.Unlock()
	if err := b.adopt(ctx, nil, conn, conn.Done()); err != nil {
		return err
	}
	if !sandboxed {
		log.Printf("[browser] WARNING: task %s browser container runs Chromium with --no-sandbox (runner ARTEX_BROWSER_CHROMIUM_SANDBOX=off)", r.taskID)
	}
	log.Printf("[browser] shared browser up in task %s's browser container (scope %s, chromium sandbox %v)", r.taskID, scope, sandboxed)
	return nil
}

// syncRemotePolicy brings the task's egress proxy up to the run's current
// scope and block rules before a browser call. The browser container was
// opened with the policy of its start; an operator approval or revocation
// since then reaches the proxy only through a runner request, as it does for
// the worker at its next command. An exec of `true` is that request.
func (b *sharedBrowser) syncRemotePolicy(ctx context.Context) error {
	if b == nil || b.cfg.Remote == nil {
		return nil
	}
	b.mu.Lock()
	task, policy, running := b.remoteTask, b.remotePolicy, b.conn != nil
	b.mu.Unlock()
	if !running || task == "" {
		return nil
	}
	info, err := agent.CurrentSandboxRunInfo(ctx)
	if err != nil {
		return err
	}
	if info.TaskID != task {
		return nil // Ensure restarts the browser for another task
	}
	now := remotePolicyFingerprint(info.ScopeDomains, info.ScopeCIDRs, info.DenyRules)
	if now == policy {
		return nil
	}
	res, err := agent.ExecInSandbox(ctx, []string{"true"}, "", 30_000, nil)
	if err != nil {
		return fmt.Errorf("update the task egress proxy: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("update the task egress proxy: exit %d", res.ExitCode)
	}
	b.mu.Lock()
	if b.remoteTask == task {
		b.remotePolicy = now
	}
	b.mu.Unlock()
	return nil
}

// remote reports whether the browser runs in task containers.
func (b *sharedBrowser) remote() bool { return b != nil && b.cfg.Remote != nil }

// logSharedBrowserMode says at startup where Chromium runs. In sandbox-off
// mode that is the panel, without Chromium's sandbox and with subresources
// unchecked, which deserves more than a line.
func logSharedBrowserMode(b *sharedBrowser) {
	if b == nil {
		return
	}
	if b.remote() {
		if b.cfg.Headed {
			log.Printf("[browser] %v; browser tools stay off until it is unset", errSharedBrowserHeadedRemote)
		}
		log.Printf("[browser] shared browser: Chromium runs in a per-task browser container behind the task's egress proxy (ARTEX_SANDBOX=required)")
		return
	}
	for _, line := range []string{
		"****************************************************************************",
		"WARNING: the shared browser runs Chromium INSIDE THE PANEL with --no-sandbox",
		"(ARTEX_SANDBOX is not required). A hostile page's renderer exploit runs as the",
		"executor in the panel container, next to the database link, the runner network",
		"and the data directory; and the page's subresource, fetch/XHR and WebSocket",
		"requests are not checked against the task scope (only navigations are).",
		"Use ARTEX_SANDBOX=required to run the browser in a per-task container behind",
		"the task's egress proxy, or turn the shared browser off for hostile targets.",
		"****************************************************************************",
	} {
		log.Printf("[browser] %s", line)
	}
}
