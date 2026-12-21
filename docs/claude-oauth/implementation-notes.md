# claude-oauth: Implementation Notes and Status

> [!NOTE]
> This is a translation. The [Chinese version](implementation-notes.zh.md) is the original and wins if the two disagree. It is a dated status record (2026-12-06), not a description of current behaviour; for that, see the [usage guide](index.md) and the [design](design.md).

Written by [cos7](https://github.com/cos7) for [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter). Based on upstream [ARTEX](https://github.com/BaaRai/ARTEX), as of 2026-12-06.

The design is in [claude-oauth: Architecture and Design](design.md) (called "the design document" below). This page holds what changes as the work progresses: which files changed, what was tested, the point-by-point comparison with a similar implementation, and what is still to do.

## 1. Changes that wire it into ARTEX

A new format constant, `FormatClaudeOAuth`; everything else makes existing logic accept a profile that has "no key and no base URL":

| Location | Change |
|---|---|
| `agent/provider.go` | The format constant; `NeedsAPIKey()` returns false for it; `FromEnv` / `ConfigFrom` support `claude-oauth` (base URL cleared, the key is the profile's setup-token, default model `opus`); `NewProvider` routes it to the bridge |
| `db/schema.sql`, `db/migrations_fork/0001_…sql` | The new value added to the `llm_profiles.format` CHECK constraint |
| `db/config.go` | `PoolProfiles` does not exclude it for lacking a key (a call without a token reports 401 by itself); `SaveProfile` stores the setup-token encrypted as the key (blank keeps the old value), clears the base URL, and clears a leftover key when switching from another format |
| `server/server_mgmt.go` | Validates and clears fields when a profile is saved; switching to this format no longer requires re-entering a key; the model-list endpoint uses the token to query the Anthropic Models API (`GET /v1/models`) through the profile's proxy, falling back to the sidecar's `models` command (Claude Code's /model list) when that fails or is empty; reports `no usable Claude token (401): …` when there is no token or on a 401 |
| `server/task_llm.go`, `engine.go`, `task_llm_wait.go`, `llmpool.go`, `goals.go`, `server.go`, `scheduler.go`, `engine_timeout.go`; `llmpool/`; `agent/planner_progress.go`; `db/task_llm_wait.go`, `schema.sql`, `migrations_fork/0002_…sql` | Subscription quota holds and checkpoint waits (design document, Section 8) |
| `server/task_resolution.go` | Task profile resolution does not treat it as unusable for lacking a key |
| `agent/claude_bridge_refusal.go` (new), `claude_bridge.go`, `claude_bridge_process.go`; sidecar `src/session.ts`, `errors.ts`, `env.ts`, `protocol.ts`, `PROTOCOL.md` | Switching to the refusal fallback model after a safeguard refusal (design document, Section 7.1); protocol bumped to v3. No server code changed: the task router and the worker's model_error rerun already retry this kind of error; only one test was added (`server/task_llm_wait_test.go`) |
| `web/…/system/llm/page.tsx` and others | A new "Claude OAuth" format on the LLM Profiles page (with a write-only CLAUDE_CODE_OAUTH_TOKEN field and a Models API model list), hiding fields that do not apply; type definitions updated to match |
| `Dockerfile` | A new `claude-bridge` build stage compiles the TS; the runtime stage installs production dependencies and the Claude Code binary for the platform, deletes the musl build, and runs `--version` once at build time to confirm it works |
| `docker-compose*.yml`, `.env.example` | Do not pass `CLAUDE_CODE_OAUTH_TOKEN`: the token exists only in profiles |
| `README.md`, `docs/claude-oauth.md` | Usage guide |

Profile field mapping: Thinking *Enabled* → adaptive + summarized, *Disabled* → off; reasoning effort → SDK effort (`low`/`medium`/`high`/`xhigh`/`max`, `high` when blank); a blank model defaults to `opus` (the CLI alias for the latest Opus), the same for every role, with an explicit value in the profile taking precedence; max tokens → `CLAUDE_CODE_MAX_OUTPUT_TOKENS` (applied when a session opens); the proxy accepts only `http://` / `https://`.

### 1.1 UI

While waiting, the LLM button on the task detail page shows "Subscription limit · resumes <time>", and its popover explains why. The task DTO gained `llm_wait_until` (RFC3339) and `llm_wait_reason`. The activity feed gets one entry when the wait starts and one when it resumes, each with a toast. The new UI text does not go through i18n (like the rest of this branch's claude-oauth UI text).

## 2. Code size and tests

| Part | Files | Lines |
| --- | --- | --- |
| Go provider | `agent/claude_bridge.go`, `_history.go`, `_process.go`, `_quota.go`, `_refusal.go`, `_usage.go` | about 2340 |
| Subscription waits (server / db) | `server/task_llm_wait.go`, `db/task_llm_wait.go` | about 300 |
| Go tests | `agent/claude_bridge_test.go` (18), `_quota_test.go` (8), `_failover_test.go` (3), `_refusal_test.go` (9), `_live_test.go`; `llmpool/pinned_test.go`; `server/task_llm_wait_test.go` (7); 1 planner test; 1 claude-oauth test each in `db/` and `server/` | about 2500 |
| Sidecar source | `sidecar/claude-bridge/src/*.ts` (8 files; `session.ts` is half of it) | about 1340 |
| Sidecar tests | `test/fake.ts`, `test/session.test.ts` (35) | about 820 |
| Changes to existing files | Wiring the provider, quota waits, usage panel and UI into existing files | see `git diff --stat upstream/main` |

The Go unit tests use a fake sidecar and cover: a plain text turn, a tool turn plus continuation, a multi-tool turn, a rebuild on history mismatch, a rebuild on tool-set change, one-shot calls, context cancellation, recovery from a sidecar crash, quota-exhaustion mapping, transparent rebuild of an expired session, concurrent calls on a busy session, idle reaping, raw request recording, history digests, the replay prompt, and config parsing. This round added subscription holds, no failover plus one in-place retry on local faults, the default model, and the rebuild and session-close logs (2.1); refusal fallback came after that (2.2).

Verification results of the second round on 2026-12-06 (Windows host, a temporary Postgres 16 container):

- `go build ./...`, `go vet ./agent ./db ./server ./llmpool`: pass
- `go test ./llmpool`, `./db` (with Postgres): all pass
- `go test ./agent` (with Postgres): everything new in this round and everything bridge-related passes; 4 failures (symlink permissions, directory sync refused) that also fail on a clean export of `HEAD` without this branch's changes, i.e. environment problems on this Windows machine
- `go test ./server` (with Postgres): everything new in this round and everything claude-oauth-related passes; 21 failures (symlink permissions, directory sync refused, PowerShell not accepting `&&`, path separators) that also fail on a clean `HEAD`
- sidecar `npm test`: all 30 pass; `npm run build` regenerated `dist/`
- `tsc --noEmit` under `web`: no errors; `npm run test:i18n`: all 11 pass

The early spike used 6 sets of probe scripts (neither the scripts nor the samples are in the repository). They probed: login methods and their priority against API keys, behaviour in a container with no login / a fake token, handlers parked for a long time (up to 12 minutes), parallel versus serial tool calls, passing raw JSON Schemas through, connectors, interrupts, request-body capture, stream events (including summarized thinking), and assorted timeouts.

### 2.1 Tests for the subscription quota work

- agent: hold rules (various event combinations, extend-only, expiry, manual release, the threshold environment variable); end-to-end with the real provider plus a fake sidecar: after a hard rejection, other sessions and one-shot calls fail without touching the sidecar; when the threshold is crossed or extra usage is in play, the current turn runs to completion and the next turn is rejected; default model and effort; rebuild and session-close logs; no failover and one in-place retry on local faults.
- llmpool: marked errors do not fail over and do not touch the circuit breaker (streaming and non-streaming).
- server: the task router calls `wait` on a hold, does not advance the chain, does not escalate, does not retry; other marked errors do not escalate; end-to-end with Postgres: recording the wait, announcing it only once, the resolver stopping, DTO fields, reading back after restart, no resume before expiry, resume on expiry with intents reopened, deadline credited back, manual save resuming early; a rejected goal decomposition does not fail the task and is rerun when the wait ends; a subscription profile is the tail of the global pool, and no pool is built when it is the head.
- planner: a rejected round is not recorded as a planning failure.
- Usage panel: the agent keeps the latest reading per login and window (new readings replace old ones, past the reset time it reports reset, grouped by login, no token in the output), and a fake sidecar's `rate_limit` event is recorded against the login of the session that emitted it; the server endpoint groups by the token saved in each profile and includes hold state; the empty state and a profile read error are also tested.
- Reasoned about but not covered by tests: the engine's `runIntent` terminal-routing line itself (`isTaskLLMQuotaBlocked`) has no end-to-end test; the basis is the routing function's unit tests and the existing tests for the same branch when a chain is exhausted. The main agent and chat behaviour was derived from reading the code.

### 2.2 Tests for the refusal fallback

- sidecar (5 new in `session.test.ts`): a `message_delta` with `stop_reason: "refusal"` emits exactly one `turn_error` `refusal`, with the category and no status code; the refusal's `message_delta` and `message_stop` are not forwarded; the explanation goes only to the log, scrubbed; a following `model_refusal_no_fallback`, error frame or result is not reported again; a refusal is also recognized when only `model_refusal_no_fallback` or only the error frame arrives, and a malformed category is dropped; `model_refusal_fallback` is a desync both mid-turn and while idle; the session options carry both disable switches and `switchModelsOnFlag: false`, and an inherited `CLAUDE_CODE_REFUSAL_FALLBACK_CATCH_ALL` is removed.
- agent (`claude_bridge_refusal_test.go`, the real provider plus a fake sidecar; the fake sidecar gained a few `refuse*` directives that refuse only on a given model): model comparison; switching in place while there is no content yet (refusal before any event, and refusal after `message_start`), where only the model changes, the history is replayed unchanged, and the switch and rebuild logs plus the refused session's close log appear; refusal after content: the error is marked, its text is exactly what the server test uses, there is no status code, it does not look like quota, the resend lands on `claude-opus-5`, later continuations and a rebuild caused by a tool-set change stay on `claude-opus-5`, the close log says `demoted=true`, and other keys on the same provider are unaffected; already on the fallback model (the profile is that model, or it just switched and was refused again): no further switch, no loop; a call without a session id switches only in place for that call; the local-fault retry and the model switch have budgets that do not consume each other (both orders tested); after idle reaping, it goes back to the profile's model; inside an `llmpool.Pool` with a paid member behind it (in-place switch succeeds, raised after content, refused again after the switch), it never fails over to the paid member and the circuit breaker is untouched.
- server (1 new in `task_llm_wait_test.go`): with a marked error of the same text, the task router does a same-provider retry and gets an answer when only `message_start` has been emitted, re-raises it unchanged once output has been committed, and `retryableWorkerModelError` is true (the worker will rerun); the chain does not advance.

Verification results of this round (Windows host, no Postgres):

- `go build ./...`, `go vet ./agent ./llmpool ./server`: pass
- `go test ./agent -run 'ClaudeBridge|ClaudeOAuth|ClaudeQuota|ClaudeSubscription|ClaudeRefusal'`: all 38 pass (also stable with `-count=3`); `go test ./llmpool`: pass; `go test ./server -run 'TaskLLM|ClaudeOAuth|ClaudeSubscription|IsQuotaExhausted|IsRetryable'`: pass (tests needing Postgres skipped)
- `go test ./agent` without `-run` (no Postgres, database tests skipped): only `TestOpenScanOutputConfinement` fails, because `os.Symlink` reports insufficient permissions, the known symlink permission problem on this machine, unrelated to this change
- sidecar `npm test`: all 35 pass; `npm run build` regenerated `dist/`

How to turn off the CLI's own refusal handling was worked out by reading SDK 0.3.337's `sdk.d.ts` (`SDKModelRefusalFallbackMessage`, `SDKModelRefusalNoFallbackMessage`, `Settings.switchModelsOnFlag`) and the JS inside the bundled CLI binary (`@anthropic-ai/claude-agent-sdk-win32-x64/claude.exe`, CLI 2.1.337): the refusal fallback's master switch reads `CLAUDE_CODE_DISABLE_REFUSAL_FALLBACK` (a boolean environment variable; `CLAUDE_CODE_NO_MODEL_FALLBACK` also turns it off), and whether each request can arm it also depends on `switchModelsOnFlag` (on by default); `CLAUDE_CODE_REFUSAL_FALLBACK_CATCH_ALL` only decides, once armed, whether refusals without a category mapping take the fallback; the main thread also has a same-model refusal retry, which reads `CLAUDE_CODE_DISABLE_REFUSAL_RETRY`. The SDK's `fallbackModel` option is for overload and unavailability, and the sidecar does not set it.

## 3. Comparison with a similar implementation: the Claude Code ↔ ARTEX "code mode" bridge

Source: Mohamed Thoufeeq, "'AI Won't Help You Hack.' I Plugged Claude Code Into an Autonomous Pentest Platform…" (Medium, 2026-11-25). The author's bridge code is not public; what follows is based only on the article text.

The table of differences between the two approaches and the decision not to adopt code mode are in Section 11 of the design document; this section records the point-by-point comparison.

### 3.1 The five pitfalls, one by one

**Pitfall 1: the agent's own shell is not your sandbox.** When the author's Claude Code got tired of waiting for results, it ran `nslookup` and certificate-transparency queries directly on the workstation, bypassing the scope gate, approvals, noise control and evidence capture, completely invisible to the platform. This is the most important point in the article.

Where we stand: `tools: []` turns off every built-in tool, `allowedTools` lists only `mcp__artex__*`, `settingSources: []`, `strictMcpConfig: true`, and account connectors are blocked too. During the spike we captured the request actually sent to the API (the hardened request capture); its tool list contained only `mcp__artex__noop`, so the model really had no shell.

What was missing was a second safeguard and a regression check; everything rested on the single `tools: []` switch. That has now been added:

- An explicit `disallowedTools`: SDK 0.3.337's `BUILTIN_TOOL_NAMES` (54 names) plus the old names from `LEGACY_TOOL_NAME_ALIASES` (`Task`, `KillShell` and so on), backing up `tools: []`. A sidecar unit test fails if any name the SDK exports is missing from our list, so an SDK upgrade forces a second look.
- When `session.ts` handles `content_block_start`, a `tool_use` name must be exactly one of the `mcp__artex__*` names registered for this session; otherwise it is immediately a desync, the session is closed, and the block is not forwarded to the host (previously it was forwarded under its original name with the prefix stripped). `server_tool_use`, `mcp_tool_use` and any other tool block are handled the same way.
- An assertion added to the live test: the sidecar forwards the CLI's `system/init` (the tool list and model the session actually got) to the host as a `session_init` event, the host records it on the session, and the test checks that the list contains only `mcp__artex__*`. This is the closest thing to "the tool list sent to the API" visible from the host side: the init list is the set of tools the CLI session has, and with tool search turned off it is the set of tools in the request, which is also what the spike's capture showed. Seeing the real request body requires capturing traffic between the CLI and the API as the spike did; the host side cannot see it. When the host receives an init containing non-host tools, it logs a warning but does not fail (there was no way to verify by running it whether some tool cannot be turned off, and failing could make the whole format unusable).

**Pitfall 2: the model guesses tool arguments.** The author did not give the model the schemas; the model guessed wrong field names, ARTEX rejected the calls as "out of scope", and the model then made up a plausible but wrong conclusion. Our schemas are passed through unchanged, so this problem does not arise, and nothing needs to change.

**Pitfall 3: summarizing before seeing results.** Because the author's calls are executed after the fact, the model got placeholders and wrote up "nothing was done" as fact. One run had 244 real commands, another had 0. Our handlers park until the real results come back, so the model's sense of time matches the orchestrator's. The related risk is the CLI timing out by itself and moving on while a tool runs for a long time. The spike's timeout script confirmed that a 5-second timeout causes exactly that, so the server timeout is set to the maximum value of a Node timer, with desync detection as a backstop. Nothing needs to change.

**Pitfall 4: the plumbing the native API gives you for free.** Unique call IDs, results matched to calls and deduplication are all guaranteed by native tool use. The author also ran into a 70 KB planner prompt exceeding Windows's command-line length limit of about 32K. I checked SDK 0.3.337's bundled code: it has no `--system-prompt` argument, and `systemPrompt` travels over stdin inside the initialization control message, so this does not affect us. The live test now has a case with a system prompt of about 120 KB (a passphrase placed at the very end; it counts as received only if the model answers it correctly). It has not yet been run on Windows.

**Pitfall 5: picking the wrong model.** The author defaulted to the smallest, fastest model; planning was shallow and conclusions came too early, so they later switched to the strongest model with high effort. Our default used to be `sonnet`; following the owner's decision it is now:

- Default model Opus 5.5 (`claude-opus-5-5`; now the alias `opus`) with default effort `high`, the same for every role (planner, worker, main agent, chat, assorted helpers). The default applies only when the profile leaves it blank; a value set in the profile wins. `ConfigFrom`, `FromEnv`, the provider itself, the pre-filled values for a new profile in the web UI and the model list were all changed.
- The cost is that quota runs out faster: the subscription is shared by all roles. `docs/claude-oauth.md` describes how to save quota: bind the worker role (or the task chain) to a second claude-oauth profile using `sonnet`, and keep the planner and main agent on Opus. When the quota runs low, it does not switch to an API key; it waits (design document, Section 8).

### 3.2 Problems found during the comparison, beyond the article

**Local faults triggered failover.** `shouldFailover` in `llmpool/pool.go` treats every error without an HTTP status as a transport failure and switches profiles. A number of our errors carry no status: a sidecar crash (`errBridgeExited`), `desync`, `stream_restarted`, `unstreamed`, `session_ended`, `unknown`.

Reproduced with a test (`agent/claude_bridge_failover_test.go`, the real provider plus a fake sidecar, placed in an `llmpool.Pool` with a "paid member" behind it): before the fix, when the first turn of a new session hit any of these five errors, the request was switched to the paid member, which answered it; when the sidecar crashed after emitting `message_start`, there was no switch (the pool's "events already emitted" window prevented it).

The current approach:

- The provider rebuilds and retries once in place, under the same condition as the "transparent rebuild of expired sessions": no event emitted upstream yet, and this is the call's first failure. Both open and continue are covered.
- If the retry still fails, the error is raised with the `PinnedToProfile` marker: the global pool does not switch, the circuit breaker does not count it, and the task chain neither advances nor enters the consecutive-failure escalation. The upper layers apply their usual bounded retries: the task router's same-provider retry (2 by default, with backoff) and the worker's model_error rerun (2 by default, 3-second backoff), after which the intent is recorded as blocked. There is no tight loop.

**Observability.** Added:

- Every rebuild logs one info-level `[claude-bridge] rebuilding session` with the key, the new session id, the reason, which rebuild this is for the key, and the number of history entries. Reasons are specific: history diverged (compaction, resume, an edited record), the new message does not line up, which of system prompt / tool set / model and so on changed, session already closed, sidecar restarted, previous attempt failed (with the failure kind), returning after idle reaping or the session cap.
- Every session close logs one `[claude-bridge] session closed`: turns, tool calls, rebuilds, open reason, and input / output / cache read / cache write tokens. Persistent sessions log at info, one-shot sessions (summaries, side questions) at debug.

## 4. Not done yet

Verification:

- The live test on a real subscription (`ARTEX_CLAUDE_BRIDGE_LIVE=1 go test ./agent -run TestClaudeBridgeLive`) has not been run, including the new "only `mcp__artex__*` tools are offered" assertion and the 120 KB system prompt case.
- No samples have been captured of the `rate_limit_event`s the CLI actually emits on a real subscription when nearly at the limit, used up, or on extra usage. The reasoning in Section 8 of the design document is based on SDK 0.3.337's type definitions and bundled code, and the tests use events constructed from the types.
- The effect of `disallowedTools` on the real CLI (whether some name prevents a session from starting) has not been verified by running it.
- The Docker image has not actually been built; the two new Dockerfile sections are unverified.
- No profile has been created in the web UI to run a complete task, and the wait state has not been seen in the UI.
- Refusal fallback (design document, Section 7.1) has never been observed on a real subscription: that `stop_details` sits in `message_delta.delta`, that a `message_start` always precedes a refusal, and the category values were all inferred from the bundled CLI code and the SDK types, and the fake sidecar is built on those inferences. The two environment variables and the `switchModelsOnFlag` setting that turn off the CLI's own handling were also only read from code; it has not been confirmed by running it that the CLI really no longer switches models or retries by itself (if it did, it would only show up as a desync, never as a silent model switch). These names need a second look whenever the CLI is upgraded.
- Whether `claude-opus-5` is available on a subscription login, and how Opus 5's weekly window is counted after a switch, has not been tried. The live test has no refusal case (refusals cannot be triggered reliably).
- After a refusal, the end-to-end path where a worker reruns via model_error and lands on the fallback model has no test; the basis is the unit tests of the task router and `retryableWorkerModelError`, the fact that norma does not record a turn whose stream failed (the `ReasonModelError` branch in `harness/query.go`), and the fact that the session id stays the same when a worker reruns. The behaviour of the planner, main agent and chat was derived from reading the code: the next call uses the same session id, so it lands on the fallback model.
- No `CHANGELOG.md` entry has been added.

Status of the changes coming out of Section 3:

1. Immediate desync on a non-host tool call + explicit `disallowedTools` (3.1, pitfall 1): done, with unit tests.
2. One in-place retry on local faults instead of direct failover (3.2): reproduced with a test first, then fixed, with unit tests.
3. Per-session counters and rebuild-reason logs (3.2): done, with unit tests.
4. Two live-test assertions: the tool list contains only `mcp__artex__*` (implemented via `session_init`, see 3.1); a system prompt over 100 KB: written, not run.
5. Model pairing in `docs/claude-oauth.md` (3.1, pitfall 5): default changed to Opus 5.5 + high, and the doc describes the quota-saving pairing.

Leftover design issues (passive quota information, waits stopping the whole task, the scope of a manual resume) are listed in Section 12 of the design document. One more in the UI: the "polling order" display on the LLM page still lists every profile and does not mark that members after a subscription profile will no longer be used.
