# December 2026 security review

- Subject: the fork at HEAD `901452dc` (identical to the main branch of [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter))
- Upstream baseline: [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) `521e0121`; fork changes = `git diff 521e0121 901452dc` (102 files, +14962/−1741)
- Date: 2026-12-21
- Method: read-only static review by 7 parallel review agents, one per area:
  1. Fork code
  2. Supply chain and backdoors
  3. Web/API
  4. Sandbox isolation
  5. Parsing of hostile input
  6. Front end and peripheral components
  7. Core engine quality

  The lead reviewer re-checked the key conclusions against the source one by one (marked "verified").
- Limits:
  - The review environment had no Go toolchain: nothing was compiled, no tests were run, and govulncheck was not run.
  - The external core dependency `github.com/BaaRai/Norma v0.4.14` (agent loop and LLM call framework) is not in the repository and was **not reviewed**.
  - The prebuilt ghcr images were not reviewed.
  - No dynamic testing was done.

The fixes for these findings were made on the `security-hardening` branch; see [Security hardening changes](hardening-changes.md) for the list.

> [!NOTE]
> This report describes the code as reviewed (`901452dc`). The "Status" under each finding says whether it was fixed later and in which commits; every `file:line` reference also points at the reviewed version.

---

## 1. Summary

| Area | Conclusion |
|---|---|
| **Backdoors, malicious code** | **None found**. The fork's author changed only the Claude OAuth bridge code; the token is only sent to `api.anthropic.com`. No telemetry calls home and no obfuscated code |
| **Supply-chain hygiene** | **Very good**. Base images are pinned by digest, downloaded tools are checked against sha256, pip uses `--require-hashes`, npm uses `npm ci --ignore-scripts`, CI actions are pinned by SHA; npm audit of the sidecar reports 0 |
| **Security of the platform itself** | **Clearly better than comparable projects**. Authentication, SSRF, path handling, encrypted storage and sandbox network isolation are carefully designed and backed by many security regression tests |
| **Your largest practical risk** | **Not being hacked, but the defaults**: ① Turbo auto-approval is on by default and, with domain suffix matching, can test out-of-scope assets without you noticing; ② there is no time or budget limit by default; ③ account risk from running automated pentesting on a subscription OAuth login |
| **Code quality** | Above average. More test code than source (228k vs 206k lines), CI runs `-race` and govulncheck; but panics are not isolated, database calls have no timeouts, there are a few data races, and some very large files and very long functions |

**In one sentence**: usable, but **build it locally from source** and check the settings in section 3 before your first task.

---

## 2. Findings (ordered by practical risk to you)

Severity is rated for local use in bug bounty work. "Upstream" means the issue comes from BaaRai/ARTEX; "fork" means it was introduced by the cos7 fork.

### High

#### H1. Turbo (auto-approval) is on by default, contrary to the comments and the UI (upstream, verified)
- **Where**
  - `server/server.go:2145`: `Turbo: req.Turbo == nil || *req.Turbo`, so an omitted value means on.
  - `server/orchestration.go:355`: subtasks the agent creates with `spawn_task` also get `turbo := true`.
  - This came from upstream commit `782f13fd` (BaaRai, 2026-12-12), "enable task-level Turbo mode by default".
  - The comments in `server/dto.go:77` and `db/schema.sql:586`, and the UI tooltip, still say "off by default".
- **What Turbo does**: it automatically approves target-gate and "ask" intercept rule requests, and writes the approved hosts into `task_scope`, which opens sandbox egress to them.
- **Why it is dangerous**:
  - Domain authorization uses **suffix matching** (`db/turbo.go:408`: `d == g.Value || HasSuffix(d, "."+g.Value)`). Approving `example.com` lets every `*.example.com` through automatically.
  - Common bug bounty exclusions (`status.example.com`, subdomains hosted by third parties, out-of-scope assets under `*.example.com`) are **tested silently**.
  - In addition, `target_gate` is off by default for a task without linked companies and intercept rules (`server.go:2056`), which leaves sandbox egress as the only scope control.
