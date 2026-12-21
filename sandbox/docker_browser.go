package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
)

// Browser starts the task's browser container and returns its attached
// stdio. The task's egress proxy and network are set up as for an exec, with
// the request's scope, block rules and capture state. A task has at most one
// browser container: a new session replaces the previous one.
func (b *DockerBackend) Browser(ctx context.Context, taskID string, req BrowserRequest) (*BrowserSession, error) {
	capture := req.Capture != nil
	chained := capture && b.cfg.CaptureUpstream != ""
	spki := ""
	if chained {
		var err error
		if spki, err = captureSPKI(req.Capture.CACertPEM); err != nil {
			// Never fall back to accepting every certificate.
			return nil, fmt.Errorf("%w: %v", ErrBadRequest, err)
		}
		if err := b.writeCaptureCA(taskID, req.Capture.CACertPEM); err != nil {
			return nil, fmt.Errorf("write capture CA: %w", err)
		}
	}
	state := &captureRequest{on: capture}
	if capture {
		state.token = req.Capture.Token
	}
	tc, err := b.ensureTaskCapture(ctx, taskID, req.ScopeDomains, req.ScopeCIDRs, req.DenyRules, state)
	if err != nil {
		return nil, err
	}

	sandboxed := b.cfg.BrowserChromiumSandbox
	securityOpt := []string{"no-new-privileges:true"}
	if sandboxed {
		profile, err := browserSeccompProfile()
		if err != nil {
			return nil, err
		}
		securityOpt = append(securityOpt, "seccomp="+profile)
	}
	owner := b.tmpfsOwner(ctx)
	spec := map[string]any{
		"Image":        b.cfg.BrowserImage,
		"User":         fmt.Sprintf("%d:%d", WorkerUID, WorkerGID),
		"WorkingDir":   "/home/exec",
		"Entrypoint":   []string{"/bin/sh", "-c", browserLaunchScript, BrowserExecutable},
		"Cmd":          browserChromiumArgs(taskID, sandboxed, spki),
		"Env":          []string{"HOME=/home/exec", "LANG=C.UTF-8", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
		"OpenStdin":    true,
		"StdinOnce":    true,
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          false,
		"Labels": map[string]string{
			LabelTask:      taskID,
			LabelComponent: ComponentBrowser,
			LabelManagedBy: ManagedByRunner,
		},
		"HostConfig": map[string]any{
			"Init":           true, // reap Chromium's helper processes
			"ReadonlyRootfs": true,
			"CapDrop":        []string{"ALL"},
			"SecurityOpt":    securityOpt,
			"PidsLimit":      int64(512),
			"Memory":         browserMemoryBytes,
			"MemorySwap":     browserMemoryBytes,
			"NanoCpus":       int64(2_000_000_000),
			"NetworkMode":    tc.netName,
			// No bind mount at all: not the workspace, not the capture CA
			// (Chromium gets its key pin on the command line), no socket.
			"Tmpfs": map[string]string{
				"/tmp":       "rw,noexec,nosuid,nodev,size=512m",
				"/home/exec": "rw,noexec,nosuid,nodev,size=512m," + owner + ",mode=0700",
			},
		},
	}

	tc.cleanupMu.Lock()
	defer tc.cleanupMu.Unlock()
	b.mu.Lock()
	current := b.tasks[taskID] == tc
	b.mu.Unlock()
	if !current {
		return nil, fmt.Errorf("%w: task %s was stopped or deleted", ErrNotFound, taskID)
	}
	if err := b.removeBrowser(ctx, tc); err != nil {
		return nil, err
	}
	id, err := b.createContainer(ctx, browserContainerName(taskID), spec)
	if err != nil {
		return nil, err
	}
	tc.browserID = id
	remove := func() {
		tc.cleanupMu.Lock()
		defer tc.cleanupMu.Unlock()
		cctx, cancel := cleanupContext(ctx)
		defer cancel()
		if err := b.removeContainer(cctx, id); err != nil {
			log.Printf("[runner] task %s: remove browser container: %v", taskID, err)
			return // stays tracked; Kill, Delete or the next session retry
		}
		if tc.browserID == id {
			tc.browserID = ""
		}
	}
	conn, err := b.attachContainer(ctx, id)
	if err != nil {
		cctx, cancel := cleanupContext(ctx)
		defer cancel()
		return nil, errors.Join(err, b.removeBrowser(cctx, tc))
	}
	if err := b.startContainer(ctx, id); err != nil {
		conn.Close()
		cctx, cancel := cleanupContext(ctx)
		defer cancel()
		return nil, errors.Join(err, b.removeBrowser(cctx, tc))
	}
	return &BrowserSession{Conn: conn, Sandbox: sandboxed, Close: func() { conn.Close(); remove() }}, nil
}

// removeBrowser removes the task's browser container. Caller holds cleanupMu.
func (b *DockerBackend) removeBrowser(ctx context.Context, tc *taskContainers) error {
	if tc.browserID == "" {
		return nil
	}
	cctx, cancel := cleanupContext(ctx)
	defer cancel()
	if err := b.removeContainer(cctx, tc.browserID); err != nil {
		return fmt.Errorf("remove task %s browser: %w", tc.taskID, err)
	}
	tc.browserID = ""
	return nil
}

// attachContainer attaches to a created container's stdin, stdout and stderr
// on a dedicated connection the daemon hijacks, before the container starts so
// no output is lost. The returned stream outlives ctx: closing it ends the
// attachment (and, with StdinOnce, closes the container's stdin).
func (b *DockerBackend) attachContainer(ctx context.Context, id string) (io.ReadWriteCloser, error) {
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodPost,
		"http://docker/containers/"+url.PathEscape(id)+"/attach?stream=1&stdin=1&stdout=1&stderr=1", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "tcp")
	req.Close = true
	client := b.http
	if tr, ok := b.http.Transport.(*http.Transport); ok {
		clone := tr.Clone()
		clone.DisableKeepAlives = true
		client = &http.Client{Transport: clone}
	}
	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := client.Do(req)
		done <- result{resp, err}
	}()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		go func() {
			if r := <-done; r.resp != nil {
				r.resp.Body.Close()
			}
		}()
		return nil, ctx.Err()
	}
	if res.err != nil {
		return nil, fmt.Errorf("%w: attach: %v", ErrDockerUnavailable, res.err)
	}
	if res.resp.StatusCode != http.StatusSwitchingProtocols {
		raw, _ := io.ReadAll(io.LimitReader(res.resp.Body, 4096))
		res.resp.Body.Close()
		return nil, fmt.Errorf("attach container %s: HTTP %d: %s", id, res.resp.StatusCode, bytes.TrimSpace(raw))
	}
	rw, ok := res.resp.Body.(io.ReadWriteCloser)
	if !ok {
		res.resp.Body.Close()
		return nil, fmt.Errorf("attach container %s: the engine returned no bidirectional stream", id)
	}
	return rw, nil
}
