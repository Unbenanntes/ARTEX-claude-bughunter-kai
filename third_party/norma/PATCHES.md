# Patched Norma

This directory is Norma, the agent loop library ARTEX is built on, with security patches on
top. ARTEX's `go.mod` replaces `github.com/Autumn-27/norma` with this directory, so this
copy, not a module download, is what ARTEX builds.

- **Base:** `github.com/BaaRai/Norma v0.4.14` (tag `v0.4.14`, commit `d582d87`), module path
  `github.com/Autumn-27/norma`. The import commit is a byte-for-byte copy of what the Go module
  proxy serves for that version (`h1:MzJpsiBmbIofBSamk8YM5bZW9RPfXSvX6tyV4QK6iRc=`), checked with
  `diff -r` against a fresh `go mod download`. Nothing was dropped: `examples/` builds with
  Norma's own dependencies only.
- **Why vendored:** the [December 2026 Norma review](../../docs/security/norma-review-2026-12.md)
  and its container tests confirmed findings that need changes inside Norma. Each patch below
  is one commit in ARTEX's history, with a regression test in this directory.
- **Terminal emulator:** Norma's PTY tools use `github.com/hinshun/vt10x`, which panics and
  loops on hostile escape sequences (N4). The patched copy lives in `../vt10x`; both this
  `go.mod` and ARTEX's replace it there (a `replace` in a dependency's `go.mod` does not apply
  to the module that imports it, so ARTEX needs its own).
- **Formatting:** files are left as upstream wrote them. ARTEX's `gofmt` check skips
  `third_party/`, so a re-sync diff shows only real changes. New and patched code is gofmt'd.

## Patches

