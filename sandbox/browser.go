package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// The shared browser in its own task container.
//
// With ARTEX_SANDBOX=required the panel no longer starts Chromium itself. It
// asks the runner for a browser session of a task (GET /v1/tasks/{id}/browser,
// a WebSocket): the runner creates a throwaway container from its own fixed
// browser image (artex-browser-<id>), attached only to the task's internal
// network, with Chromium's --proxy-server set to the task's egress proxy, so
// every request of every page (navigations, subresources, fetch/XHR,
// WebSockets) is checked by the proxy's scope, never-list and block rules and
// recorded like the worker's traffic. Chromium speaks DevTools over
// --remote-debugging-pipe on the container's stdin/stdout: it listens on no
// port, and the only channel between the panel and the container is this
// relay, which forwards one DevTools message per WebSocket message. The panel
// keeps its own token-authenticated loopback CDP proxy, live view and leases.
//
// The request names no image, command, argument, mount or Docker option: the
// image comes from the runner configuration (ARTEX_BROWSER_IMAGE) and the
// command line is built here. Ending the session removes the container.

// Runner configuration for the browser container.
const (
	EnvBrowserImage = "ARTEX_BROWSER_IMAGE"
	// EnvBrowserChromiumSandbox selects Chromium's own sandbox in the browser
	// container: "on" (default) runs it under a seccomp profile derived from
	// Docker's default that also permits the user, PID and network namespaces
	// Chromium's namespace sandbox creates; "off" keeps Docker's default
	// profile and starts Chromium with --no-sandbox, for hosts that do not
	// allow unprivileged user namespaces.
	EnvBrowserChromiumSandbox = "ARTEX_BROWSER_CHROMIUM_SANDBOX"

	DefaultBrowserImage = "artex-browser:local"
	// BrowserExecutable is where the browser image installs Chromium.
	BrowserExecutable = "/usr/local/bin/artex-chromium"

	// ComponentBrowser labels a task's browser container.
	ComponentBrowser = "browser"

	// MaxBrowserMessageBytes bounds one DevTools message in either direction.
	// A full-page screenshot of a long page is the largest thing Chromium
	// sends; a message past this ends the session instead of buffering more.
	MaxBrowserMessageBytes = 64 << 20

	browserWidth  = 1280
	browserHeight = 800

	browserMemoryBytes = int64(2048) << 20
	browserSetupLimit  = 3 * time.Minute
)

// BrowserRequest is the first message of a browser session: the task policy
// the egress proxy is built from, as an exec request carries it. It has no
// field for an image, command, mount, capability or Docker option.
type BrowserRequest struct {
	ScopeDomains []string     `json:"scope_domains,omitempty"`
	ScopeCIDRs   []string     `json:"scope_cidrs,omitempty"`
	DenyRules    []DenyRule   `json:"deny_rules,omitempty"`
	Capture      *ExecCapture `json:"capture,omitempty"`
}

// BrowserReady is the runner's answer to a BrowserRequest: OK, or the error
// and the HTTP status the same failure would have on another endpoint.
type BrowserReady struct {
	OK     bool   `json:"ok,omitempty"`
	Error  string `json:"error,omitempty"`
	Status int    `json:"status,omitempty"`
	// Sandbox reports whether Chromium runs with its own sandbox.
	Sandbox bool `json:"chromium_sandbox,omitempty"`
}

// BrowserSession is a running browser container. Conn is the container's
// attached stdio: writes go to Chromium's DevTools pipe, reads return Docker's
// multiplexed stdout/stderr frames. Close removes the container.
type BrowserSession struct {
	Conn    io.ReadWriteCloser
	Sandbox bool
	Close   func()
}

// BrowserRunner is implemented by backends that can run the browser
// container (Docker).
type BrowserRunner interface {
	Browser(ctx context.Context, taskID string, req BrowserRequest) (*BrowserSession, error)
}

// browserContainerName is the task's browser container.
func browserContainerName(taskID string) string { return "artex-browser-" + taskID }