- **What to do**: set `turbo: false` explicitly when creating a task; write each program's exclusions as **block rules** rather than relying on not approving them; in the long run the default should go back to false and the comments be fixed.
- **Status**: **Fixed** (`41fdc58b`, `e9579aea`). An omitted, null or false `turbo` now means off for `POST /api/tasks`, `spawn_task` and `POST /api/conversations`, so chat conversations too, and the UI defaults match. Domain suffix matching is unchanged; exclusions still need block rules.

#### H2. No run limits by default; a task can spend without end (upstream, verified)
- **Where**
  - `db/schema.sql:561`: `timeout_seconds DEFAULT 0`; `:872`: `max_turns DEFAULT 0`, meaning unlimited.
  - `agent/budget.go`: token, turn and spend budgets only apply when `ARTEX_TASK_BUDGET_*` or `ARTEX_INTENT_BUDGET_*` are set (`.env.example:267-275` has them all commented out).
  - The planner does not call `SetRunTimeout` (`server/task_llm.go:929`), so one planner round has neither a time nor a turn limit.
- **Consequence**: a "find vulnerabilities" goal is never judged complete. The planner wakes at least every 600 seconds and dispatches workers, the loop never ends, and it keeps using your Claude subscription window (the fork pauses at 90% until the window resets and then **keeps going**); requests to the target continue as well.
- **What to do**: set `timeout_seconds` on every task; set `ARTEX_TASK_BUDGET_TOKENS` and `_TURNS` in `.env`; give the planner agent a `max_turns`.
- **Status**: **Fixed**. `.env.example` now ships run budgets: 2000 LLM calls and 150M tokens per task, 150 calls and 15M tokens per worker run (`dacd1d72`); the planner agent's `run_seconds` (1200 s by default) now bounds each planner round (`cecddd12`). In round 2, `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS` (4 h in `.env.example`) gives every task created without a timeout a deadline; an operator can still ask for none, an agent cannot (`0967ba6d`). An existing `.env` does not get these values automatically.

#### H3. Account and compliance risk of automated pentesting on a subscription OAuth login (fork design, not a code defect)
- The fork's own documentation ([the bridge guide](../claude-oauth/index.md), README) already warns that Anthropic's terms require Agent SDK developers to use an API key and restrict relaying requests through subscription credentials.
- In addition, `agent/claude_bridge_refusal.go:23` **automatically reruns a turn on `claude-opus-5`** when Claude's safeguards refuse it. The sidecar turns off the CLI's own fallback and the host side does it instead.
- Large volumes of automated offensive traffic, combined with systematically retrying around refusals, may get the subscription account flagged or banned.
- **What to do**: read the terms yourself before deciding; consider an API key profile for serious work against hostile targets; consider turning the refusal fallback off.
- **Status**: **Partly fixed**. The refusal fallback is opt-in (`ARTEX_CLAUDE_REFUSAL_FALLBACK`, off by default); while it is off, a refused turn is returned as an error and neither the task router's retry nor the worker's `model_error` rerun reissues it (`d2c87ecc`, `6c8a5657`). The terms risk of running automated traffic on a subscription remains, and is your call.

### Medium

#### M1. Egress policy of panel-side tools has no hard never-list (upstream, verified)
- **Where**: `agent/sandbox.go:434` builds the policy with `sandbox.NewEgressPolicy(...)` and never sets the policy's `Never` list (the last constructor argument is the logger). `taskScopeAdd` in `server/server.go:2684-2712` accepts any CIDR.
- **Difference from the runner side**: the runner-side egress proxy has `sandbox/never.go`, which always denies loopback, 169.254/16, the Docker subnets, gateways and NAT64; **tools that run in the panel process** (WebFetch, custom `http` tools, `target_fingerprint`, shared-browser navigation) have no such list.
- **Attack path**:
  1. You approve a very wide CIDR, such as `10.0.0.0/8` or `172.16.0.0/12` for an internal engagement, or enter `0.0.0.0/0` by mistake.
  2. An injected agent uses WebFetch to reach `127.0.0.1:8788` (the unauthenticated recording proxy, see L1) and from there any address, or goes straight at the panel API on `127.0.0.1:8787`, Postgres, the runner, or a cloud metadata service.
  3. The statement in the [Sandbox](sandbox.md) documentation that "no scope opens loopback" holds only on the runner side.