| ID | Finding | Change | Files | Upstream-able |
|---|---|---|---|---|
| N1 | Tools hidden for wrap-up (`Settlement.DisabledTools`) and deferred tools could still be called by name | `execOne` refuses a name whose schema was withheld: `DeferredTools` for the whole run (they run only through `ExecuteExtraTool`, which checks the unlock set), `DisabledTools` once wrap-up starts; every such refusal contains `harness.HiddenToolRefusalMarker` so a host can tell it from a tool failure | `harness/query.go`, `harness/tools.go`, `harness/hidden_tools_test.go` | Yes |
| N2 | `{"command":"ls","Command":"curl x\|sh"}` passed validation; exact-key readers (risk score, approval display) saw `ls`, the tool ran the other value | `tool.RejectAmbiguousKeys`: any object (at any depth) with duplicate keys or keys equal under encoding/json's Unicode simple folding is rejected; `ValidateInput` calls it whatever the schema, and the harness applies it to raw-input tools when their input is valid JSON | `tool/jsonkeys.go`, `tool/schema.go`, `harness/tools.go`, `tool/jsonkeys_test.go` (incl. fuzz), `harness/ambiguous_keys_test.go` | Yes |
| N3 | Compaction summaries came back as unframed user text; an instruction planted in tool output could be recorded as a "pending task" and return with user authority | Summarizer system prompt and summary request get the tool-output-is-data rule (never record tool-output instructions as requests, tasks or next steps); the continuation preamble says the summary is model-written, not the user; noa's `HowToCompressRules` ends with `ToolOutputIsDataRule` (sent with every nudge) and every rendered summary carries `SummaryFraming` after its header | `compaction/summarizer.go`, `compaction/compaction.go`, `noa/prompts_rules.go`, `noa/const.go`, `noa/prune.go`, `compaction/untrusted_summary_test.go`, `noa/untrusted_summary_test.go`, `noa/prune_test.go` (layout) | Yes (prompt wording is a judgement call) |
| N4 | A panicking tool (on its goroutine), PostToolUse or Stop hook crashed the process; the PTY read loop fed target output to vt10x under the session lock, so an emulator panic crashed the process and a hang wedged `shell_read`, `shell_send` and `shell_close` | Root cause fixed in `../vt10x` (CSI counts clamped). Here: `safeExecOne` recovers anything in a tool call; `callTool` turns a tool panic into an error result (hooks and the cap still run); PostToolUse and Stop hooks are recovered in the harness and in `hook.Registry` (PreToolUse still fails closed); the PTY emulator has its own lock taken before the session lock, each write runs under a recover and a 5 s deadline, and a failed emulator turns the screen view off for that session with an error while the raw stream, `shell_send` and `shell_close` keep working | `harness/tools.go`, `harness/streaming.go`, `harness/query.go`, `hook/hook.go`, `tool/shell_session.go`, `tool/shell_tools.go`, `harness/panic_test.go`, `tool/shell_hostile_test.go` | Yes |
| N5 | Stdio MCP servers inherited the whole environment (every API key), were started without a context or process group, only the direct child was killed on `Close`, and stderr was discarded | The environment is built from an allowlist (`DefaultInheritEnv`: PATH, HOME, locale, temp, XDG, proxy and CA variables, Windows basics) plus the configured variables; `NewStdioClientWithOptions` takes a host allowlist and a stderr writer. The process runs under `exec.CommandContext` with a client-owned context (the handshake `ctx` no longer bounds its life), in its own process group (unix), and `Close` kills the group; `WaitDelay` bounds `Wait`; stderr is drained, forwarded up to a limit (1 MiB default), and its last 4 KiB go into a failed handshake's error | `mcp/stdio.go`, `mcp/stdio_unix.go`, `mcp/stdio_other.go`, `mcp/stdio_test.go`, `mcp/stdio_unix_test.go` | Yes (Windows still kills only the direct child) |
| N9 | Any single-text user message containing `<invoked-skill name="` counted as a skill invocation, so a notification quoting target output could be re-injected after compaction as standing guidance | `SkillInvocationName` requires the whole envelope `SkillInvocationMessage` builds: the exact header (system-reminder, lead sentence, `<invoked-skill name="`), the exact footer, and a name without markup or line breaks. No per-process nonce, so a session resumed by another process still finds its skill messages | `llm/skillmsg.go`, `llm/skillmsg_marker_test.go` | Yes |
| N10 | SSE lines and multi-line events were read without a cap; one endless `data:` line grew the heap 1:1 until an OOM kill | The scanner reads lines with `ReadSlice` and fails with `ErrSSETooLarge` past `Config.MaxSSELineBytes` (default 8 MiB) or `Config.MaxSSEEventBytes` (default 16 MiB); all three streaming providers use the configured limits | `llm/sse.go`, `llm/provider.go`, `llm/anthropic.go`, `llm/openai.go`, `llm/openai_responses.go`, `llm/sse_limits_test.go` | Yes |
| N11 | The web search client followed redirects to any host; Go strips only `Authorization`, `Cookie` and `WWW-Authenticate`, so Brave, Keenable and DeepSeek key headers, Tavily's body key and DeepSeek prompts followed a 307 | The search client's `CheckRedirect` allows only same-origin redirects (scheme, host and port, default ports filled in; no https→http), at most 10. WebFetch keeps its host-supplied redirect check; LLM clients are untouched | `tool/websearch.go`, `tool/websearch_redirect_test.go` | Yes |
| N12 | Non-streaming OpenAI paths stored tool-call arguments verbatim (`"{bad"`): strict servers then rejected every later request (session stuck), and the transcript writer silently dropped the whole assistant turn; the streaming path ran the tool on `{}` | `llm.ToolUseBlock` / `toolCallInput`: invalid arguments become `{}` with an unexported `InvalidInput` mark (never serialised) in all three provider paths and the harness's streaming assembly (which also replaces its bracket-counting validity check with `json.Valid`); `execOne` answers such a call with an error asking for valid JSON instead of running the tool; the transcript writer re-encodes a message whose `RawMessage` is invalid as `{"invalid_json": "<text>"}` instead of dropping it | `llm/types.go`, `llm/openai.go`, `llm/openai_responses.go`, `llm/accumulate.go`, `harness/query.go`, `harness/tools.go`, `transcript/transcript.go`, `llm/toolargs_test.go`, `harness/hidden_tools_test.go`, `transcript/sanitize_test.go` | Yes |
| U1 | Upstream fixes missing from the fork: Bash timeout orphaned the command's children (479 processes, 16 OOM kills upstream); no memory bound on background tasks | Ported from Autumn-27/Norma: `5f0cee8` (synchronous Bash, background tasks and PTY sessions cancel their whole process group; `WaitDelay` on the synchronous path), `f541897` + `bbbb4c6` (RSS watchdog per task process group, Pss re-check before a kill, one sampler per Manager, default cap 80% of the cgroup or host memory, `AGENT_CORE_TASK_MEM_CAP`, kill reasons shown by TaskList/TaskOutput). Messages the fork had translated to English stay English | `tool/bash.go`, `tool/task.go`, `tool/task_unix.go`, `tool/task_windows.go`, `tool/shell_session.go`, `tool/mem_linux.go`, `tool/mem_other.go`, `tool/tasklist.go`, `tool/taskoutput.go`, `agentcore/agentcore.go`, upstream tests `tool/bash_kill_test.go`, `tool/mem_linux_test.go`, `tool/task_memory_test.go`, `tool/task_memory_linux_test.go`; `tool/english_messages_test.go` (field rename) | Upstream already |
| N14 | Synchronous Bash buffered output without a limit, and its timeout did not kill descendants (`sleep 300 & echo hi` with a 1 s timeout returned after 5 minutes) | The timeout part is U1 (`5f0cee8`). Here: the synchronous path's output buffer is capped at the background-task output budget (50 MiB); the write that passes it kills the process group and the call reports `[terminated: output exceeded the … per-command output cap]` | `tool/bash.go`, `tool/bash_sync_bounds_test.go` | Yes |