// browserLaunchScript gives Chromium the container's stdin as DevTools fd 3
// and stdout as fd 4, and sends its own stdout to stderr so nothing but
// DevTools messages reaches the stream. The executable and its arguments are
// positional parameters: nothing is interpolated into the script.
const browserLaunchScript = `exec "$0" "$@" 3<&0 4>&1 1>&2 0</dev/null`

// browserChromiumArgs is the Chromium command line in the browser container.
// Every request goes to the task's egress proxy, loopback included (the
// implicit loopback bypass is removed, so a page cannot reach anything in the
// container itself), and WebRTC may not send UDP around the proxy.
func browserChromiumArgs(taskID string, chromiumSandbox bool, captureSPKI string) []string {
	args := []string{
		"--headless=new",
		"--remote-debugging-pipe",
		"--user-data-dir=/home/exec/profile",
		"--no-first-run",
		"--no-default-browser-check",
		"--password-store=basic",
		"--disable-dev-shm-usage",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-sync",
		"--disable-breakpad",
		fmt.Sprintf("--window-size=%d,%d", browserWidth, browserHeight),
		fmt.Sprintf("--proxy-server=http://%s:%d", ProxyName(taskID), DefaultProxyPort),
		"--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
	}
	if !chromiumSandbox {
		args = append(args, "--no-sandbox")
	}
	if captureSPKI != "" {
		// Trust only the recording proxy's CA key, never every certificate.
		args = append(args, "--ignore-certificate-errors-spki-list="+captureSPKI)
	}
	return append(args, "about:blank")
}

