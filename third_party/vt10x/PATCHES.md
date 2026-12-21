# Patched vt10x

`github.com/hinshun/vt10x` at `v0.0.0-20220301184237-5011da428d02` (its last commit, from
2022), imported unmodified and then patched. Norma's interactive shell tools feed untrusted
program output into it; ARTEX's and Norma's `go.mod` replace the module with this directory.
See [../norma/PATCHES.md](../norma/PATCHES.md) for the context and the re-sync steps.

| ID | Finding | Change | Files |
|---|---|---|---|
| N4 | `\x1b[-1@` panicked (slice bounds in `insertBlanks`); `\x1b[<n>I` / `\x1b[<n>Z` looped n times while holding the terminal lock (n up to 2^63−1, ~1000 years) | CSI parameters are clamped to 0..65535 at parse time; ICH and DCH counts to 1..cols; CHT and CBT stop after cols steps or when the cursor stops moving; ECH 0 means 1 | `csi.go`, `state.go`, `hostile_test.go` (regression cases from the fuzz crashers, a fuzz target) |

Files are left as upstream wrote them (including the old `// +build` lines); ARTEX's `gofmt`
check skips `third_party/`.
