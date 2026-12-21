package mcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// stdioCloser shuts down a spawned MCP server process and its pipes.
type stdioCloser struct {
	cmd    *exec.Cmd
	stdin  io.Closer
	cancel context.CancelFunc
	once   sync.Once
}

// Close ends the server and every process in its process group (ARTEX patch N5:
// only the direct child used to be killed, so an npx server's node grandchild
// outlived it). Safe to call more than once.
func (s *stdioCloser) Close() error {
	s.once.Do(func() {
		if s.stdin != nil {
			s.stdin.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			killProcessGroup(s.cmd)
		}
		if s.cancel != nil {
			s.cancel()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Wait()
		}
	})
	return nil
}

// StdioOptions configures NewStdioClientWithOptions.
type StdioOptions struct {
	// Env holds the server's configured variables (e.g. the API token it needs),
	// applied on top of the inherited ones.
	Env map[string]string
	// InheritEnv reports whether a variable of this process passes to the server.
	// Nil means DefaultInheritEnv. Pass func(string) bool { return true } only
	// when this process's environment holds nothing the server must not see.
	InheritEnv func(name string) bool
	// Stderr, when set, receives the server's stderr, at most StderrLimit bytes in
	// all (the rest is read and dropped, so the server never blocks on it).
	Stderr      io.Writer
	StderrLimit int64
}

// defaultStderrLimit bounds what Stderr receives over a server's lifetime.
const defaultStderrLimit = 1 << 20

// stderrTailSize is how much recent stderr is kept for a failed handshake's error.
const stderrTailSize = 4 << 10

// inheritedEnvNames are the variables DefaultInheritEnv passes on: what a typical
// stdio server (an npx or uvx launcher, a Python or Java program) needs to start,
// find its tools and reach the network through the configured proxy, and nothing
// that usually holds a credential. The locale categories are listed one by one so
// a secret cannot cross under an LC_ name.
var inheritedEnvNames = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "TZ", "TMPDIR", "TEMP", "TMP",
		"LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "LC_NUMERIC", "LC_TIME", "LC_COLLATE",
		"LC_MONETARY", "LC_MESSAGES", "LC_PAPER", "LC_NAME", "LC_ADDRESS", "LC_TELEPHONE",
		"LC_MEASUREMENT", "LC_IDENTIFICATION",
		"XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"http_proxy", "https_proxy", "all_proxy", "no_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
		// Windows: what a process needs to start and find its profile directories.
		"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "SYSTEMDRIVE", "USERPROFILE", "USERNAME",
		"HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES",
		"PROGRAMFILES(X86)", "COMMONPROGRAMFILES", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS", "OS",
	} {
		m[n] = true
	}
	return m
}()

// DefaultInheritEnv is the allowlist a stdio server's environment is built from
// when StdioOptions.InheritEnv is nil (ARTEX patch N5). The server used to
// inherit this process's whole environment, so every API key in it reached a
// third-party MCP server. Names compare case-insensitively on Windows only.
func DefaultInheritEnv(name string) bool {
	if runtime.GOOS == "windows" {
		return inheritedEnvNames[strings.ToUpper(name)]
	}
	if inheritedEnvNames[name] {
		// The Windows-only names stay out on other systems.
		switch name {
		case "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "SYSTEMDRIVE", "USERPROFILE", "USERNAME",
			"HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES",
			"PROGRAMFILES(X86)", "COMMONPROGRAMFILES", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS", "OS":
			return false
		}
		return true
	}
	return false
}

// stdioEnv builds a server's environment: the inherited variables of parent that
// pass inherit, then the configured ones (which win on a clash).
func stdioEnv(parent []string, inherit func(string) bool, env map[string]string) []string {
	if inherit == nil {
		inherit = DefaultInheritEnv
	}
	out := make([]string, 0, len(env)+16)
	for _, kv := range parent {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			continue
		}
		if _, configured := env[name]; configured {
			continue
		}
		if inherit(name) {
			out = append(out, kv)
		}
	}
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// NewStdioClient spawns an MCP server as a subprocess, performs the handshake,
// and returns a connected Client (FR-10.1). Call Close to terminate it.
//
// env holds extra environment variables (e.g. API tokens an MCP server needs),
// applied on top of the variables DefaultInheritEnv passes on from this process
// (ARTEX patch N5: the whole environment used to be inherited); pass nil for none.
// ctx bounds the handshake only; the server lives until Close.
func NewStdioClient(ctx context.Context, server, command string, env map[string]string, args ...string) (*Client, error) {
	return NewStdioClientWithOptions(ctx, server, command, StdioOptions{Env: env}, args...)
}

// NewStdioClientWithOptions is NewStdioClient with control over the inherited
// environment and the server's stderr.
func NewStdioClientWithOptions(ctx context.Context, server, command string, opts StdioOptions, args ...string) (*Client, error) {
	// The process lives until Close, not until ctx (a handshake deadline) ends.
	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, command, args...)
	cmd.Env = stdioEnv(os.Environ(), opts.InheritEnv, opts.Env)
	setProcessGroup(cmd)
	cmd.Cancel = func() error { killProcessGroup(cmd); return nil }
	// Wait returns this long after the process is gone even if a grandchild that
	// escaped the group still holds a pipe.
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	limit := opts.StderrLimit
	if limit <= 0 {
		limit = defaultStderrLimit
	}
	tail := &tailBuffer{max: stderrTailSize}
	var sink io.Writer = tail
	if opts.Stderr != nil {
		sink = io.MultiWriter(tail, &limitedWriter{w: opts.Stderr, n: limit})
	}
	cmd.Stderr = sink // exec copies it on its own goroutine until the pipe closes
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	c := &Client{
		server: server,
		conn:   newConn(stdout, stdin),
		closer: &stdioCloser{cmd: cmd, stdin: stdin, cancel: cancel},
	}
	if err := c.initialize(ctx); err != nil {
		c.Close()
		if t := strings.TrimSpace(tail.String()); t != "" {
			return nil, fmt.Errorf("%w (server stderr: %s)", err, t)
		}
		return nil, err
	}
	return c, nil
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// limitedWriter passes on at most n bytes and silently drops the rest, so a
// chatty server never blocks on stderr and never floods the host's log.
type limitedWriter struct {
	mu sync.Mutex
	w  io.Writer
	n  int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n <= 0 {
		return len(p), nil
	}
	q := p
	if int64(len(q)) > l.n {
		q = q[:l.n]
	}
	l.n -= int64(len(q))
	_, _ = l.w.Write(q)
	return len(p), nil
}

// newClientWithConn builds a Client over an arbitrary transport (used by tests).
func newClientWithConn(ctx context.Context, server string, r io.Reader, w io.Writer, closer io.Closer) (*Client, error) {
	c := &Client{server: server, conn: newConn(r, w), closer: closer}
	if err := c.initialize(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}