// captureSPKI is the base64 SHA-256 of the first certificate's public key in
// a capture CA PEM, the form --ignore-certificate-errors-spki-list takes.
func captureSPKI(caPEM string) (string, error) {
	block, _ := pem.Decode([]byte(caPEM))
	if block == nil || block.Type != "CERTIFICATE" {
		return "", errors.New("capture CA has no certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("capture CA: %w", err)
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

// dockerDefaultSeccomp is Docker's default seccomp profile, unmodified, from
// github.com/moby/profiles seccomp/default.json at seccomp/v0.3.0 (commit
// 4b8214fc4971e06172938a1f1554ccff6647ee80, Apache-2.0). Its SHA-256 is
// checked by TestDockerDefaultSeccompIsPinned.
//
//go:embed seccomp/docker-default.json
var dockerDefaultSeccomp []byte

// Namespace flags of clone(2)/unshare(2).
const (
	cloneNewNS     = 0x00020000
	cloneNewCgroup = 0x02000000
	cloneNewUTS    = 0x04000000
	cloneNewIPC    = 0x08000000
	cloneNewUser   = 0x10000000
	cloneNewPID    = 0x20000000
	cloneNewNet    = 0x40000000
	// browserDeniedNamespaces are the namespace flags clone and unshare still
	// refuse in the browser container: Chromium's namespace sandbox needs only
	// user, PID and network namespaces.
	browserDeniedNamespaces = cloneNewNS | cloneNewCgroup | cloneNewUTS | cloneNewIPC
)

var (
	browserSeccompOnce sync.Once
	browserSeccompJSON string
	browserSeccompErr  error
)

// browserSeccompProfile derives the browser container's seccomp profile from
// Docker's default. A container without CAP_SYS_ADMIN may, by default, call
// clone only without namespace flags, and neither unshare nor chroot. The
// derived profile lets clone and unshare create user, PID and network
// namespaces (still not mount, cgroup, UTS or IPC ones) and allows chroot,
// which is what Chromium's namespace sandbox does before its seccomp-bpf
// layer confines each renderer. Everything else is Docker's default.
func browserSeccompProfile() (string, error) {
	browserSeccompOnce.Do(func() {
		browserSeccompJSON, browserSeccompErr = deriveBrowserSeccomp(dockerDefaultSeccomp)
	})
	return browserSeccompJSON, browserSeccompErr
}

func deriveBrowserSeccomp(base []byte) (string, error) {
	var profile map[string]json.RawMessage
	if err := json.Unmarshal(base, &profile); err != nil {
		return "", fmt.Errorf("seccomp profile: %w", err)
	}
	var rules []map[string]json.RawMessage
	if err := json.Unmarshal(profile["syscalls"], &rules); err != nil {
		return "", fmt.Errorf("seccomp profile syscalls: %w", err)
	}
	maskArg, _ := json.Marshal([]map[string]any{{"index": 0, "value": browserDeniedNamespaces, "valueTwo": 0, "op": "SCMP_CMP_MASKED_EQ"}})
	patched := 0
	for _, r := range rules {
		var names []string
		if json.Unmarshal(r["names"], &names) != nil || len(names) != 1 || names[0] != "clone" || r["args"] == nil {
			continue
		}
		// s390 passes the flags in the second argument; that rule keeps
		// Docker's mask.
		var includes struct {
			Arches []string `json:"arches"`
		}
		if r["includes"] != nil && json.Unmarshal(r["includes"], &includes) == nil && len(includes.Arches) > 0 {
			continue
		}
		r["args"] = maskArg
		patched++
	}
	if patched != 1 {
		return "", fmt.Errorf("seccomp profile: expected one clone flag rule, found %d", patched)
	}
	unshare, _ := json.Marshal(map[string]any{"names": []string{"unshare"}, "action": "SCMP_ACT_ALLOW", "args": json.RawMessage(maskArg)})
	chroot, _ := json.Marshal(map[string]any{"names": []string{"chroot"}, "action": "SCMP_ACT_ALLOW"})
	var extra []map[string]json.RawMessage
	for _, raw := range [][]byte{unshare, chroot} {
		var m map[string]json.RawMessage
		_ = json.Unmarshal(raw, &m)
		extra = append(extra, m)
	}
	rules = append(rules, extra...)
	profile["syscalls"], _ = json.Marshal(rules)
	out, err := json.Marshal(profile)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ---------- runner endpoint ----------

var browserUpgrader = websocket.Upgrader{
	ReadBufferSize:  64 << 10,
	WriteBufferSize: 64 << 10,
	// The panel sends no Origin. A browser always does: refuse it, so no
	// page can drive this endpoint even with the token.
	CheckOrigin: func(r *http.Request) bool { return len(r.Header.Values("Origin")) == 0 },
}

func (rs *RunnerServer) handleBrowser(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	if err := ValidateTaskID(taskID); err != nil {
		writeRunnerErr(w, http.StatusBadRequest, err.Error())
		return
	}
	br, ok := rs.backend.(BrowserRunner)
	if !ok {
		writeRunnerErr(w, http.StatusBadRequest, "the task browser container requires the Docker backend")
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		writeRunnerErr(w, http.StatusBadRequest, "a browser session is a WebSocket")
		return
	}
	ws, err := browserUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	fail := func(code int, msg string) {
		_ = ws.WriteJSON(BrowserReady{Error: msg, Status: code})
	}

	ws.SetReadLimit(maxBrowserRequestBytes)
	_ = ws.SetReadDeadline(time.Now().Add(30 * time.Second))
	_, raw, err := ws.ReadMessage()
	if err != nil {
		return
	}
	var req BrowserRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		fail(http.StatusBadRequest, "invalid browser request")
		return
	}
	scope := ExecRequest{Argv: []string{"true"}, ScopeDomains: req.ScopeDomains, ScopeCIDRs: req.ScopeCIDRs, DenyRules: req.DenyRules, Capture: req.Capture}
	if err := ValidateExecRequest(&scope); err != nil {
		fail(http.StatusBadRequest, "invalid browser request: "+err.Error())
		return
	}
	req.ScopeDomains, req.ScopeCIDRs, req.DenyRules = scope.ScopeDomains, scope.ScopeCIDRs, scope.DenyRules

	// The session outlives the setup deadline and ends with the socket.
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	setupCtx, cancelSetup := context.WithTimeout(ctx, browserSetupLimit)
	sess, err := br.Browser(setupCtx, taskID, req)
	cancelSetup()
	if err != nil {
		code := http.StatusInternalServerError
		switch {
		case errors.Is(err, ErrBadRequest):
			code = http.StatusBadRequest
		case errors.Is(err, ErrNotFound):
			code = http.StatusNotFound
		case errors.Is(err, ErrDockerUnavailable):
			code = http.StatusConflict
		}
		log.Printf("[runner] task %s: browser: %v", taskID, err)
		fail(code, fmt.Sprintf("browser container: %v", err))
		return
	}
	defer sess.Close()
	_ = ws.SetReadDeadline(time.Time{})
	if err := ws.WriteJSON(BrowserReady{OK: true, Sandbox: sess.Sandbox}); err != nil {
		return
	}
	log.Printf("[runner] task %s: browser session open (chromium sandbox %v)", taskID, sess.Sandbox)
	relayBrowser(ctx, ws, sess.Conn, taskID)
	log.Printf("[runner] task %s: browser session closed", taskID)
}

// maxBrowserRequestBytes bounds the first message of a browser session (the
// scope, block rules and capture CA), as an MCP request body is bounded.
const maxBrowserRequestBytes = MCPMaxBytes

// relayBrowser forwards DevTools messages until either side ends: each
// WebSocket message from the panel is written to Chromium's pipe with the NUL
// terminator the pipe protocol uses, and each NUL-terminated message Chromium
// writes is sent as one WebSocket message. Chromium's stderr is logged (the
// first lines only). A message holding a NUL byte or exceeding
// MaxBrowserMessageBytes ends the session.
func relayBrowser(ctx context.Context, ws *websocket.Conn, conn io.ReadWriteCloser, taskID string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		_ = ws.Close()
	})
	defer stop()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // panel -> Chromium
		defer wg.Done()
		defer cancel()
		ws.SetReadLimit(MaxBrowserMessageBytes)
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if bytes.IndexByte(msg, 0) >= 0 {
				log.Printf("[runner] task %s: browser: refusing a DevTools message with a NUL byte", taskID)
				return
			}
			if _, err := conn.Write(append(msg, 0)); err != nil {
				return
			}
		}
	}()
	go func() { // Chromium -> panel
		defer wg.Done()
		defer cancel()
		err := demuxBrowserStream(conn, func(msg []byte) error {
			return ws.WriteMessage(websocket.TextMessage, msg)
		}, browserStderrLogger(taskID))
		if err != nil && ctx.Err() == nil {
			log.Printf("[runner] task %s: browser stream: %v", taskID, err)
		}
	}()
	wg.Wait()
}

