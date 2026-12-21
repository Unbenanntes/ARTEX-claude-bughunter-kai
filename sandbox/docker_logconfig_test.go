package sandbox

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

// logConfigBackend fakes an engine whose /info reports driver (podman adds the
// Libpod header to /_ping) and records the HostConfig of each create.
func logConfigBackend(t *testing.T, driver string, podman bool) (*DockerBackend, func() []map[string]any, *int) {
	t.Helper()
	var mu sync.Mutex
	var created []map[string]any
	infos := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/_ping":
			if podman {
				w.Header().Set("Libpod-Api-Version", "4.9.0")
			}
			_, _ = w.Write([]byte("OK"))
		case r.URL.Path == "/info":
			infos++
			_ = json.NewEncoder(w).Encode(map[string]any{"LoggingDriver": driver})
		case r.Method == http.MethodPost && r.URL.Path == "/containers/create":
			var spec struct {
				HostConfig map[string]any `json:"HostConfig"`
			}
			_ = json.NewDecoder(r.Body).Decode(&spec)
			created = append(created, spec.HostConfig)
			_ = json.NewEncoder(w).Encode(map[string]string{"Id": "c1"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	b := NewDockerBackend(DockerConfig{WorkspaceRoot: t.TempDir(), AuditRoot: t.TempDir()})
	transport := b.http.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	t.Cleanup(transport.CloseIdleConnections)
	return b, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return created
	}, &infos
}

// Containers the runner creates get bounded logs when the daemon writes them
// to json-file or local files; any other driver, and Podman, keep their own
// configuration, and a spec that sets LogConfig itself is left alone.
func TestCreateContainerBoundsLogs(t *testing.T) {
	rotated := func(driver string) map[string]any {
		return map[string]any{"Type": driver, "Config": map[string]any{"max-size": containerLogMaxSize, "max-file": containerLogMaxFiles}}
	}
	for _, tc := range []struct {
		driver string
		podman bool
		want   map[string]any
	}{
		{"json-file", false, rotated("json-file")},
		{"local", false, rotated("local")},
		{"journald", false, nil},
		{"", false, nil},
		{"json-file", true, nil},
	} {
		b, created, infos := logConfigBackend(t, tc.driver, tc.podman)
		for range 2 {
			if _, err := b.createContainer(context.Background(), "artex-test", map[string]any{"Image": "x", "HostConfig": map[string]any{"Memory": 1}}); err != nil {
				t.Fatal(err)
			}
		}
		for i, hc := range created() {
			got, _ := hc["LogConfig"].(map[string]any)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("driver %q podman %v create %d: LogConfig = %#v, want %#v", tc.driver, tc.podman, i, got, tc.want)
			}
		}
		if !tc.podman && *infos != 1 {
			t.Errorf("driver %q: /info read %d times, want once", tc.driver, *infos)
		}
	}

	b, created, _ := logConfigBackend(t, "json-file", false)
	own := map[string]any{"Type": "none"}
	if _, err := b.createContainer(context.Background(), "artex-test", map[string]any{"Image": "x", "HostConfig": map[string]any{"LogConfig": own}}); err != nil {
		t.Fatal(err)
	}
	if got := created()[0]["LogConfig"]; !reflect.DeepEqual(got, map[string]any{"Type": "none"}) {
		t.Errorf("explicit LogConfig replaced: %#v", got)
	}
}