- **What to do**: never add loopback, link-local or wide CIDRs such as 172.16/12 that cover the Docker networks to a scope. In code, `SandboxEgressPolicy` should also get the `neverCIDRs`, and adding scope should refuse those prefixes.
- **Status**: **Fixed** (`75a5d5c7`, `98bd217e`). Panel-side tools now have a hard never-list: whatever the scope says, they refuse loopback, `0.0.0.0/8`, link-local and metadata addresses, NAT64 / 6to4 / Teredo forms, and the panel's own interface networks. The task and company scope endpoints answer `400` for prefixes wider than `/8` (IPv4) or `/16` (IPv6) or overlapping the never-list. In round 2 the panel's own gateways, the Docker host (`host.docker.internal` and friends) and `172.17.0.1` joined the list (`6fa1f110`). Remaining gap: gateways of Docker bridges the panel is not attached to.

#### M2. CONNECT and SOCKS tunnels do not check SNI and Host, so a shared CDN can reach out-of-scope sites (upstream)
- **Where**: `sandbox/proxy.go:206+`. The policy checks only the authority in the CONNECT request, pins the resolved IP and then relays bytes unchanged.
- **Attack path**: `CONNECT in-scope.example:443` (resolving to a shared Cloudflare, Akamai or similar edge IP), then send `SNI/Host = out-of-scope.com` inside the tunnel, and the CDN routes the request to the out-of-scope customer. CONNECT does not restrict ports either.
- **Why it matters**: for bug bounty work this is a **program-rules and legal risk**, and prompt injection can trigger it on purpose.
- **What to do**: turn on traffic capture (MITM) where you can, so inner requests are checked again; in code, parse the ClientHello and check that the SNI matches the authority. Also be aware that a domain-type scope means trusting the target's own DNS answers.
- **Status**: **Fixed** (`800749b2`), with documented limits. After the egress proxy allows a `CONNECT` or SOCKS5 target it reads the first bytes the client sends: the TLS ClientHello SNI or the HTTP/1 `Host`. A name that is neither the target nor in scope closes the tunnel (`deny_sni_mismatch` / `deny_host_mismatch`). In round 2 it turned out that, with capture on, the recording proxy forwarded every request inside an intercepted tunnel without a scope check, and dialled an absolute `http://` URL sent inside TLS directly from the panel (reaching its loopback). Every inner request of a policy-routed tunnel is now checked against the task's scope, absolute URLs go through the egress leg, and worker tunnels are never passed through (`e200db26`). See [Sandbox](sandbox.md). A domain-type scope still trusts the target's DNS answers.

#### M3. The shared browser runs Chromium with `--no-sandbox` inside the panel container (upstream, optional feature, off by default, verified)
- **Where**: `server/sharedbrowser.go:337`. The feature switch is `ARTEX_SHARED_BROWSER`, off by default (`sharedbrowser.go:39`). `skills/api-recon/scripts/runtime_harvest.js:97` also uses `--no-sandbox --ignore-certificate-errors`, but that script runs in the worker sandbox, so the impact is smaller.
- **Risk**:
  - A hostile target page needs only one Chromium n-day renderer bug to run code as uid 10001 in the **panel container**, which can reach runner-net, Postgres and the local API over TCP.
  - Subresources, fetch and XHR on the page are not scope-checked (the documentation says so), and can be used for SSRF against the panel's networks.
- **What to do**: keep it off. If you really need it, run it in a separate disposable container with its traffic going through the task's egress proxy.
- **Status**: **Fixed** (round 3, `2c38ccfb`, `8c7e48b8`). With `ARTEX_SANDBOX=required` the shared browser runs in its own per-task container created by the runner (uid 10001, read-only rootfs, no mounts, task network only), all page traffic goes through the task's egress proxy, and Chromium's own sandbox is on through a derived seccomp profile (`ARTEX_BROWSER_CHROMIUM_SANDBOX=off` falls back to `--no-sandbox` inside the throwaway container). The panel only talks DevTools through the runner. Remaining: Docker backend only; playwright-mcp still runs in the panel. See [Sandbox](sandbox.md).