// browserStderrLogger logs the first lines Chromium writes to stderr.
func browserStderrLogger(taskID string) func([]byte) {
	lines := 0
	var pending []byte
	return func(p []byte) {
		if lines >= 20 {
			return
		}
		pending = append(pending, p...)
		for lines < 20 {
			i := bytes.IndexByte(pending, '\n')
			if i < 0 {
				if len(pending) > 4096 {
					pending = pending[:0]
				}
				return
			}
			line := strings.TrimSpace(string(pending[:i]))
			pending = pending[i+1:]
			if line != "" {
				log.Printf("[runner] task %s: chromium: %s", taskID, line)
				lines++
			}
		}
	}
}

// demuxBrowserStream reads Docker's multiplexed attach stream ([type, 0, 0,
// 0, size_be32] frames), splits stdout at NUL bytes into DevTools messages
// and hands stderr to onStderr.
func demuxBrowserStream(r io.Reader, onMessage func([]byte) error, onStderr func([]byte)) error {
	hdr := make([]byte, 8)
	var msg []byte
	buf := make([]byte, 64<<10)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		size := int64(binary.BigEndian.Uint32(hdr[4:8]))
		frame := io.LimitReader(r, size)
		switch hdr[0] {
		case 1: // stdout: DevTools messages
			for {
				n, err := frame.Read(buf)
				chunk := buf[:n]
				for len(chunk) > 0 {
					i := bytes.IndexByte(chunk, 0)
					if i < 0 {
						msg = append(msg, chunk...)
						break
					}
					msg = append(msg, chunk[:i]...)
					chunk = chunk[i+1:]
					if len(msg) > 0 {
						if err := onMessage(msg); err != nil {
							return err
						}
					}
					msg = msg[:0]
				}
				if len(msg) > MaxBrowserMessageBytes {
					return fmt.Errorf("DevTools message exceeds %d bytes", MaxBrowserMessageBytes)
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
			}
		case 2: // stderr
			for {
				n, err := frame.Read(buf)
				if n > 0 && onStderr != nil {
					onStderr(buf[:n])
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
			}
		default:
			if _, err := io.Copy(io.Discard, frame); err != nil {
				return err
			}
		}
	}
}

// ---------- panel client ----------

// OpenBrowser opens a browser session for a task: the runner creates the
// task's browser container and the returned WebSocket carries one DevTools
// message per WebSocket message. Closing it ends the session and removes the
// container. sandboxed reports whether Chromium runs with its own sandbox.
func (c *Client) OpenBrowser(ctx context.Context, taskID string, req BrowserRequest) (*websocket.Conn, bool, error) {
	if c == nil || c.baseURL == "" {
		return nil, false, fmt.Errorf("%w: runner URL is empty", ErrRunnerUnavailable)
	}
	if err := ValidateTaskID(taskID); err != nil {
		return nil, false, err
	}
	u, err := url.Parse(c.baseURL + "/v1/tasks/" + url.PathEscape(taskID) + "/browser")
	if err != nil {
		return nil, false, err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return nil, false, fmt.Errorf("%w: runner URL scheme %q", ErrRunnerUnavailable, u.Scheme)
	}
	d := websocket.Dialer{
		Proxy:            nil, // never through an ambient proxy, as the HTTP client
		HandshakeTimeout: 30 * time.Second,
		ReadBufferSize:   64 << 10,
		WriteBufferSize:  64 << 10,
	}
	hdr := http.Header{}
	if c.token != "" {
		hdr.Set("Authorization", "Bearer "+c.token)
	}
	ws, resp, err := d.DialContext(ctx, u.String(), hdr)
	if err != nil {
		if resp != nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			return nil, false, runnerStatusErr(resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("%w: %w", ErrRunnerCanceled, ctx.Err())
		}
		return nil, false, fmt.Errorf("%w: %w", ErrRunnerUnavailable, err)
	}
	ok := false
	defer func() {
		if !ok {
			ws.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()
	if err := ws.WriteJSON(req); err != nil {
		return nil, false, fmt.Errorf("%w: send browser request: %v", ErrRunnerUnavailable, err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(browserSetupLimit + 30*time.Second))
	ws.SetReadLimit(64 << 10)
	var ready BrowserReady
	if err := ws.ReadJSON(&ready); err != nil {
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("%w: %w", ErrRunnerCanceled, ctx.Err())
		}
		return nil, false, fmt.Errorf("%w: browser session: %v", ErrRunnerUnavailable, err)
	}
	if !ready.OK {
		return nil, false, runnerStatusErr(ready.Status, ready.Error)
	}
	if !stop() {
		return nil, false, fmt.Errorf("%w: %w", ErrRunnerCanceled, ctx.Err())
	}
	_ = ws.SetReadDeadline(time.Time{})
	ws.SetReadLimit(MaxBrowserMessageBytes)
	ok = true
	return ws, ready.Sandbox, nil
}

// runnerStatusErr maps a runner status code to the client's error kinds, as
// doOnce does for the JSON endpoints.
func runnerStatusErr(code int, msg string) error {
	switch code {
	case http.StatusBadRequest:
		return fmt.Errorf("%w: %s", ErrBadRequest, msg)
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: %s", ErrUnauthorized, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", ErrDockerUnavailable, msg)
	default:
		return fmt.Errorf("%w: %w", ErrRunnerUnavailable, &runnerStatusError{code: code, msg: msg})
	}
}
