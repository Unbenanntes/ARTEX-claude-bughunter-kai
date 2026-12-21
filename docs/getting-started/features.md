# Features

This page lists what ARTEX does beyond the core planner/worker loop: evidence capture, the
controls that keep autonomy in check, asset coverage, the platform features, and how to spread
workers across several LLM providers. For the loop itself, see [How it works](how-it-works.md).

> [!NOTE]
> **This fork**
> Everything on this page applies to this fork. In addition, the fork adds a **`claude-oauth`**
> LLM format that runs the planner, workers, main agent and chat on a Claude subscription through a
> Node.js sidecar instead of a pay-per-token API key. See the
> [Claude subscription bridge](../claude-oauth/index.md).

| Tasks | Findings |
| :---: | :---: |
| ![Tasks](../assets/screenshots/tasks.png) | ![Findings](../assets/screenshots/findings.png) |

## Evidence, not chat logs

- **Recording MITM proxy** (`:8788`) with a generated CA: every Bash/HTTP tool call is traced, and
  request/response evidence can be bound to a finding. In sandbox mode a worker's proxied HTTP(S)
  traffic is recorded too: the task's egress proxy checks each request against the task scope, then
  hands it to the recording proxy ([container sandbox](../security/sandbox.md#traffic-capture-of-worker-commands)).
- **Browser extension** (`extension/`) for authenticated targets: log in once (captcha, email OTP,
  2FA included), capture the session, and the requests/responses land in the same traffic store.
  To use it:
  - Load the unpacked extension from `extension/` (Chrome/Edge: Developer Mode → Load unpacked);
  - In ARTEX, create an API token with the `traffic:ingest` scope (**System settings → API
    tokens**). It can only upload captured traffic, not read anything or act as the operator;
  - In the popup, set your ARTEX URL and that ingest token, then press **Start capture** on the tab
    you are browsing;
  - Use the site normally; text requests/responses are batched to `POST /api/traffic/ingest`
    (authenticated with the ingest token). Binary bodies (images, fonts) are skipped, bodies are truncated at 256 KiB,
    batches are capped at 50 entries;
  - Press **Stop** when done. Everything stays in your local traffic store.
- **Opt-in shared browser with live view and take-over** (Function → Browser): disabled by default
  (each agent run launches its own private headless browser). Opt in with `-shared-browser` or
  `ARTEX_SHARED_BROWSER=true` to view the browser live and intervene on CAPTCHAs, email/SMS codes, 2FA,
  or logins. No anti-bot stealth flags (`AutomationControlled` or `HeadlessChrome` user-agent rewriting)
  are applied: when a human verification challenge appears, acting tools are refused and the agent hands
  off via `ask_operator`; press **Take over**, complete it in the view, and **Hand back** so the agent
  continues in the same tab (an idle operator lock or `ask_operator` hold expires automatically after
  `-shared-browser-lock-timeout` / `ARTEX_SHARED_BROWSER_LOCK_TIMEOUT`, default `15m`). By default the
  shared browser runs headless.

  **Where Chromium runs.** With `ARTEX_SANDBOX=required` (the default) the shared browser does not run
  in the panel: `artex-runner` starts it in a throwaway container per task (`artex-browser-<id>`, image
  `ARTEX_BROWSER_IMAGE`, default `artex-browser:local`, built with
  `docker compose --profile browser build artex-browser`), attached only to the task's network. Every
  request of every page, subresources, `fetch`/XHR and WebSockets included, goes through the task's
  egress proxy, so scope, never-list, block rules, the egress audit log and traffic capture apply as
  they do to the worker. Chromium's own sandbox is on there (see
  [the sandbox guide](../security/sandbox.md#shared-browser-container)). The live view, take-over,
  leases and the per-run CDP token work as before; the browser starts when an agent run of a task uses
  a browser tool (the **Start browser** button and `POST /api/browser/start` need a `task_id` in this
  mode), its profile lives in the container and goes with it (pausing the task removes it), and a
  standalone chat gets no shared browser. Headed mode is not available in this mode. With
  `ARTEX_SANDBOX=off` Chromium runs in the panel as before, and the panel logs a warning banner at
  start.

  To let an operator complete an interactive login that needs a real
  browser window (MFA, SSO, WebAuthn, anti-automation widgets) in sandbox-off mode, start ARTEX with
  `-shared-browser-headed` or `ARTEX_BROWSER_HEADED=true` and provide a `DISPLAY` on the server host
  (an X socket mount, or an Xvfb + VNC/noVNC sidecar). Headed mode fails at start if `DISPLAY` is
  empty instead of falling back to headless. The native window is outside ARTEX's take-over hold:
  input in that window does not renew the hold, and Hand back does not close the window. Use the web
  Take over control when the agent must stay paused during native interaction. Profiles are
  isolated per task or chat session under `<data>/browser-profiles/<scope>`, CDP is isolated over
  `--remote-debugging-pipe` (Unix) behind a per-run token-authenticated server proxy so agent `Bash`
  cannot drive Chromium directly, and traffic capture trusts only ARTEX's recording CA SPKI pin rather
  than disabling certificate verification.

  **Residual risk:** because Playwright MCP runs under the same executor UID as agent `Bash`, the per-run token in
  Playwright MCP's `--cdp-endpoint` argv is readable by same-UID agent processes while the run is
  active; the token is revoked immediately when the run ends, Chromium binds no TCP port on Unix,
  and the server CDP proxy enforces the operator hold and active lease on every HTTP request and
  WebSocket message so operator take-over cannot be bypassed.

  **Known limitation (sandbox-off mode only):** with `ARTEX_SANDBOX=off` the shared browser, like
  Playwright MCP and `playwright-cli`, runs Chromium in the panel with `--no-sandbox`. The image has no
  setuid sandbox helper (setuid bits are stripped and the panel runs with `no-new-privileges`), and
  Docker's default seccomp profile gives the executor no user namespaces. A renderer exploit is
  therefore contained only by the panel container and the executor uid, which can read every task's
  transcripts and workspaces and reach the panel's networks, and only navigations are checked against
  the task scope: open only pages you are prepared to expose to that, and keep the image current with
  Chromium security releases. In required mode none of this applies (see above).
- **Verified findings**: findings carry a POE level, a verification status and a note; a finding is
  `verified` only when a bound proof/response and verbatim evidence quotes support it. Gzip/deflate
  bodies are decoded before the quote check. The findings table supports bulk status updates, and
  the report and export show each finding's proof strength next to its status.
- **Traffic replay**: open a captured exchange and replay the recorded request (method, URL,
  headers and stored body) from the traffic detail; replay stays disabled while only the body
  preview is loaded.
- **Vulnerability retest loop**: a dedicated `retester` agent re-runs a finding with optional fixed
  version/conditions, records `Still reproducible / Fixed / Cannot confirm`, and can move the
  finding to `Fixed` automatically. Original evidence and reports are preserved.
- **Reports and exports**: findings, evidence and task archives, with traffic snapshots kept
  encrypted at rest.

For more on traffic, see the [traffic capture](../traffic/har.md) pages and
[vulnerability traffic evidence](../guides/vulnerability-traffic-evidence.md).

![Traffic recording](../assets/screenshots/traffic.png)

## Control without slowing down

- **Interception gate**: every tool call can require human approval, with rules by `string`,
  `regex` or **argv prefix**. An argv rule is a JSON array of 1 to 8 tokens (Bash only, for
  example `["git","push"]`); it matches only a single simple command whose parsed prefix equals
  the pattern exactly. Pipes, lists, redirections, prefix assignments, subshells, background jobs,
  wrapper programs and command/parameter substitutions do not match; flags are ignored by
  construction (`["git","push"]` covers `git push --force`, but `git -C /repo push` matches
  nothing). Each approval records who decided: `human`, `rule`, `model`, `system` or `turbo`.
- **Scope and target gate**: scope rows define the coverage denominator; assets outside the
  declared scope are not explored. The target gate (on by default for a task with a linked company
  or asset rules, off otherwise; set at creation or from the task overview) can refuse declared
  targets that were not approved. It governs the targets a tool call declares, not a sandboxed
  worker's sockets, which the sandbox egress list decides. Each flip is recorded in the task's
  activity history with the operator, the client address, and the previous and new setting.
- **Turbo mode**: a per-task switch, off by default, set at creation or from the task overview.
  While it is on, the approval requests of that task (target approvals and interception approvals)
  are accepted automatically instead of waiting for an operator. Each one goes through the decision
  an operator's click takes and is recorded with `decided_by: turbo`; a target approval pins the
  addresses for the task, as a click does, and creates no rule and no exemption. Turbo is not the
  target gate switch: the gate stays on, a target or a call that a block or deny rule refuses stays
  refused, and sandbox egress, platform exemptions and every other network control are unchanged.
  Turbo approves a Task Scope entry only when it falls inside the scope the operator approved: a
  subdomain of an approved domain, an address or range inside an approved range, a company the
  operator granted. Anything else the agent asks for waits for an operator, because the agent reads
  content the target controls and must not widen the engagement's scope on its own.
  Two kinds of request still wait for an operator: the approval of a command that a deny rule
  matches or may match (the ask stands for the deny rule, or outranks it), and the built-in
  approvals of persistent changes (custom tools, MCP servers, skills).
  Switching Turbo off stops further automatic decisions; the recorded ones and their pins stay
  until revoked. Each switch is recorded in the task's activity history like a gate flip.
- **Budgets**: `ARTEX_TASK_BUDGET_TOKENS` / `ARTEX_TASK_BUDGET_TURNS` cap a whole task (planner and
  workers); `ARTEX_INTENT_BUDGET_TOKENS` / `ARTEX_INTENT_BUDGET_TURNS` cap one worker run. Near the
  limit the task enters a forced wrap-up; a worker is not started when the remaining budget cannot
  cover it. A normal planner round is only started when the remaining budget covers the planner
  estimate and the next worker; past the task budget plus the reserve the final goal judgment is
  skipped, so an over-budget task cannot spend more. Spend already in `llm_usage` is restored
  after a restart. A task that is already inside
  the wrap-up reserve only has that reserve left, so the revived run wraps up instead of starting
  another worker. The per-worker cost estimate starts again from the defaults (50,000 tokens and
  10 turns) until a worker finishes in this process. Details: [run budgets](../operations/configuration.md#run-budgets).
- **Noise governor**: `ARTEX_NOISE_PROFILE=quiet|balanced|aggressive` paces requests ARTEX sends to
  targets (per-host rate, burst, in-flight limit, jitter, backoff on 429/503, short GET caching).
  With a profile set, agents also receive low-and-slow flags for the installed scanners. Details:
  [noise profile](../operations/configuration.md#noise-profile).
- **Untrusted-output boundary (on by default)**: tool results are framed between nonce-tagged
  markers so the model treats them as data, not instructions. Disable with
  `ARTEX_UNTRUSTED_BOUNDARY=0`.

| Human-in-the-loop chat | Interception approvals |
| :---: | :---: |
| ![Chat](../assets/screenshots/chat.png) | ![Interception](../assets/screenshots/intercept.png) |

## Assets and coverage

- **Coverage ledger and force-directed coverage graph**: in-scope assets are highlighted as tested
  or untested, with linked intents, facts and findings per node.
- **Company-scoped asset graph**: shared across tasks, deduplicated by the program, with
  domain → subdomain → service → endpoint containment.
- **ScopeSentry sync**: pull asset data from a
  [ScopeSentry](https://github.com/Autumn-27/ScopeSentry) instance by project or task, merged by
  company scope into the asset graph for agents to explore. To sync:
  - On the **Asset Sync** page, enter the ScopeSentry address and API key;
  - Choose the targets and asset types by **project** or **task** (domains / subdomains / IPs /
    ports / sites / endpoints…);
  - Import: rows are merged by company asset scope and become part of the asset graph.
- **Task categories, templates, relations and archives** for repeatable engagements.

![Assets](../assets/screenshots/assets.png)

## Platform

- **LLM profiles with failover**: Anthropic, OpenAI, OpenAI-compatible relays, Bedrock gateways
  and keyless Ollama; multiple profiles per task with automatic failover. This fork adds
  `claude-oauth` profiles; while a subscription window is on hold, tasks pause and resume instead
  of failing over to paid API profiles ([details](../claude-oauth/index.md#quota-exhaustion-holds-and-automatic-resume)).
- **Token accounting**: per-task and per-session usage, cache reads/writes, and an LLM record view
  for every call.
- **MCP servers, skills, memory and a workspace**: extend the agent with remote tools and reusable
  prompt/playbook material. For remote MCP you can choose `http` (Streamable HTTP) or `sse`
  (legacy SSE) in system settings. Legacy SSE servers usually establish the event stream with
  `GET /sse` and receive JSON-RPC over `/message?sessionId=...`; configure the URL as `/sse` and
  send `Authorization: Bearer <token>`.
- **Optional Ghidra static analysis**: a self-hosted sidecar gives the agent `ghidra_*` tools to
  decompile functions, extract strings and rank attack surface in native binaries; see
  [Ghidra](../guides/ghidra.md).
- **Web search**: the agent's search tool uses Brave, Tavily or the opt-in Keenable backend,
  configured in **System → Settings** with the key encrypted at rest; search can also egress
  through its own proxy.
- **Single binary**: the Next.js UI is embedded with `go:embed`; PostgreSQL is the only external
  dependency.

| LLM configuration | Agent management |
| :---: | :---: |
| ![LLM](../assets/screenshots/llm.png) | ![Agent](../assets/screenshots/agents.png) |

![Backend logs](../assets/screenshots/logs.png)

## Multi-provider workers

In **System → LLM**, configure the profiles you want to use. In **System → Settings**,
set the concurrent worker count to at least **2** before starting a task (the count
applies to subsequently started tasks). In **System → Agents → Worker**, leave the
model set to follow the task; a fixed Worker model takes precedence over rotation.

When creating a task, select both profiles in **LLM config chain**, arrange their
order, and enable **Enable multi-LLM worker rotation**. For an existing task, open
its LLM config control, change the switch or profile order, and save.

Rotation assigns successive worker intents A, B, A, B, regardless of completion
order. Separate intents can run concurrently on different providers; each intent
keeps its selected provider unless it fails over. Planner and other unbound roles
continue using the task's current profile. Turning rotation off restores ordered
task-level failover. An excluded provider is skipped, so an intent pinned to an
exhausted profile falls back to the task's current profile instead of retrying it;
rotation keeps cycling the whole list and does not rebalance around a dead provider.
Saving the chain resets their failure state. Changes do not interrupt in-flight
calls. The rotation cursor starts again after a server restart and saving the chain
does not reset it; the profile order and switch remain persisted.

The task creation and `PUT /api/tasks/{id}/llm` APIs accept `llm_rotate: true` alongside
the ordered `llm_profile_ids`. Omitting `llm_rotate` on an update preserves its value.

> [!TIP]
> **Subscription windows**
> With `claude-oauth`, parallel workers draw on the same subscription window. A common setup is a
> second `claude-oauth` profile with the same token set to `sonnet`, bound to workers, so the planner
> keeps `opus`. See [Profile pinning and runtime defaults](../claude-oauth/index.md#4-profile-pinning-and-runtime-defaults).
