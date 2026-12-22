# Security hardening changes

This fork carries a set of hardening changes on top of upstream [ARTEX](https://github.com/BaaRai/ARTEX) and the
claude-oauth bridge from [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter). They come from the [December 2026 security review](security-review-2026-12.md)
and were made on the `security-hardening` branch. This page lists what changed,
why, and what an operator has to do differently. Most changes need nothing from
you; the ones that can change behaviour on an existing install are listed first.

## Check these when you upgrade

| Change | What you may notice | What to do |
|---|---|---|
| Turbo auto-approval is opt-in again, for tasks **and** chat conversations | Approval requests wait for you instead of being accepted automatically | Turn Turbo on per task or conversation when you want it |
| Host header allowlist | Opening the console by a domain name answers `421 Misdirected Request` | Set `ARTEX_ALLOWED_HOSTS` to that domain (the Helm chart passes `ingress.host` for you). `localhost`, IP literals and single-label names always work |
| Public auth endpoints accept JSON only | A script that logs in with another `Content-Type` gets `415` | Send `Content-Type: application/json` |
| Recording proxy refuses unauthenticated remote clients | A browser on the host using `127.0.0.1:8788` as its proxy is refused | Set `ARTEX_CAPTURE_PROXY_OPEN=1` if you rely on that |
| Runner token minimum length | `artex` / `artex-runner` refuse to start with a token under 16 characters | Use `openssl rand -hex 32` |
| Scope prefixes | Adding `0.0.0.0/0`, a prefix wider than `/8` (IPv4) or `/16` (IPv6), or one that overlaps loopback, link-local, metadata or the panel's own networks answers `400` | Scope the exact hosts or ranges you are allowed to test |
| Tunnel name check | A tunnel whose TLS SNI or HTTP `Host` names a host outside the scope is closed (`deny_sni_mismatch` / `deny_host_mismatch` in the egress audit) | Add the name to scope if it really is in scope |
| Bridge protocol v5 | An old sidecar build is refused at start | Rebuild the image (`docker compose build artex`) |
| Refusal fallback off | A turn refused by Claude's safeguards fails instead of moving to `claude-opus-5`, and is not retried | Set `ARTEX_CLAUDE_REFUSAL_FALLBACK=1` to restore the old behaviour |
| Run budgets in `.env.example` | A fresh `.env` caps each task at 2000 LLM calls / 150M tokens and each worker run at 150 calls / 15M tokens | Raise or clear them for long engagements; existing `.env` files are unchanged |
| Stricter CSP | A production build with `NEXT_PUBLIC_SSE_BASE` on another origin can no longer connect | Serve the event stream from the console origin |

## Scope and approvals

- **Turbo is off by default** (`41fdc58b`, `e9579aea`). Upstream commit `782f13fd`
  turned task Turbo on for an omitted `turbo`, and chat conversations defaulted to
  on since #1608. Turbo accepts approval requests automatically and, combined with
  suffix matching of approved domains, could approve excluded subdomains of an
  approved program without a prompt. Omitted, null or false now mean off for
  `POST /api/tasks`, `spawn_task` and `POST /api/conversations`, and the UI
  defaults match.
- **Panel-side tools get a hard never-list** (`75a5d5c7`). WebFetch, HTTP custom
  tools, wire tools, target fingerprinting, target health, the recording proxy's
  pinned leg and shared-browser navigation run in the panel process. Their egress
  policy had no never-list, so an approved scope CIDR covering loopback, metadata
  or the Docker networks opened them. They now refuse loopback, `0.0.0.0/8`,
  link-local and metadata addresses, NAT64 / 6to4 / Teredo forms and the panel's
  own interface networks, whatever the scope says.
- **Dangerous scope prefixes are refused** (`98bd217e`). The task and company
  scope endpoints answer `400` for prefixes wider than `/8` (IPv4) or `/16` (IPv6)
  and for anything that overlaps the never-list.
- **Tunnel name check** (`800749b2`). After the egress proxy allows a `CONNECT` or
  SOCKS5 target it reads the client's first bytes: the TLS ClientHello SNI or the
  HTTP/1 `Host`. A name that is neither the target nor in scope closes the tunnel,
  so an in-scope host on a shared CDN address cannot be used to reach an
  out-of-scope site. Limits: the `Host` header inside TLS, later requests on a
  kept-alive plaintext tunnel and h2c prior-knowledge are not checked. See
  [Sandbox](sandbox.md).

## Console and network exposure

- **Content Security Policy** (`ea094a2b`). Every response now carries
  `default-src 'self'; script-src 'self'; connect-src 'self'; object-src 'none';
  base-uri 'none'; form-action 'self'` plus the existing image and frame rules.
  Console pages allow exactly their own inline scripts by SHA-256, so there is no
  `'unsafe-inline'` for scripts. The session token lives in `localStorage`; the
  policy stops an injected script from loading code or sending the token to
  another origin with `fetch`.
- **Host allowlist** (`ea094a2b`, `56d5c6e4`). Requests whose `Host` is not
  `localhost`, `*.localhost`, an IP literal, a single-label name or listed in
  `ARTEX_ALLOWED_HOSTS` get `421`. This blocks DNS-rebinding pages.
- **JSON-only public auth endpoints** (`ea094a2b`). `init`, `login` and
  `change-password` (and `logout` when it has a body) require
  `application/json`, so a cross-site `text/plain` form post cannot reach them
  without a CORS preflight. This stops a malicious page from locking you out
  through the login rate limiter.
- **Recording proxy** (`30d8942d`). Clients without task credentials are only
  admitted from inside the panel container. Other containers and the Docker host
  are refused unless `ARTEX_CAPTURE_PROXY_OPEN=1`.
- **Dev servers bind to loopback** (`3c35b592`). `scripts/dev.sh` and `npm run dev` listen
  on `127.0.0.1`, and `allowedDevOrigins` no longer accepts any IP.
- **Browser extension** (`8a492252`). Refuses to send the operator token to a
  plain `http://` server that is not loopback.

## Credentials and data

- **Runner token minimum** (`72d9bc3d`): at least 16 characters.
- **Worker environment filter** (`082c25db`): `DATABASE_URL`, `*_DSN`,
  `*APIKEY*`, `*SECRET*`, `*PASSWORD*`, `*_PASS`, `*CREDENTIAL*`, `ANTHROPIC_*` and
  `OPENAI_*` are dropped from the panel environment passed to workers, in addition
  to the existing `ARTEX_*`, `*_KEY`, `*_TOKEN` and `PG*` rules.
- **MITM CA** (`8eeecda9`): a newly generated CA is limited to server
  authentication (it used to include code signing, e-mail protection and time
  stamping). An existing CA is kept; delete `data/traffic/_ca` to regenerate it.
  Never import it into a system or browser trust store.
- **Reports** (`ec7e9801`): single-line fields (titles, finding names, goals,
  notes) are escaped in Markdown exports, so text planted by a target cannot
  inject HTML, images or links into a viewer. The CSV export also neutralises
  formulas after leading whitespace or a newline and full-width `＝＋－＠`.
- **No placeholder Postgres password** (`dacd1d72`): `.env.example` leaves
  `POSTGRES_PASSWORD` empty, and Compose refuses to start until you set one.
- **Container logs** (`a16432d1`): containers the runner creates rotate their
  logs (10 MB × 3) when the daemon uses the `json-file` or `local` driver.

## Claude subscription bridge

- **Refusal fallback is opt-in** (`d2c87ecc`, `6c8a5657`). With
  `ARTEX_CLAUDE_REFUSAL_FALLBACK` unset, a refused turn is returned as an error
  and neither the task router's retry nor the worker's `model_error` rerun
  reissues it, so a refusal is not repeated on the same account. See
  [the bridge guide](../claude-oauth/index.md).
- **Stalled turns time out** (`f64df506`). A turn that receives no event for the
  stream idle timeout (3 minutes; 5 before the first frame) is abandoned and
  retried, instead of blocking a worker until the task ends. The sidecar now
  forwards keep-alive pings and the CLI's retry notices so long thinking and
  backoff do not trip it. This is protocol version 5.
- **CLI non-essential traffic off** (`d372499f`). The sidecar sets
  `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `DISABLE_TELEMETRY`,
  `DISABLE_ERROR_REPORTING` and `DISABLE_AUTOUPDATER`.
- **Process lifecycle** (`6cbc60fa`, `c935374a`). The sidecar runs in its own
  process group and every kill takes the CLI processes with it; event lines are
  capped at 64 MiB both ways; the sidecar's last stderr lines are kept when it
  exits; a slow sidecar start no longer blocks every other session.
- **Image tool results** (`ad3f8be7`). Non-text blocks (such as base64
  screenshots) are replaced by a short placeholder instead of being sent to the
  model as JSON text.
- **Output cap** (`d673844e`). Changing `max_output_tokens` rebuilds the session
  instead of silently keeping the first value.

## Engine robustness

- **Panic isolation** (`1b4512dd`). A panic in a task goroutine is logged with its
  stack and fails that task only, instead of crashing the server and every
  running task.
- **Data races** (`d8c65302`). Mid-run edits of a task's goal and quiet mode are
  read under a lock.
- **Errors surfaced** (`50978817`). Database errors while claiming work, and
  scheduler state write errors, are logged instead of looking like an empty
  queue; a corrupt scheduler state no longer re-fires every met goal.
- **Database timeouts** (`d836e68d`, `6c8a5657`). Pooled sessions get
  `idle_in_transaction_session_timeout=5min` and `lock_timeout=5min` unless the DSN
  sets them; migrations and archive transactions wait without a bound, as they
  are meant to.
- **Planner round timeout** (`cecddd12`). The planner agent's `run_seconds`
  (1200 s by default) now bounds each planner round, like the worker's.
- **Scheduler cost** (`0919d2ec`). Tool-call payloads are no longer loaded every
  five seconds when no trigger can fire.

## Round 2

A second pass followed the [Norma review](norma-review-2026-12.md) and the review's open items.

### Check these when you upgrade (round 2)

| Change | What you may notice | What to do |
|---|---|---|
| Repository layout | Dockerfiles are in `docker/`, Compose overlays in `deploy/compose/`, operator scripts in `scripts/` | Use `scripts/update.sh`, `-f deploy/compose/desktop.yml` and so on; see [Fork vs. upstream](../reference/fork-vs-upstream.md#repository-layout) |
| Default task deadline | A task created without a timeout gets `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS` (4 h in `.env.example`) | Enter a longer timeout, or 0 or less in the form for no deadline |
| Persistence tools unbound | On a new install the Auto agent cannot create skills, custom tools or MCP servers | Bind them in System → Tools if you want that |
| Inner tunnel check | With capture on, a request inside a worker's tunnel to a host outside the scope gets `403` (`deny_inner_host_mismatch` in the panel log); worker tunnels are no longer passed through unrecorded | Add the host to scope if it is in scope |
| Offered-tools gate | A call to a tool the model was not offered in that turn is refused | Nothing; this is how wrap-up and skill-gated tools were meant to work |
| Ambiguous tool input | A tool call whose JSON repeats a key, or repeats it in another case, is refused | Nothing |

### Changes

- **Recording proxy checks every request inside a tunnel** (`e200db26`). With capture on, the
  recording proxy forwarded every request inside an intercepted tunnel over the connection to the
  CONNECT target, whatever its `Host` or `:authority`, and dialled an absolute `http://` URL sent
  inside TLS directly from the panel, which let a sandboxed worker reach the panel's loopback.
  A worker could also force a host into unrecorded passthrough. Requests of policy-routed
  connections are now checked against the task's scope, absolute-form requests go through the
  egress leg, and worker tunnels are always intercepted.
- **Default task deadline** (`0967ba6d`): `ARTEX_DEFAULT_TASK_TIMEOUT_SECONDS` applies to tasks
  created without a timeout through the API, the form and `spawn_task`. Operators can ask for no
  deadline; agents cannot.
- **Persistence tools unbound by default** (`f7e3d373`): `create_skill`, `create_custom_tool`,
  `create_mcp` and their `update_*` versions are no longer bound to the Auto agent on new installs.
- **Panel gateways on the never-list** (`6fa1f110`): the panel's default gateways, the Docker host
  (`host.docker.internal`, `gateway.docker.internal`, `host.containers.internal`) and `172.17.0.1`.
- **Norma mitigations in ARTEX** (`499961a5`, `d34ee519`, `cfdc5970`, `20b0d03d`, `941cc64c`):
  calls to tools the model was not offered are refused (wrap-up and deferred tools); the approval
  risk score decodes input like the tools do, and ambiguous keys are refused; WebFetch never
  retries without its proxy; the quota 429 body read is capped at 1 MiB; `ARTEX_RUNNER_TOKEN` and
  `ARTEX_GHIDRA_API_KEY` are scrubbed from the environment; web search runs behind ARTEX's panic
  guard. See the [Norma review](norma-review-2026-12.md#what-artex-can-do-now) for what still needs
  a Norma change.
- **Repository root tidied** (`701318f4`): see [Repository layout](../reference/fork-vs-upstream.md#repository-layout).

### Verified end to end

Round 2 was deployed from this checkout with Docker Compose and run against an isolated OWASP
Juice Shop on a Claude subscription profile (Sonnet), with Turbo off, a 20-minute deadline and
small budgets. The task finished in about seven minutes with three proven SQL injection findings
and an exposed `/ftp` directory, each bound to captured traffic. Every request the agent made
went to the one scoped address; probes from inside the worker to another site, the panel, the
cloud metadata address and a tunnel with a mismatched `Host` were refused by the egress proxy.
The startup isolation self-test, the setup and login flow, the Host and Content-Type guards, the
CSP, the recording proxy refusing outside clients, the scope prefix guard and
`scripts/reset-password.sh` were checked on the same deployment.

## Round 3

A third pass fixed the remaining review items, vendored and patched Norma, and acted on the
[supplementary review](supplementary-review-2026-12.md).

### Check these when you upgrade (round 3)

| Change | What you may notice | What to do |
|---|---|---|
| Console session in an HttpOnly cookie | Every browser is signed out once; `/api/auth/login` no longer returns a token | Log in again. Scripts that used the login token need an API token |
| Scoped API tokens | The browser extension and `artex-mcp-server` should not use a session token any more | Create a `traffic:ingest` token for the extension and an `mcp` token for `artex-mcp-server` in System settings → API tokens |
| Behind an HTTPS reverse proxy | The session cookie is only `Secure` when the proxy is trusted | Set `ARTEX_TRUSTED_PROXIES` |
| Shared browser in its own container | `ARTEX_SHARED_BROWSER` needs the `artex-browser` image and a task | `docker compose --profile browser build`; on hosts without unprivileged user namespaces set `ARTEX_BROWSER_CHROMIUM_SANDBOX=off` |
| Captured headers encrypted | Searching traffic for a token value no longer finds it in credential headers; old rows are re-encrypted in the background | Back up `data/traffic/` together with the database dump and the secret key |
| Local MCP servers | They no longer inherit the server's environment | Put tokens they need in their MCP configuration |
| Cross-task tools | A run inside a task, or a trigger-fired run, can only read its own task and its sources | Use the Auto agent outside a task for cross-task work |

### Changes

- **Console session** (`0b6cdd8b`, `e18ebcad`): HttpOnly, SameSite=Strict cookie (`__Host-` and
  `Secure` over HTTPS); cookie-authenticated writes need the `X-ARTEX-CSRF` header and a same-origin
  fetch; old `localStorage` tokens are removed and revoked on load. Bearer headers keep working for
  API clients.
- **Scoped API tokens** (`0b6cdd8b`, `a74b6784`): `traffic:ingest`, `read` and `mcp`; stored as
  SHA-256, shown once, revocable in the UI; enforced in the permission middleware.
- **Shared browser container** (`2c38ccfb`, `8c7e48b8`, `9f7c1076`): Chromium runs in a per-task
  container from the runner, only on the task network, with its own sandbox on; the panel reaches
  it only through the runner's DevTools relay. See [Sandbox](sandbox.md).
- **Captured headers encrypted at rest** (`9e22bc97`): AES-256-GCM per column and row; credential
  header values are kept out of the search index.
- **Worker environment allowlist** (`c8803d48`).
- **Cross-task boundaries** (`2e656c24`, `ee7bfacf`, `532ae875`, `06b9066b`): intent assets,
  orchestration tools, `list_companies` and `spawn_task` sources are limited to the task's scope
  and sources; Turbo never approves company scope.
- **Kubernetes** (`7838bcd5`, `57d1e47d`): the panel knows the cluster CIDRs; optional
  ResourceQuota.
- **Norma vendored and patched** (`third_party/norma`, `third_party/vt10x`): see
  [Patched in this fork](norma-review-2026-12.md#patched-in-this-fork).
- **Claude bridge** (`066bae3d`): a call to a tool the session does not serve is answered with an
  error instead of ending and rebuilding the session.
- **Flaky tests** (`d395f4ea`, `e4e30996`, `1ba05cb8`).

## Upstream sync, 2026-12-22

Merged [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) `f72dd7bb` (127 commits after `521e0121`).
Upstream's security fixes in this range include one shared list of cloud metadata endpoints for the
proxy, notifications and MCP, the 6to4 form of a metadata address, TLS verification for the global
egress proxy, file-path limits for the browser MCP and wider credential masking in recorded traffic.

### Check these when you upgrade (upstream sync)

| Change | What you may notice | What to do |
|---|---|---|
| The runner mounts `./skills` read-only into workers | Sandboxed commands see your own skills | Keep secrets out of `./skills`. If you maintain your own Compose file, add `./skills:/app/skills:ro` to `artex-runner` |
| TLS of the global egress proxy is verified | An `https://` proxy with a self-signed certificate stops working | Use a trusted certificate, or add `ARTEX_GLOBAL_EGRESS_PROXY_INSECURE_TLS=1` to the `artex` service's environment |
| World model archive is off by default | The JEPA overlay no longer records transitions | Set `ARTEX_JEPA_RECORD=true` to keep them |
| `path_access` requests | The LLM review can approve an extra directory inside a task's worker container; protected roots are always refused | Review grants with `GET /api/tasks/{id}/path-scope` |

### How the merge kept this fork's hardening

- **Console CSP:** `ARTEX_FRAME_ANCESTORS` changes only `frame-ancestors`; the script, connect and
  image rules stay in force. See [Reverse proxy](../operations/reverse-proxy.md#embedding-the-console).
- **Shared browser:** upstream's per-task loopback proxy in the panel is used only without the
  sandbox. With `ARTEX_SANDBOX=required`, the browser stays in the task's own container.
- **Claude subscription profiles** still never fail over to a profile billed per token, including on
  upstream's new configuration reload path.
- **Report headings** apply upstream's length and line-break rules and this fork's Markdown escaping.
- **Asset anchors** (`b5a4138a`): see X7 in the
  [supplementary review](supplementary-review-2026-12.md#cross-task-data-access).

## Not changed

Some findings of the review are design decisions or need larger work:

- `artex-runner` still holds the Docker socket; its API cannot request privileged
  containers, host mounts or images, and it sits on an internal network.
- Approval and intercept rules remain regex tripwires; network scope is enforced
  by the egress proxy, not by them.
- Captured bodies and URLs stay unencrypted in the traffic SQLite database (headers
  are encrypted since round 3); the data directory is `0700`.
- The agent loop library ([BaaRai/Norma](https://github.com/BaaRai/Norma)) was reviewed separately afterwards; see the [Norma review](norma-review-2026-12.md).
