package sandbox

import (
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// docker/Dockerfile.runner and docker/Dockerfile.egress-proxy copy only the directories their
// binary needs into the build stage. When sandbox/ or the command starts
// importing another package of this module, that directory must be copied too,
// or `go build` fails in the image with "no required module provides package"
// while every local build and test still passes.
func TestSandboxDockerfilesCopyEveryModulePackageTheyBuild(t *testing.T) {
	const module = "github.com/Autumn-27/artex"
	cases := []struct {
		dockerfile string
		roots      []string
	}{
		{"docker/Dockerfile.runner", []string{"cmd/artex-runner"}},
		{"docker/Dockerfile.egress-proxy", []string{"cmd/artex-egress-proxy"}},
		{"docker/Dockerfile.worker", []string{"cmd/artex-exec-wrap", "cmd/artex-nmap", "cmd/artex-adb-relay", "cmd/artex-adb-broker", "cmd/artex-adb", "cmd/artex-android-surface"}},
		{"docker/Dockerfile.mcp-rea", []string{"cmd/artex-mcp-bridge", "cmd/artex-exec-wrap", "cmd/artex-adb-broker", "cmd/artex-adb"}},
	}
	replaced := localReplacements(t)
	for _, tc := range cases {
		t.Run(tc.dockerfile, func(t *testing.T) {
			copied := dockerfileCopySources(t, filepath.Join("..", tc.dockerfile))
			seen := map[string]bool{}
			queue := append([]string(nil), tc.roots...)
			for len(queue) > 0 {
				dir := queue[0]
				queue = queue[1:]
				if seen[dir] {
					continue
				}
				seen[dir] = true
				if !copiedDir(copied, dir) {
					t.Errorf("%s builds %s but does not COPY it into the build stage", tc.dockerfile, dir)
				}
				internal, external := moduleImports(t, filepath.Join("..", filepath.FromSlash(dir)), module)
				queue = append(queue, internal...)
				for _, imp := range external {
					for mod, local := range replaced {
						if (imp == mod || strings.HasPrefix(imp, mod+"/")) && !copiedDir(copied, local) {
							t.Errorf("%s builds %s, which imports %s, replaced by %s, but does not COPY %s", tc.dockerfile, dir, imp, local, local)
						}
					}
				}
			}
		})
	}
}

// go.mod replaces modules with directories in this repository (Norma and its
// terminal emulator under third_party/). `go mod download` reads the go.mod of
// every such directory, so a Dockerfile that runs it must COPY them first, or
// the image build fails with "reading third_party/.../go.mod: no such file".
func TestDockerfilesCopyLocalReplacementsBeforeModDownload(t *testing.T) {
	replaced := localReplacements(t)
	if len(replaced) == 0 {
		t.Fatal("go.mod has no local replace directives; this test expects third_party/norma")
	}
	files, err := filepath.Glob(filepath.Join("..", "docker", "Dockerfile*"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "#") || !strings.Contains(line, "go mod download") {
				continue
			}
			checked++
			before := dockerfileCopySourcesFrom(lines[:i])
			for mod, local := range replaced {
				if !copiedDir(before, local) {
					t.Errorf("%s runs go mod download (line %d) before copying %s, which replaces %s", file, i+1, local, mod)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no Dockerfile runs go mod download; update this test")
	}
}

// localReplacements returns go.mod's replace directives that point at a
// directory, keyed by module path, as module-relative directories.
func localReplacements(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	inBlock := false
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "replace (":
			inBlock = true
			continue
		case inBlock && line == ")":
			inBlock = false
			continue
		case inBlock:
		case strings.HasPrefix(line, "replace "):
			line = strings.TrimPrefix(line, "replace ")
		default:
			continue
		}
		left, right, ok := strings.Cut(line, "=>")
		if !ok {
			continue
		}
		lf, rf := strings.Fields(left), strings.Fields(right)
		if len(lf) == 0 || len(rf) != 1 || !(strings.HasPrefix(rf[0], "./") || strings.HasPrefix(rf[0], "../")) {
			continue
		}
		out[lf[0]] = path.Clean(rf[0])
	}
	return out
}

// dockerfileCopySources returns the module-relative source directories of the
// build-context COPY lines (COPY --from=... copies from another stage).
func dockerfileCopySources(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return dockerfileCopySourcesFrom(strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"))
}

func dockerfileCopySourcesFrom(lines []string) []string {
	var out []string
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.EqualFold(fields[0], "COPY") {
			continue
		}
		args := fields[1:]
		fromStage := false
		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			if strings.HasPrefix(args[0], "--from=") {
				fromStage = true
			}
			args = args[1:]
		}
		if fromStage || len(args) < 2 {
			continue
		}
		for _, src := range args[:len(args)-1] {
			out = append(out, path.Clean(strings.TrimPrefix(src, "./")))
		}
	}
	return out
}

func copiedDir(copied []string, dir string) bool {
	for _, src := range copied {
		if src == "." || src == dir || strings.HasPrefix(dir, src+"/") {
			return true
		}
	}
	return false
}

// moduleImports returns the module-relative directories imported by the
// non-test Go files in dir, whatever their build constraints, and the
// imports from outside the module.
func moduleImports(t *testing.T, dir, module string) (internal, external []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files in %s", dir)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, imp := range parsed.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s: import %s: %v", f, imp.Path.Value, err)
			}
			if rel, ok := strings.CutPrefix(p, module+"/"); ok {
				internal = append(internal, rel)
			} else {
				external = append(external, p)
			}
		}
	}
	return internal, external
}
