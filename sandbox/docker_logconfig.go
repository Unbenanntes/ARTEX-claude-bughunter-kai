package sandbox

import (
	"context"
	"encoding/json"
	"net/http"
)

// Log rotation of the containers the runner creates (workers, egress proxies,
// MCP servers). A worker's output is whatever the tools it runs print, and a
// task can run for hours: with Docker's default json-file driver and no
// rotation configured on the daemon, that log grows on the host disk without
// bound.
const (
	containerLogMaxSize  = "10m"
	containerLogMaxFiles = "3"
)

// containerLogConfig returns the HostConfig.LogConfig for a new container, or
// nil to leave the daemon's own setting alone. Only the json-file and local
// drivers take max-size and max-file; a daemon set to another driver
// (journald, syslog, fluentd, ...) chose where logs go, and those options
// would make it refuse the container. The driver is read from GET /info once;
// Podman, and a daemon whose driver cannot be read, keep their defaults.
func (b *DockerBackend) containerLogConfig(ctx context.Context) map[string]any {
	b.logMu.Lock()
	defer b.logMu.Unlock()
	if b.logChecked {
		return b.logConfig
	}
	if !b.engineKnown.Load() {
		_ = b.Ping(ctx)
	}
	if b.podman.Load() {
		b.logChecked = true
		return nil
	}
	resp, err := b.dockerDo(ctx, http.MethodGet, "/info", nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var info struct {
		LoggingDriver string `json:"LoggingDriver"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil
	}
	b.logChecked = true
	switch info.LoggingDriver {
	case "json-file", "local":
		b.logConfig = map[string]any{
			"Type":   info.LoggingDriver,
			"Config": map[string]string{"max-size": containerLogMaxSize, "max-file": containerLogMaxFiles},
		}
	}
	return b.logConfig
}

// applyLogConfig sets HostConfig.LogConfig on spec unless it already has one.
func (b *DockerBackend) applyLogConfig(ctx context.Context, spec map[string]any) {
	hc, ok := spec["HostConfig"].(map[string]any)
	if !ok {
		return
	}
	if _, set := hc["LogConfig"]; set {
		return
	}
	if lc := b.containerLogConfig(ctx); lc != nil {
		hc["LogConfig"] = lc
	}
}