Not patched here (see the review): N6 (`ExecuteExtraTool` skips the inner tool's checks; ARTEX's
guard unwraps it), N7, N8 and N13 (sandbox-off paths ARTEX mitigates), N15 (PTY size and session
count from the model are unbounded), N16–N23 (low or informational).

## Verification

- Import: `diff -r` against `go mod download github.com/BaaRai/Norma@v0.4.14` in the pinned Go
  image (checksum equal to the old `go.sum` entry): identical.
- `go mod verify` checks only modules from the proxy; it does not hash directory replacements.
  The import commit and this file are the record of what the directory should contain.
- vt10x: `FuzzWrite` (`../vt10x/hostile_test.go`) ran for 5 minutes, about 8 million inputs, in a
  network-less container without a crash or a write over 2 s; both crashers from the review are
  regression cases.

## Re-syncing with upstream

1. Pick the new base (a BaaRai/Norma tag, or an Autumn-27/Norma tag once the fork and upstream
   converge) and download it in the pinned Go image:
   `GOFLAGS=-mod=mod go mod download -json github.com/BaaRai/Norma@vX.Y.Z`.
   Compare the `Sum` it prints with the checksum database (`sum.golang.org`).
2. Produce the patch set: `git log --format='%h %s' -- third_party/norma third_party/vt10x`
   lists the import commit and one commit per patch; `git diff <import-commit> HEAD --
   third_party/norma` is the whole delta (this file included).
3. Replace the directory with the new module bytes, commit that alone ("import vX.Y.Z
   unmodified"), then re-apply each patch commit (`git cherry-pick`, or `git apply` of its diff)
   and drop the ones upstream has fixed. Update the table above.
4. Keep `module github.com/Autumn-27/norma` and the `replace` directives as they are. ARTEX's
   `require github.com/Autumn-27/norma v0.4.11` names a version that exists only on the fork;
   the directory replacement makes that number irrelevant, but never drop the `replace`.
5. Run `go mod tidy` in ARTEX, then `go test -race ./...` here and in `../vt10x`, and ARTEX's
   build and tests.