#### M4. CSP does not restrict scripts; the login token is in localStorage and valid for 7 days (upstream, defence in depth, verified)
- **Where**: `server/security_headers.go:25` sets only `frame-ancestors 'self'; img-src 'self' data: blob:`; `web/src/lib/auth.ts:38` stores the token in localStorage; `server/auth.go:38` sets a 7-day lifetime.
- **Current state**: two reviewers independently traced every HTML output point and **found no XSS so far**:
  - There are only 2 uses of `dangerouslySetInnerHTML`, both with static data.
  - Markdown goes through `react-markdown` without `rehype-raw`, which filters `javascript:` links.
  - Every URL supplied by a target goes through `httpHref`, which allows only http/https.
- **Risk**: any future XSS (from a new feature or a dependency bug) could steal the token directly and take full control of the platform, which amounts to running commands and exporting every credential.
- **What to do**: add `default-src 'self'; script-src 'self' 'sha256-…'; connect-src 'self'; object-src 'none'; base-uri 'none'`.
- **Status**: **Fixed** (CSP: `ea094a2b`; round 3: `0b6cdd8b`, `e18ebcad`). The console session now lives in an HttpOnly, SameSite=Strict cookie (`__Host-` and Secure over HTTPS) that scripts cannot read; cookie-authenticated writes need a CSRF header and a same-origin fetch; `Authorization: Bearer` keeps working for API clients. Existing browser logins are signed out once.

#### M5. The runner mounts docker.sock; access to it equals root on the host (upstream, by design, verified)
- **Where**: `docker-compose.yml:181`.
- **Existing mitigations**:
  - The runner's API is narrow: a request cannot specify images, mounts, privileged mode, capabilities or networks.
  - It sits on an `internal` network with `cap_drop ALL` and requires a bearer token.
  - Compose refuses to start with an empty token.
- **Note**: `CheckRunnerToken` in `sandbox/types.go:308` does not check the token's length or entropy.
- **What to do**: always generate the token with `openssl rand -hex 32`; use rootless Docker or Podman if you can. On WSL2 this means the Docker VM and the Windows files mounted into it are within the blast radius.
- **Status**: **Partly fixed**. `artex` and `artex-runner` refuse to start with a token under 16 characters (`72d9bc3d`). The runner holding the Docker socket is by design and was not changed.

#### M6. Engine robustness (upstream)
- **Panics are not isolated**: the goroutines of `runTaskRoutine` (`server/engine.go:375`), `startTaskEngine`, compaction and heartbeats have no `recover`. One nil pointer crashes every task; if the panic comes from persisted data, the server enters a crash loop.
- **Database calls have no timeouts**: 734 Query/Exec calls take no context, and neither `statement_timeout` nor `idle_in_transaction_session_timeout` is set. One stuck `FOR UPDATE` or advisory lock can exhaust the 32 connections and stall every task and the API.
- **Data races**: `Task.Goal` and `PlanQuietMode` are not written and read under the same lock (`server/retarget.go:34` versus `engine.go:1364` and `manager.go:1385`).
- **Scheduler full scans**: tables that keep growing are scanned every 5 seconds (`MetGoals`, `NewToolCallsSince`, see `server/scheduler.go:207`), which slows down over long runs.
- **Status**: **Partly fixed**.
  - Panic isolation: **fixed** (`1b4512dd`). A panic in a task goroutine is logged with its stack and fails that task only.
  - Data races: **fixed** (`d8c65302`, `6c8a5657`). The goal and quiet mode are read under a lock.
  - Database timeouts: **partly fixed** (`d836e68d`, `6c8a5657`). Pooled sessions default to `idle_in_transaction_session_timeout=5min` and `lock_timeout=5min` (values set in the DSN take precedence). There is no global `statement_timeout`, since archives, restores and migrations can run long; Query/Exec calls still take no context.
  - Scheduler scans: **partly fixed** (`0919d2ec`). When no trigger can fire, the full tool-call payloads are no longer loaded every 5 seconds; the `MetGoals` scan has no added index.

