package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary doubles as a stdio MCP server: with NORMA_MCP_STUB=1 (passed
// as configured env, the only way it can reach the child now) it records its
// environment, starts a long-lived grandchild, floods stderr and then answers
// initialize and tools/list.
func TestMain(m *testing.M) {
	if os.Getenv("NORMA_MCP_STUB") == "1" {
		runStub()
		return
	}
	os.Exit(m.Run())
}

func runStub() {
	if f := os.Getenv("STUB_ENV_FILE"); f != "" {
		_ = os.WriteFile(f, []byte(strings.Join(os.Environ(), "\n")), 0o600)
	}
	if f := os.Getenv("STUB_PID_FILE"); f != "" {
		gc := exec.Command("sleep", "600")
		if gc.Start() == nil {
			_ = os.WriteFile(f, []byte(strconv.Itoa(gc.Process.Pid)), 0o600)
		}
	}
	if n, _ := strconv.Atoi(os.Getenv("STUB_STDERR_BYTES")); n > 0 {
		_, _ = os.Stderr.Write(bytes.Repeat([]byte("e"), n))
	}
	if os.Getenv("STUB_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "stub: cannot start, missing STUB_TOKEN")
		os.Exit(3)
	}
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var req struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
		}
		if json.Unmarshal(in.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		var result any = map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "stub", "version": "0"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "noop", "description": "noop", "inputSchema": map[string]any{"type": "object"}}}}
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
}

func stubEnv(t *testing.T, extra map[string]string) map[string]string {
	env := map[string]string{"NORMA_MCP_STUB": "1"}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func readEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// N5: the server inherited the whole environment (every API key of the host
// process) whether or not it had configured variables.
func TestStdioServerGetsAllowlistedEnvironmentOnly(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_API_KEY", "parent-secret")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-parent")
	t.Setenv("LANG", "C.UTF-8")
	envFile := filepath.Join(t.TempDir(), "env")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := NewStdioClient(ctx, "stub", self, stubEnv(t, map[string]string{"STUB_ENV_FILE": envFile, "MCP_TOKEN": "configured", "LANG": "C"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Tools(ctx); err != nil {
		t.Fatal(err)
	}
	c.Close()
	got := readEnvFile(t, envFile)
	for _, leaked := range []string{"FAKE_API_KEY", "ANTHROPIC_API_KEY"} {
		if _, ok := got[leaked]; ok {
			t.Errorf("%s reached the MCP server", leaked)
		}
	}
	if got["MCP_TOKEN"] != "configured" {
		t.Errorf("configured variable missing: %v", got)
	}
	if got["LANG"] != "C" {
		t.Errorf("LANG = %q, want the configured value to win over the inherited one", got["LANG"])
	}
	if got["PATH"] == "" {
		t.Error("PATH was not inherited")
	}

	// A host may widen the allowlist.
	c, err = NewStdioClientWithOptions(ctx, "stub", self, StdioOptions{
		Env:        stubEnv(t, map[string]string{"STUB_ENV_FILE": envFile}),
		InheritEnv: func(n string) bool { return DefaultInheritEnv(n) || n == "FAKE_API_KEY" },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if got := readEnvFile(t, envFile); got["FAKE_API_KEY"] != "parent-secret" || got["ANTHROPIC_API_KEY"] != "" {
		t.Errorf("custom InheritEnv not applied: FAKE_API_KEY=%q ANTHROPIC_API_KEY=%q", got["FAKE_API_KEY"], got["ANTHROPIC_API_KEY"])
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) Len() int { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Len() }

// N5: stderr is drained (a flood does not block the server) and what the host
// receives is bounded; a failed handshake reports the server's last words.
func TestStdioStderrIsBoundedAndReported(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var sink syncBuffer
	c, err := NewStdioClientWithOptions(ctx, "stub", self, StdioOptions{
		Env:         stubEnv(t, map[string]string{"STUB_STDERR_BYTES": strconv.Itoa(4 << 20)}),
		Stderr:      &sink,
		StderrLimit: 64 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Tools(ctx); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if n := sink.Len(); n != 64<<10 {
		t.Fatalf("host received %d stderr bytes, want exactly the 64 KiB limit", n)
	}

	_, err = NewStdioClient(ctx, "stub", self, stubEnv(t, map[string]string{"STUB_FAIL": "1"}))
	if err == nil || !strings.Contains(err.Error(), "missing STUB_TOKEN") {
		t.Fatalf("handshake error = %v, want the server's stderr in it", err)
	}
}
