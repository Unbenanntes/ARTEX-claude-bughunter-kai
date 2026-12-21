module github.com/Autumn-27/norma

go 1.26.3

require (
	github.com/creack/pty v1.1.24
	github.com/hinshun/vt10x v0.0.0-20220301184237-5011da428d02
	golang.org/x/net v0.55.0
)

require gopkg.in/yaml.v3 v3.0.1

// ARTEX: patched terminal emulator (see PATCHES.md). ARTEX's go.mod carries the
// same replace; this one makes Norma's own tests use it.
replace github.com/hinshun/vt10x => ../vt10x