#### M7. A bridge turn has no idle timeout (fork)
- **Where**: `sub.next(ctx)` in `agent/claude_bridge.go:496`.
- **Problem**: upstream's 3-minute stream idle timeout lives in the HTTP transport, which claude-oauth bypasses. If the CLI hangs without an error, the worker waits until the task deadline, and by default tasks have no deadline (H2).
- **What to do**: in `turn()`, reset an idle timer on every event and abandon the session when it expires.
- **Status**: **Fixed** (`f64df506`, bridge protocol v5). A turn that receives no event for the stream idle timeout (3 minutes; 5 before the first frame) is abandoned and retried. The sidecar forwards keep-alive pings and the CLI's retry notices so long thinking and backoff do not trip it.

#### M8. External core library and prebuilt images are outside the review (trust boundary)
- `go.mod:100`: `replace github.com/Autumn-27/norma => github.com/BaaRai/Norma v0.4.14`. The agent loop, tool dispatch and every LLM request live in this library, which **was not reviewed here**. Its version is pinned in go.sum and checked against sum.golang.org.
- `deploy/compose/ghcr.yml` pulls `ghcr.io/baarai/artex*:0.7.1`:
  - These are **upstream** images, pinned by tag only, not by digest.
  - They do **not contain** the fork's claude-bridge and cannot be audited against the current code.
  - **Do not use** this file; build locally.
- **Status**: **Not changed**. This is a trust boundary, not a code defect: the Norma library is still unreviewed, and the ghcr images are still not to be used.

### Low

| # | Issue | Where | Suggestion | Status |
|---|---|---|---|---|
| L1 | The recording proxy `127.0.0.1:8788` also admits clients without credentials, making it an open proxy into the Docker networks or out through your egress IP (internal services still need their own credentials) (verified) | `traffic/capture.go:369-375`, `docker-compose.yml:146` | Do not publish 8788 when not needed, or require Proxy-Authorization | **Fixed** (`30d8942d`): clients without task credentials are only admitted from inside the panel container; `ARTEX_CAPTURE_PROXY_OPEN=1` restores the old behaviour |
| L2 | No Host header check, and JSON endpoints do not check Content-Type: a malicious web page can send `text/plain` simple POSTs or use DNS rebinding to hammer the local login endpoint and lock you out (it cannot steal the token) | `server/server_mgmt.go:167`, `server/login_limit.go` | Add a Host allowlist and require `application/json` (test in your environment whether all clients are seen as the same IP) | **Fixed** (`ea094a2b`): Host allowlist (`ARTEX_ALLOWED_HOSTS`; other names get `421`), public auth endpoints accept JSON only (otherwise `415`); the Helm chart passes the Ingress host (`56d5c6e4`) |
| L3 | `scripts/dev.sh` makes the backend listen on all interfaces, `next dev` defaults to `0.0.0.0`, `allowedDevOrigins: ["*.*.*.*"]` (verified) | `scripts/dev.sh:18`, `web/next.config.mjs:17` | Do not use scripts/dev.sh; if you do, change it to 127.0.0.1 | **Fixed** (`3c35b592`): dev servers listen on `127.0.0.1` only, and `allowedDevOrigins` no longer accepts any IP |
| L4 | The MITM CA is valid for 3 years, shared by all tasks, and its EKU also includes code signing, S/MIME and time stamping (verified) | `traffic/ca.go:113-149` | **Never** import `mitmproxy-ca-cert.pem` into a system or browser trust store | **Partly fixed** (`8eeecda9`): a newly generated CA is limited to server authentication; an existing CA is kept (delete `data/traffic/_ca` to regenerate it); validity and sharing are unchanged |
| L5 | Exported Markdown reports insert attacker-influenced text (titles, summaries) as is, which can inject content or leak reading activity in viewers that render HTML or remote images, such as Typora or Obsidian | `report/report.go:150,204` | Escape single-line fields or wrap them in inline code | **Partly fixed** (`ec7e9801`): single-line fields such as titles, finding names, goals and notes are escaped; bodies written as Markdown are still output as is |
| L6 | CSV formula escaping is incomplete (misses a leading `\n` and full-width `＝＋`) | `report/findings.go:217-226` | Normalize with NFKC before checking | **Fixed** (`ec7e9801`): handles a leading newline, formulas after leading whitespace and full-width `＝＋－＠` |
| L7 | The browser extension holds a full admin token with the `debugger` and `<all_urls>` permissions; `serverUrl` allows plain http | `extension/manifest.json`, `popup.js:17` | Point it only at a local server; ideally use a dedicated upload-only token | **Fixed** (`8a492252`; round 3 `0b6cdd8b`, `a74b6784`): scoped, revocable API tokens (`traffic:ingest` for the extension, `read`, `mcp` for artex-mcp-server), stored as hashes |
| L8 | Containers created by the runner have no log size limit, and workspaces have no disk quota; a full Docker Desktop disk takes the whole stack down | `sandbox/docker.go:1513,1612` | Set `LogConfig` max-size and a quota for `data/tasks` | **Partly fixed** (`a16432d1`): logs rotate (10 MB × 3) when the daemon uses the `json-file` or `local` driver; workspaces still have no disk quota |
| L9 | Approval and intercept rules are regex tripwires that a script, `python -c` or base64 can bypass (the documentation says so) | `guard/guard.go:204-316` | Do not rely on them to prevent destructive actions; real scope control is the egress proxy | **Not changed**: by design; network scope is enforced by the egress proxy |
| L10 | The sensitive environment variable filter is a denylist, so names such as `DATABASE_URL` and `*_APIKEY` slip through (no actual leak today) | `sandbox/validate.go:108` | Switch to an allowlist | **Fixed** (`082c25db`; round 3 `c8803d48`): the panel-to-worker environment is an allowlist, with the denylist kept as a second layer |
| L11 | Captured traffic headers (Cookie, Authorization) are stored in plaintext in SQLite; the data directory is mode 0700 | `traffic/traffic.go:72-80` | Put the WSL data directory on an encrypted volume | **Partly fixed** (round 3 `9e22bc97`): request and response headers are encrypted at rest (AES-256-GCM, key sealed with the panel key) and credential header values are kept out of the search index; bodies, URLs and exports stay in clear |
| L12 | `.env.example` defaults to `POSTGRES_PASSWORD=change-me-please` (verified) | `.env.example:18` | Use a random value | **Fixed** (`dacd1d72`): `.env.example` leaves it empty, and Compose refuses to start until you set one |
| L13 | `scripts/install.sh:151` runs `curl get.docker.com \| sh` (after an interactive prompt); `scripts/update.sh` runs a plain `git pull` without signature checks (verified) | | Install Docker yourself; read the diff before updating | **Not changed**: the scripts are unchanged; [Bug bounty setup](../getting-started/bug-bounty-setup.md) says not to use the automatic Docker install and to review the diff before updating |
| L14 | Tool results that are not images (such as base64 screenshots) are serialized to JSON text and sent to the model, wasting a lot of quota while the model cannot see the image (fork) | `agent/claude_bridge_history.go:124-138` | Drop the images or pass them as image content | **Fixed** (`ad3f8be7`): non-text blocks are replaced by a short placeholder |
| L15 | Minor bridge process issues (fork): `cmd.Wait()` races the stderr reader goroutine and can lose the crash reason; event lines have no length cap; `ensure()` holds a lock for up to 30 seconds; `claude` child processes can be orphaned when the process is killed | `agent/claude_bridge_process.go:317-413,676` | Finish reading stderr before Wait; use Setpgid and kill the whole process group | **Fixed** (`6cbc60fa`, `c935374a`): the sidecar runs in its own process group and every kill takes the CLI processes with it; event lines are capped at 64 MiB both ways; the last stderr lines are kept on exit; a slow sidecar start no longer blocks other sessions |
| L16 | Errors while a worker claims work are swallowed: a database outage looks like "no work to do" | `server/engine.go:2131` | Log them | **Fixed** (`50978817`): database errors while claiming work and scheduler state write errors are logged |
| L17 | The Auto agent is bound by default to tools that modify the platform (`create_mcp`, `create_custom_tool` and others) | `server/orchestration.go:1205` | Unbind them if you do not need them | **Fixed** (`f7e3d373`): new installs leave the six persistence tools unbound; existing bindings are kept, bind them in System → Tools if you want them |

### Info / verified safe

- **The fork's token handling**:
  - Stored encrypted with `sealSecret`, never returned by the API (`json:"-"`); the UI shows only the last 4 characters.
  - The token reaches the sidecar as JSON on stdin, **not in argv**, and is set only in the environment of the `claude` child process.
  - The Go side and the sidecar each clean the environment, removing `ANTHROPIC_BASE_URL`, proxy variables and the like, so the token cannot be redirected to another host through the environment.
  - Logs and LLM recordings are redacted.
  - The token never enters the sandbox: the CLI runs as root and the agent as uid 10001, which cannot read its `/proc/<pid>/environ`.
- **Claude Code's built-in tools really are disabled** (verified; `sidecar/claude-bridge/src/session.ts:255-265`):
  - `tools: []`, plus `disallowedTools` naming every built-in tool, and `allowedTools` admitting only `mcp__artex__*`.
  - `permissionMode: "dontAsk"`, `settingSources: []`, `strictMcpConfig: true`.
  - A session closes at once if an unregistered tool name shows up at run time.
  - Every tool call goes back through ARTEX's own sandbox and approval flow.
- **Claude Code CLI's own telemetry**: at review time `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC` was not set, so the CLI sent its usual non-essential traffic to Anthropic (only to Anthropic, never to the fork's author). The sidecar now sets it, along with `DISABLE_TELEMETRY`, `DISABLE_ERROR_REPORTING` and `DISABLE_AUTOUPDATER` (`d372499f`).
- **Telemetry and notifications are optional**: nothing is exported without `OTEL_EXPORTER_OTLP_*`; nothing is sent without a configured channel; the update check must be turned on by hand.
- **Authentication**:
  - Route permissions are deny-by-default, with only 7 public routes.
  - First-time setup needs a 128-bit setup token, compared in constant time and written atomically.
  - JWTs are fixed to HS256 and bound to a server-side session, so they can really be revoked.
  - Passwords use bcrypt, and a failed login for an unknown user still does a dummy comparison against timing side channels.
  - Only the Bearer header is accepted, never cookies, so there is no CSRF issue.
  - CORS does not allow credentials.
- **Binds to 127.0.0.1 by default**: Postgres is not published, and runner-net is an internal network.
- **All SQL is parameterized**; file operations go through `os.Root` and defend against symlinks, hard links and TOCTOU; zip and tar extraction is protected against zip-slip and size-limited.
- **SSRF protection**: the destination is checked when the connection is made (so DNS rebinding does not get around it), and redirects are restricted.
- **Parsing hostile input**: every decompression is capped with `LimitReader`; the wire parsers check bounds; the Python services disable pickle and compare tokens with `hmac.compare_digest`.
- **Sandbox workers**:
  - Process and privileges: uid 10001, read-only root filesystem, `CapDrop ALL`, no-new-privileges, default seccomp, pids/memory/CPU limits, `/tmp` mounted noexec.
  - Network: an internal network per task, no NET_RAW, no UDP, DNS or ICMP out; egress only through the proxy, deny by default, IPs pinned after one resolution.
  - Whatever the scope, loopback, metadata addresses and the Docker networks are unreachable.
  - LLM keys, database credentials and the runner token never enter a worker.

---

## 3. Checklist before the first run

This list has been updated for the hardened defaults. The maintained version is [Bug bounty setup](../getting-started/bug-bounty-setup.md).

1. **Build locally from source only**: `docker compose build artex artex-runner`, then `docker compose --profile build-only build artex-worker artex-egress-proxy`. **Do not** use `deploy/compose/ghcr.yml` or `scripts/dev.sh`, and do not add the bench or egress overlays.
2. **Edit `.env`**:
   - `POSTGRES_PASSWORD`: now empty in `.env.example`, and Compose refuses to start until it is set. Generate it with `openssl rand -hex 24` and paste the value (Compose does not run `$(...)` in `.env`).
   - `ARTEX_RUNNER_TOKEN`: generate it with `openssl rand -hex 32`; `artex` and `artex-runner` refuse to start with a token under 16 characters.
   - Keep `ARTEX_BIND_ADDR=127.0.0.1`
   - Keep `ARTEX_SANDBOX=required` and `ARTEX_LANDLOCK=enforce`
3. **Limit spending**: a fresh `.env.example` already has default `ARTEX_TASK_BUDGET_*` and `ARTEX_INTENT_BUDGET_*` budgets; keep them or adjust them (an old `.env` does not get them automatically). A task's `timeout_seconds` still defaults to 0, so set it on every task; each planner round is bounded by `run_seconds` (1200 s by default), and you can also give the planner a `max_turns`.
4. **Keep Turbo off**: it is now off by default; do not turn it on for program tasks. Turn on `target_gate`, and write the program's out-of-scope assets as **block rules**.
5. **Scope exact domains or small CIDRs only**: ARTEX now refuses prefixes wider than `/8` and those overlapping loopback, metadata or the panel's own networks, but still do not add large RFC1918 ranges. The egress proxy now checks the SNI and `Host` inside tunnels (M2); turning on traffic capture also covers what that check cannot see.
6. **Keep `ARTEX_SHARED_BROWSER` off**; do not import the MITM CA; do not configure OTEL, notifications or chatbridge unless you explicitly want target data sent out.
7. **Harden WSL2**: set `[interop] enabled=false` and `appendWindowsPath=false` in `/etc/wsl.conf`, and add `umask=077` to drvfs mounts; with mirrored networking, confirm that 8787 and 8788 are unreachable from the LAN.
8. **The Claude token** goes only into the profile in the web UI, never into `.env`. The refusal fallback is off by default; leave it off unless you have decided otherwise. The sidecar already sets `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`.
9. **Protect `./keys`** (holding `secret.key` and `jwt.key`) and `./data` (holding captured credentials); if they leak, run `scripts/rotate-secrets.sh`.
10. **When merging upstream or cos7 updates later**: review them first with `git fetch && git log -p HEAD..upstream/main`, paying particular attention to `go.mod`, `Dockerfile*`, `docker-compose*.yml`, `sidecar/`, `scripts/install.sh` and `scripts/update.sh`.

---

## 4. Code fixes

The code changes the review suggested making in the fork (the Turbo default, the panel-side never-list, CSP, panic isolation and database timeouts, the bridge idle timeout, recording proxy authentication, the Host allowlist, the MITM CA's EKU and others) have been made on the `security-hardening` branch. The items left unchanged, and why, are in the status of each finding in section 2. For the full list, the commits, and the behaviour changes you may notice when upgrading, see [Security hardening changes](hardening-changes.md).

## 5. Not covered or still to verify

- The external Norma library (the agent's main loop) was reviewed separately afterwards: see the [Norma review](norma-review-2026-12.md).
- Later verified: the full Go suite, `-race`, the root isolation tests and govulncheck pass in CI, and a local deployment was smoke-tested (startup isolation self-test, setup and login, Host and Content-Type guards, CSP, the recording proxy refusing outside clients, password reset). Known vulnerabilities in `next 16.4.6` and `react-markdown 10.1.0` were not checked one by one.
- `traffic/` re-checking tunnels: verified in round 2 that it did not, and fixed (see M2).
- Not verified whether, behind Docker port forwarding, all clients appear as the same IP for L2.
- The Kubernetes backend, cross-task data access and dependency advisories were reviewed afterwards: see the [supplementary review](supplementary-review-2026-12.md).
