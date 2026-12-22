# ARTEX Sandbox MVP (`deploy/compose/sandbox.yml`)

The sandbox overlay separates the privileged **panel** (`artex`, holding
PostgreSQL credentials, `jwt.key`, `secret.key`, `config.json`, and LLM keys)
from disposable per-task **worker** containers (`artex-worker:local`).

See the [Landlock guide](landlock.md) for the worker filesystem policy and its scope.

## Components

1. **`artex` (panel)**: API, UI, DB-only tools (`report_finding`, `insert_assets`,
   `record_fact`). Never mounts `/var/run/docker.sock` and never executes agent
   commands locally when `ARTEX_SANDBOX=required` (default).
2. **`artex-runner` (`:8789` on internal `runner-net`)**: The **only** service
   mounting an engine socket. The host side comes from `ARTEX_DOCKER_SOCK` (default
   `/var/run/docker.sock`, set automatically for rootless Podman), and it is always
   mounted at `/var/run/docker.sock` inside the runner so that path is the only one
   the runner ever dials. Requires `Authorization: Bearer $ARTEX_RUNNER_TOKEN`
   on every endpoint including `GET /v1/health`. Creates and tracks one worker +
   one egress proxy per task by Docker label (`artex.task=<id>`).
3. **`artex-worker-<id>` (`artex-worker:local`)**: Runs as `10001:10001`,
   `--read-only`, `--cap-drop ALL`, `--security-opt no-new-privileges:true`,
   `--pids-limit 512`, `--memory 2g` by default ([configurable](#worker-memory-limits)), `--cpus 2`, bounded `tmpfs` on `/tmp` and
   `/home/exec`, mounted **only** with `/app/data/tasks/<id>:/workspace:rw` (plus
   the panel's skill directory read-only at `/app/skills` when the runner itself
   mounts it there, as the Compose files do, so sandboxed commands read the skills
   the panel lists instead of the copy baked into the image, plus
   optional operator-allowlisted read-only binds strictly under `/mnt/extra/<subpath>`,
   a root-owned prefix on the read-only rootfs outside `/workspace`, when
   `ARTEX_WORKER_EXTRA_BINDS` and `ARTEX_WORKER_EXTRA_BIND_ROOTS` are configured), and
   attached **only** to the per-task `internal: true` network `artex-task-<id>`.
   Task bridges require Docker Engine 28 or later. The runner requests isolated
   IPv4 and IPv6 gateway modes and inhibits the bridge IPv4 address. A daemon
   rejection or a legacy task bridge with missing isolation stops setup. Before
   upgrading, stop existing tasks and detach their containers, then remove the
   old per-task bridges so the runner can recreate them. Workspaces are separate
   from these networks. [Docker Engine 28 release notes](https://docs.docker.com/engine/release-notes/28/)
4. **`artex-egress-<id>` (`artex-egress-proxy:local`)**: Attached to
   `artex-task-<id>` and `egress-net`. Enforces the task's domain suffix and CIDR
   allowlists (deny by default, blocking RFC1918, loopback, link-local, metadata
   endpoints `169.254.169.254`, `fd00:ec2::254`, `168.63.129.16`, `100.100.100.200`,
   and non-public/special-use IPv6 outside global unicast `2000::/3` unless explicitly in `ARTEX_SCOPE_CIDRS`) on both HTTP/HTTPS CONNECT
   (`:3128`) and SOCKS5 (`:1080`) with DNS pinning (no rebinding window).
   No scope opens loopback, the unspecified addresses, link-local
   (`169.254.0.0/16`, `fe80::/10`), `168.63.129.16`, `100.100.100.200`,
   `fd00:ec2::254`, `fd20:ce::254`, the subnets of `egress-net` (every task's
   proxy is on it), of `capture-net` (the panel is on it) and of the task
   network, the gateway of every bridge network
   (an address of the Docker host), or the NAT64 forms of the denied IPv4
   ranges: the runner reads the networks when it creates the proxy and passes
   the list as `ARTEX_NEVER_CIDRS`. The host's other addresses (LAN, public)
   stay reachable when a scope covers them.
   Panel-side tools that check the task's `EgressPolicy` themselves
   (`WebFetch`, HTTP custom tools, wire tools, target fingerprinting, the
   recording proxy's pinned leg and shared-browser navigation) get the same
   hard deny (`sandbox.PanelNeverPrefixes`): the list above without the Docker
   networks, plus the local-use NAT64 (`64:ff9b:1::/48`), 6to4 (`2002::/16`)
   and Teredo (`2001::/32`) prefixes, and the panel's own interface networks,
   read when the policy is built: a private (RFC 1918, ULA) interface network
   whole, a public or point-to-point (VPN) one by the panel's own address only.
   RFC 1918 addresses outside those networks still need a scope CIDR, as before.
   After the policy allows a `CONNECT` or SOCKS5 target, the proxy reads the
   first bytes the client sends into the tunnel: the SNI of a TLS ClientHello
   or the `Host` (and absolute request target) of a plain HTTP/1 request must
   be the target itself or be allowed by the policy on its own (scope domain or
   CIDR, block rules first, no DNS). Otherwise the tunnel is closed and logged
   as `deny_sni_mismatch` / `deny_host_mismatch`, so an in-scope name on a
   shared CDN address cannot front for an out-of-scope one. A ClientHello or
   request head that cannot be read within 10 seconds and 64 KiB is refused
   (`deny_tunnel_preamble`); other protocols pass, and a server-first protocol
   gets its banner relayed while the proxy waits. Only the first ClientHello or
   request head is read: the `Host` of a request inside TLS, a later request on
   a kept-alive plaintext tunnel, and HTTP/2 prior-knowledge streams are not
   checked here. With traffic capture on, the recording proxy intercepts every
   tunnel of a chained connection (also for a host it would pass through after
   a failed interception, so such a host fails for workers instead of being
   reached unrecorded and unchecked) and checks each request it reads, over
   HTTP/1 and HTTP/2: inside TLS, a `Host` / `:authority` that is neither the
   tunnel target nor allowed by the task policy on its own (the rule above,
   with the task's current scope and block rules) gets `403` and the panel log
   records `deny_inner_host_mismatch`; an allowed one is sent over the tunnel. A
   request the tunnel cannot carry to the host it names (an absolute `http://`
   URL inside TLS, another host or `https://` on a plaintext tunnel) goes on
   its own connection through the direct leg, which checks it. Panel tools
   pinned to the recording proxy get the same checks. Before this, the recording
   proxy forwarded any inner `Host` over the tunnel and dialled an absolute
   `http://` request inside TLS itself, past the direct leg. A tunnel that is
   neither TLS nor HTTP is still relayed unchecked; an HTTP/2 prior-knowledge
   preface in a plaintext tunnel is not relayed at all (it fails with `502`).
   Management overlay ranges `100.64.0.0/10` and `fd7a:115c:a1e0::/48`
   (including mapped/NAT64/6to4 forms) are also denied regardless of scope,
   including by panel tools using `EgressPolicy`. LLM/notification endpoint
   exceptions do not open task egress. On upgrade, replace and verify existing
   task proxies before resuming tasks; a runner restart alone is insufficient.
   See [management-network destinations](../../SECURITY.md#management-network-destinations).
   `ARTEX_TASK_DNS` can pin the proxy's resolver; the worker never resolves
   names. A `deny_rules` list (`exact_domain`, `domain_suffix`, `fuzzy_domain`,
   `exact_ip`, `cidr`) is applied **before** the allowlists and to resolved
   addresses, so a rule denies even when the host is in scope. Exec and stdio
   MCP requests both carry the list to the runner, which hands it to the proxy;
   the panel loads enabled global asset blocks and task-level `action=block`
   rules into every sandbox run; malformed rules or a failed rule read fail
   closed. URL-only and fuzzy-IP rules remain enforced by the target gate
   because they have no safe raw-socket equivalent. Logs one JSON line per connection to
   `/app/data/egress-audit/<id>/egress.jsonl` and stdout.

5. **`artex-browser-<id>` (`artex-browser:local`)**, only with the opt-in shared
   browser (`ARTEX_SHARED_BROWSER`): one throwaway container per task browser
   session, on the task network only. See
   [Shared browser container](#shared-browser-container).

## Running with the sandbox

The runner, worker and proxy are part of `docker-compose.yml` and
`deploy/compose/ghcr.yml`. `scripts/install.sh` and `scripts/update.sh` generate
`ARTEX_RUNNER_TOKEN` and build the three images:

```bash
scripts/install.sh   # first install
scripts/update.sh    # existing checkout
```

Manual, from a source checkout. Put `ARTEX_RUNNER_TOKEN` in `.env` once by pasting what
`openssl rand -hex 32` prints: Compose runs no command it finds in `.env`, and the panel
and the runner refuse to start with a token that holds `$(` or `${`. Then build and start:

```bash
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

From the published images:

```bash
docker compose --project-directory . -f deploy/compose/ghcr.yml --profile build-only pull
docker compose --project-directory . -f deploy/compose/ghcr.yml up -d
```

`deploy/compose/sandbox.yml` is kept as a compatibility overlay; it is no longer
required.

## Breaking change: `ARTEX_SANDBOX=required` by default

Starting with this release, `ARTEX_SANDBOX` defaults to **`required`**. If
`artex-runner` is unavailable, ARTEX refuses to start new tasks and pauses
running tasks rather than falling back to local execution on the panel.

To opt out explicitly in development (degraded mode — logs a prominent startup
warning banner and records `sandbox=off` in every task event log):

```bash
ARTEX_SANDBOX=off
```

### Tool availability in required mode

Task commands use the tools installed in the worker image. The stock worker
includes Bash, curl, DNS utilities, Git, jq, Nmap, and Python. The panel and
worker have separate package lists in [the panel Dockerfile](../../docker/Dockerfile) and
[the worker Dockerfile](../../docker/Dockerfile.worker). The task egress policy also
applies to any runtime dependency downloads initiated inside the worker.

### Android emulator (optional KVM)

The worker has no `/dev/kvm`, so an Android emulator inside it runs in TCG (software): it works, but slowly. With `ARTEX_WORKER_KVM=on` the runner passes `/dev/kvm` into the worker and adds `ARTEX_WORKER_KVM_GID` as a supplementary group (the device is `root:kvm 0660` on the host and the worker runs as uid 10001). The host must expose the device and the worker image must carry the emulator. Off by default: `/dev/kvm` lets the agent create virtual machines, which widens the sandbox.

### Android ADB endpoint (worker and REA MCP)

A task reaches an external Android device only through a runner-configured ADB
server endpoint; the worker has no direct route and no host subnet enters
`task_scope`. Set two runner variables:

- `ARTEX_ADB_ENDPOINTS`: exact `ip:port` entries (optional `tcp:` prefix) for
  the ADB **server** endpoint, for example `172.22.0.1:5037`. The runner gives
  each task egress proxy an exact SOCKS5-only allowance for these entries (never
  a CIDR, never HTTP/HTTPS) and passes the first one to the worker and the REA
  MCP container as `ARTEX_ADB_ENDPOINT`.
- `ARTEX_ADB_SERIAL`: the one device serial exposed to tasks (`adb devices`
  format, for example `emulator-5554`). It is required for the ADB path and is
  enforced by the egress proxy's ADB protocol filter and by the task broker; no
  other device serial on that ADB server is visible or reachable.

When the panel process has both `ARTEX_ADB_ENDPOINTS` and `ARTEX_ADB_SERIAL`
(the compose files pass both to the panel and runner), device-required coverage
cells count toward coverage-mode completion instead of being skipped as
static-only. Keep these variables consistent across the panel, runner and task
environments. This is a configuration check, not a live reachability probe: if
the configured device is unreachable, close the device cells with recorded
outcomes or have an operator waive them.

The worker and REA MCP images install a pinned platform-tools `adb` shim
(`/usr/local/bin/adb`, Linux/amd64) and `artex-adb-broker`. On first use the
shim starts the broker on worker loopback; the real adb client talks to
`ADB_SERVER_SOCKET=tcp:127.0.0.1:5037`. The broker tunnels every connection
through the task SOCKS5 proxy to the exact endpoint, pins the serial, refuses
server-wide commands (`host:kill`, another device transport, `host:forward`),
refuses `reboot` and `tcpip`, and implements `adb forward tcp:<port> ...` as a
loopback listener inside the task container. Frida therefore reaches the device
through `adb forward` (or the REA remote-device tool) without exposing a second
host port. The egress proxy independently parses the ADB control stream on the
allowed endpoint, so a worker process that opens its own SOCKS5 connection still
cannot kill the server, address another device or send unsafe services. The
existing exact-IP allowance, block-rule precedence and `allow_adb`/`deny_adb`
audit decisions are unchanged.

`nmap` on the worker PATH is a TCP connect scan through the task proxy
([cmd/artex-nmap](../../cmd/artex-nmap), installed as `/usr/local/bin/nmap`). The
worker has no default route and stock nmap ignores `ALL_PROXY`, so
`/usr/bin/nmap` reports every port of an approved target `filtered
(net-unreach)`. The shim makes one SOCKS5 CONNECT through the task proxy per
target and port, so the proxy's scope, never-list and audit log decide every
connection. A port is `open` only when the proxy made the connection. Every
other port is `inconclusive`, because the proxy refuses an out-of-scope or
denylisted address, a closed port, a filtered port and an unreachable host
alike; a scan with no usable proxy says so and exits 1. It takes `-sT -Pn -n
-6 -p -oN -oX --open --reason -v -d -T --max-rate --max-retries
--unprivileged` and single IP address or host name targets, refuses raw SYN,
UDP, ICMP and other raw-packet modes, and is bounded to 1024 connections per
run, 16 in flight (1 at `-T0` to `-T2`), 10 seconds per connection and 5
minutes per run. Version detection (`-sV`), default scripts (`-sC`) and other
script options (`--script`) are not supported and are refused with the list of
supported options; OS detection (`-O`) and `-A` are refused as raw-packet
modes. Results of the stock `/usr/bin/nmap` in the worker, `filtered` or
`net-unreach`, are inconclusive, not evidence that a port is closed or
filtered. Without `-p` it scans
the 1000 most frequent ports of nmap's services file. The proxy resolves a host
name target, so the `-oX` output of such a scan has no address and
`ingest_scan_output` skips it: scan the address to ingest the result.

In required mode, a finding retest gets its own worker, egress proxy and
workspace at `tasks/retest-<conversation-id>`. Bash and the confined file tools
share that workspace. The first retest turn inherits the source task's current
operator-approved egress scope through the same scope builder as normal tasks.
Finding evidence, retest notes and conversation approval pins do not grant
egress. A finding without a source task or approved scope can run local commands
in the worker, but its network access remains denied by default. The conversation's
target approval gate still applies.

The worker, proxy and network are removed when the retest finishes, fails or is
cancelled; workspace files and the conversation transcript are retained. A new
retest uses a new workspace. Follow-up discussion of a completed retest and
ordinary standalone chats do not gain sandbox execution context, so they are not
offered Bash, WebFetch or custom command, script and HTTP tools (see #805).
Check the transcript before interpreting **Cannot confirm**: a denied target,
missing worker dependency or unavailable runner still prevents verification.

## Startup permission migration

With a root server and executor privilege dropping enabled, the first start
repairs existing task/session workspace permissions recursively. Successful
directory migrations are recorded in `<data>/.exec-permissions-v1` (root-owned,
0700, outside task archives). Later starts check task/session/run directory
metadata without opening the contents of unchanged, migrated workspaces.

Missing records, a changed executor UID/GID, replaced directories, changed root
permissions or direct additions/removals trigger another migration of that
directory. Archive restores always repair the extracted tree. Records are
published only after successful migration of a stable directory snapshot; an
interrupted pass or additions/removals during the walk are retried. Replacing
the directory during migration fails startup rather than certifying a different tree.
Without a cache (including archive restores), concurrent writes do not add a
new failure condition; ordinary I/O and hard-link errors still fail the repair.

This is a **first-start migration**, not a recurring permission repair. Unlike
previous releases, a restart does not repair files or directories newly created
below an already-migrated root: nested 0600/0700 entries stay that way, and may
be inaccessible to the executor. After an external restore or manual changes **inside** an
existing workspace, remove `<data>/.exec-permissions-v1` while ARTEX is stopped
to force a complete repair at the next start. Preserve file permissions when
copying data. A data directory writable by other users cannot safely hold these
records, so it retains the full startup walk.

Isolation self-tests, key protection and recursive repair's symlink/hard-link
checks remain enabled. Traffic blob permission scanning is unchanged. Startup
logs report reused/migrated directory counts and elapsed permission-setup time.

## Security Hardening Notes

### Worker cleanup after execution errors

Command timeout, cancellation or a broken execution stream removes the worker
container that ran the command. The runner also removes it when Docker cannot
confirm that the exec has finished. This terminates detached children and **all
other concurrent commands and background services in that task**. The next exec
recreates the worker; the task's `/workspace` directory survives. Successful
commands keep their worker and may leave intentional background services running.

A command that ends because another command's cleanup removed its worker fails
with `sandbox worker was replaced while the command ran` (HTTP 410 from the
runner). That is not a runner outage: the task is not paused, and the worker is
told that it can run the command again.

Cleanup uses the captured container ID, so a delayed completion cannot remove a
replacement worker or another task's worker. Failed removal returns an error and
keeps the worker tracked for retry. Deleting a task removes its worker before its
proxy and network, including when no application processes remain in the worker.

Run the unit and simulated Engine tests with `go test -race ./sandbox`. On a
dedicated Docker host with the sandbox images built, enable the detached-child
cleanup test with:

```bash
ARTEX_SANDBOX_DOCKER_TEST=1 go test ./sandbox -run TestDockerTimeoutRemovesDetachedChild -v
```

- **Tamper-proof egress audit log**: `artex-egress-<id>` writes JSONL connection logs to a proxy-only bind mount (`/app/data/egress-audit/<id>/egress.jsonl`, mounted at `/audit:rw` inside the proxy) and stdout. The worker container only mounts `/app/data/tasks/<id>:/workspace:rw` and cannot read, truncate, or forge the egress audit log.
- **Worker filesystem policy (Linux Landlock)**. In releases with [#1394](https://github.com/BaaRai/ARTEX/pull/1394), the [worker policy](landlock.md#what-is-enforced) can restrict filesystem access for commands and their descendants. Mount options and file permissions can further limit access. Keep sensitive data out of worker mounts. [Runner health](landlock.md#runner-health) cannot confirm isolation for an individual worker. See [policy modes](landlock.md#modes) for behavior when enforcement is unavailable.
- **Kernel-backed kill-switch (no agent-writable state)**: `artex-worker-<id>` runs `/usr/local/bin/artex-exec-wrap --init` as PID 1 (reaping all orphaned children). On `POST /v1/tasks/{id}/kill`, `artex-runner` executes `/usr/local/bin/artex-exec-wrap --kill-uid 10001` as uid `10001` (preserving `--cap-drop ALL`) scanning `/proc` directly (defeating `setsid`, `nohup`, nested double-forked daemons, `trap '' TERM`, and `/tmp` tampering), verifies zero non-PID-1 uid-10001 processes remain, and falls back to force-removing the worker container if any check fails.
- **Browser & `WebFetch` containment**: In `ARTEX_SANDBOX=required` mode, local stdio MCP servers (including the default private browser MCP) are skipped on the panel; `WebFetch` enforces the task's `sandbox.EgressPolicy` on every URL, redirect hop, and pinned dial (with direct retry disabled); and the opt-in shared browser runs Chromium in the task's own browser container behind the task's egress proxy, so every request of a page (subresources, `fetch`/XHR and WebSockets included) is checked there, with every agent navigation URL also gated against the task's `sandbox.EgressPolicy` on the panel ([Shared browser container](#shared-browser-container)). Only in `ARTEX_SANDBOX=off` mode does the shared browser still run in the panel, with only navigations checked.

- **Traffic capture and the panel tools**: with traffic capture on, `WebFetch` and http tools with `use_recording_proxy` go through the recording proxy (`traffic.ProxyAddr()`, `127.0.0.1:8788` by default). The sandbox dialer opens exactly that `host:port` as a proxy hop, registered by the panel at startup (`agent.SetSandboxRecordingProxy`), and only for a call whose proxy it is; the target URL and every redirect hop are checked against the task's `sandbox.EgressPolicy` before the proxy is asked for them, as behind any proxy. The recording proxy has no destination check and would resolve the name again, so the dialer also pins each connection it opens to the proxy (`traffic.PinUpstream`): the proxy sends every upstream connection of that client connection to a loopback leg of the panel, where the same policy (the task's current one at each connection) resolves, checks and dials the target. The address it approves is opened the way the recording proxy leaves the panel: through the global egress proxy when one is set, directly otherwise. A name that rebinds to loopback or a metadata address between the URL check and the dial is refused there. Without a registered pin there is no hop. Loopback is not added to the task scope, and any other loopback address, port or proxy is still checked as a target.

- **No scope drift (`approved_by_operator`)**: Only operator-approved `task_scope` rows (`approved_by_operator = true`, set exclusively via the operator API/UI or `TaskCreateOptions.CompanyIDs`) and operator `task_intercept_rules` grant sandbox egress to Bash, `WebFetch`, and the shared browser. Agent-added (`add_task_scope`), auto-added (`insert_assets`), and expanded rows are coverage-only (`approved_by_operator = false`). Tasks with no approved scope deny all egress by default.

### Shared browser container

With `ARTEX_SHARED_BROWSER` on and `ARTEX_SANDBOX=required`, Chromium does not
run in the panel. When an agent run of a task first uses a browser tool, the
panel opens a browser session with the runner (`GET /v1/tasks/{id}/browser`, a
WebSocket on `runner-net` with the runner token) and the runner:

1. sets up the task's network and egress proxy exactly as for an exec, from the
   task's approved scope, block rules and capture state that the session's
   first message carries (the request is decoded strictly; it has no field for
   an image, command, argument, mount, capability or Docker option);
2. creates `artex-browser-<id>` from `ARTEX_BROWSER_IMAGE` (runner
   configuration only, default `artex-browser:local`, built from
   [`docker/Dockerfile.browser`](../../docker/Dockerfile.browser) with
   `docker compose --profile browser build artex-browser`) with uid/gid
   10001, a read-only rootfs, `--cap-drop ALL`, `no-new-privileges`, a PID
   limit of 512, 2 GiB of memory without swap, 2 CPUs, `noexec` tmpfs on
   `/tmp` and `/home/exec` (the profile), **no bind mount at all** (not the
   workspace, not the capture CA, no socket), and `NetworkMode` the task's
   internal network only;
3. builds Chromium's command line itself: `--headless=new`,
   `--remote-debugging-pipe`, `--proxy-server=http://artex-egress-<id>:3128`,
   `--proxy-bypass-list=<-loopback>` (no implicit loopback bypass, so a page
   cannot reach anything in the container itself), and
   `--force-webrtc-ip-handling-policy=disable_non_proxied_udp`; with capture
   on, `--ignore-certificate-errors-spki-list` with the recording CA's key pin
   computed by the runner (never `--ignore-certificate-errors`);
4. attaches to the container's stdin/stdout and relays DevTools: one message
   per WebSocket message to the panel, NUL-terminated on Chromium's pipe. A
   message with a NUL byte or over 64 MiB ends the session.

Every request of every page therefore leaves through the task's egress proxy,
which applies the scope, the never-list (loopback, metadata, `egress-net`,
`capture-net`, the task network and every bridge gateway) and the block rules, writes
the egress audit log and, with capture on, sends it to the recording proxy, as
for the worker. Chromium listens on no port; the only channel between the panel
and the container is the runner's relay, which carries DevTools messages and
nothing else, so the panel gains no route into the task network. The panel
keeps its own token-authenticated loopback CDP proxy (`127.0.0.1`, a per-run
token) for Playwright MCP, the live view (screencast frames), take-over and the
lease, unchanged.

Lifecycle: a task has at most one browser container. Closing the session (the
panel stops the browser, or switches it to another task), pausing the task
(`kill`) and deleting it remove the container; a runner restart removes any
left over, since its session ended. The profile (cookies, storage) lives in the
container's tmpfs and goes with it. When the operator approves or revokes scope
or changes a block rule while the browser runs, the panel updates the task's
proxy (a no-op exec) before the next browser tool call.

**Chromium's sandbox.** Docker's default seccomp profile lets a container
without `CAP_SYS_ADMIN` call `clone` only without namespace flags, and neither
`unshare` nor `chroot`, so Chromium's namespace sandbox cannot start under it
and Chromium would need `--no-sandbox`. The runner instead applies a profile
derived from Docker's default
([`sandbox/seccomp/docker-default.json`](../../sandbox/seccomp/docker-default.json),
`moby/profiles` `seccomp/v0.3.0`, hash-pinned by a test) that differs in three
rules only: `clone` and `unshare` may create user, PID and network namespaces
(still not mount, cgroup, UTS or IPC namespaces), and `chroot` is allowed. With
it Chromium runs its full sandbox (namespace layer plus seccomp-bpf for every
renderer) as uid 10001 under `--cap-drop ALL` and `no-new-privileges`;
`chrome://sandbox` reports "adequately sandboxed". Everything else is Docker's
default. The trade-off is that processes in this container can create
unprivileged user namespaces, which exposes more kernel surface than the worker
has; the container holds nothing but the page.

The host must allow unprivileged user namespaces (`user.max_user_namespaces` >
0; on Debian `kernel.unprivileged_userns_clone=1`; on Ubuntu 23.10+ AppArmor's
`kernel.apparmor_restrict_unprivileged_userns` blocks them for confined
containers). Where it does not, Chromium exits with "No usable sandbox": set
`ARTEX_BROWSER_CHROMIUM_SANDBOX=off` on the runner, which keeps Docker's default
seccomp profile and starts Chromium with `--no-sandbox` in the same throwaway
container (the runner and the panel log it). A renderer exploit then runs as uid
10001 in that container, which still has no mount, no capability and no network
but the task's proxy.

Limits: Docker backend only (the Kubernetes runner refuses the session, and the
panel starts no local browser in its place); headed mode is not available (the
container has no display); a standalone chat has no task sandbox and gets no
shared browser; the operator's **Start browser** needs a task (`POST
/api/browser/start` with `task_id`). The browser container also reaches the
other containers on the task network (the worker and MCP containers) directly,
as they reach each other; nothing in it listens. Playwright MCP itself still
runs on the panel (as the executor) and parses page content it reads over CDP.
`ARTEX_SANDBOX=off` keeps the old behaviour, Chromium in the panel with
`--no-sandbox` and only navigations checked, and the panel prints a warning
banner at start.

### Worker memory limits

Each Docker worker defaults to **2048 MiB (2 GiB)**. At startup, `artex-runner`
reads `ARTEX_WORKER_MEMORY_MIB` as an integer from **512 to 32768**. An empty
value keeps the default. Invalid values log a warning and fall back to 2048 MiB.

The limit applies when Docker creates the worker. Existing containers keep
their previous limits, even after a runner restart. A replacement worker for
the same task uses the current setting.

Kubernetes uses `ARTEX_KUBE_WORKER_MEMORY_LIMIT` (default `2Gi`). The Docker
egress proxy keeps its 256 MiB limit, and [MCP containers](mcp-containers.md)
use the `memory_mib` value from their own profiles.

### Traffic capture of worker commands

With traffic capture on and `ARTEX_CAPTURE_UPSTREAM` set on the runner (the compose files set it to
`artex:8788` and attach the panel to the internal `capture-net`, `ARTEX_CAPTURE_NET`), the HTTP(S)
traffic of a sandboxed worker's commands lands in the traffic store, as a local Bash command's does:

1. The worker's `HTTP_PROXY` / `HTTPS_PROXY` stay `artex-egress-<id>:3128`. The egress proxy checks
   each plain-HTTP request and each `CONNECT` against the task policy (scope, never-list), with the
   same denial and the same audit entry (`http`, `https-connect`) as without capture.
2. An allowed request is handed to the recording proxy at `ARTEX_CAPTURE_UPSTREAM` with the
   `Proxy-Authorization` marker `artex-capture:<direct port>:<capture token>[:<task id>]` (the task id attributes the recorded exchanges; it is not part of the authenticated secret); the recording proxy
   records it (and paces it under the noise profile, as it paces local Bash). The token is a secret
   the recording proxy makes at startup; the panel sends it with each exec request and the runner
   gives it to the task's egress proxy only. The recording proxy opens the chain for a marker with
   that token, on the first request a client connection sends to the proxy itself, and keeps that
   route for the connection: a marker without the token is refused with `407`, and one inside an
   intercepted tunnel or on a later request is ignored.
3. The recording proxy has no destination check, so for a marked connection it never dials a target:
   every upstream connection of that client connection (the `CONNECT` target, a plain-HTTP request,
   a request in the intercepted tunnel that the tunnel cannot carry, a WebSocket) goes back to the same
   egress proxy's direct leg on `:3129`, at the peer address of the marked connection. A request
   inside an intercepted TLS tunnel that names a host the task policy does not allow is refused
   there and then (see the tunnel name check above). The direct
   leg is the same policy without the chain: it checks, pins and dials the target and logs
   `capture-http` / `capture-https-connect` entries (denials included).

Every connection to a target is therefore still opened by the task's egress proxy under its policy;
a redirect is a new proxy request and is checked again, and a name that rebinds between the two legs
is refused by the direct leg. If the recording proxy cannot be reached, an allowed request fails with
`502` rather than being sent unrecorded.

The panel is not on `egress-net`: every task's proxy is there, with any container an operator
attaches, and the recording proxy (`:8788`) and the panel (`:8787`) would be reachable from all of
them. A task's proxy joins `capture-net` only while it is chained, and the subnet of `capture-net`
is on every proxy's never-list, so no scope lets a worker reach the panel through its proxy. A
deployment that keeps an older compose file still attaches the panel to `egress-net`: take the new
file when upgrading.

The runner writes the recording CA (certificates only; the request is refused otherwise) to
`<audit root>/_capture-ca/<id>/ca.pem` and mounts that directory read-only at `/etc/artex-capture`
in the worker; while capture is on each command gets `SSL_CERT_FILE`, `CURL_CA_BUNDLE`,
`REQUESTS_CA_BUNDLE`, `GIT_SSL_CAINFO` and `NODE_EXTRA_CA_CERTS` pointing at it, in place of the
panel's own CA path. Turning capture on or off recreates the task's egress proxy (not the worker),
and so does a new capture token (a panel restart): until the task's next command recreates it, a
chained proxy that still holds the old token is refused by the recording proxy (`407`, a `502` for
the worker).
With capture off, or `ARTEX_CAPTURE_UPSTREAM` empty, the proxy dials targets directly as before.

Limits: SOCKS5 (`ALL_PROXY`, the `nmap` wrapper) is not recorded, so a connect scan still reports a
port open only when the egress proxy made the connection; a command that bypasses `HTTP(S)_PROXY`,
or uses the direct leg itself, is enforced but not recorded. Chained traffic does not use the
global egress proxy (the egress proxy dials targets, as it always did in sandbox mode). Exchanges
are stored by host like every other capture. This is the Docker backend; the Kubernetes backend
ignores the capture state.

### Operator Scope Writers & Archive Restore Semantics

| Write path | Sets `approved_by_operator` | Notes |
|---|---|---|
| `POST /api/tasks` (`TaskCreateOptions.CompanyIDs`, operator API) | `true` | Operator-selected companies at task creation |
| `POST /api/tasks/{id}/scope` (`AddOperatorScope`) | `true` | Operator API/UI; promotes existing unapproved coverage row if present |
| `POST /api/tasks/{id}/retarget` (`db.RetargetTask`) | `true` | Operator retarget to a newly provisioned target host |
| `add_task_scope` (`AddAgentScope`) | `false` | Agent coverage-only (even if `source="manual"` is passed) |
| `insert_assets` (`AddAutoScope`) | `false` | Auto-discovered coverage-only |
| `spawn_task` (`CompanyScopeByAgent: true`) | `false`; `true` only for a company whose whole inventory the operator approved **and** the calling task is itself operator-approved for | Standing consent inherits only through the caller's trust boundary (#841); a spawn with no task caller (chat session, direct API) stays coverage-only pending operator confirmation (#830) |
| Archive restore (`restoreTaskScopes`) | preserved (`false` if absent) | Post-0023 archives preserve `approved_by_operator`; legacy pre-0023 archives default to `false` (fail-closed — operators must re-approve scope rows before sandbox egress is granted) |

`POST /api/tasks/{id}/scope`, `POST /api/companies` and `POST /api/companies/{id}/scope` answer `400` for an `ip` or `cidr` entry that overlaps the hard never-list (`sandbox.IsNeverAllowedPrefix`: loopback, unspecified, link-local, cloud metadata, management overlays and their IPv4-mapped/NAT64 forms), which no proxy would open anyway, or that is broader than `/8` (IPv4) or `/16` (IPv6), such as `0.0.0.0/0` or `::/0`. Split a wider target into narrower entries.

### Target-Gate Approval vs. Worker Egress (MVP Behavior)

In `ARTEX_SANDBOX=required` mode, **target-gate approval only clears the tool-call approval gate; worker egress (as well as sandbox `WebFetch` and shared-browser navigation) still requires an operator-approved Task Scope entry (`POST /api/tasks/{id}/scope`) or a task allow rule.**

This behavior is surfaced explicitly rather than failing silently:
- Approving a pending target-gate request via `POST /api/intercept/pending/{id}/decide` or `POST /api/intercept/pending/batch-decide` includes `sandbox_egress_note` in the JSON response when `ARTEX_SANDBOX=required`.
- Every sandbox egress denial from the per-task proxy (`HTTP 403`), `WebFetch`, and the shared browser states verbatim that target-gate approval only clears the tool gate and directs the operator to approve the target in Task Scope.
- A task in Turbo mode changes none of this: Turbo accepts the target-gate request automatically, which clears the tool-call gate exactly as a click does, and worker egress still needs the operator-approved Task Scope entry or task allow rule. Turbo records a Task Scope entry as approved only when it already falls inside the scope the operator approved (a subdomain of an approved domain, an address or range inside an approved range); an entry outside it stays pending for the operator. Turbo never approves a company entry an agent adds: linking a company opens all of its assets, so only the operator (or a `spawn_task` inheriting the caller's operator-approved link, see the table above) approves one.
- `POST /api/intercept/pending/{id}/decide` and `POST /api/intercept/pending/batch-decide` accept `allow_egress: true` on an allow. The server then writes an operator-approved task scope row for the host that approval pinned, and for each address pinned with it, using the same writer as `POST /api/tasks/{id}/scope`. The host is taken from the stored request. Those scope rows commit in the same transaction as the approval, before its status leaves pending, so a worker polling the row cannot pass the gate first. An address is written only when the request already displayed it. A name resolved after the click, or an address carried forward from an older pin, stays on the pin and is not written as task scope. Retargeting removes an exact-host row for the old host together with its suffix rows, and closes a pending target approval for that host so a later allow cannot write the retired host's egress back. An address row is left in place, because it may have been approved on its own. A conversation-only target has no task to attach scope to, so the same flag leaves that approval in place and writes nothing. A hostname is that host, and the egress policy matches that name only: a parent, a sibling, or a name under it stays denied. The name itself stays allowed, so a later dial of that name can use an address that was not on the pin. The grant is not limited to the pin's port. A suffix the operator already approved is unchanged, and a suffix value that starts with "=" is dropped rather than read as an exact host. The Helm admission allowlist accepts the leading "=" the runner puts on an exact host. The optional egress-guard overlay only has suffix lines, so an exact host is skipped there instead of being exported as a suffix. The pin and this scope row have separate lifetimes: revoking the pin makes the gate ask again for a hostname. An address scope row still covers that address at the gate until the row is withdrawn on its own. The flag defaults to false, a denial ignores it, and a request that is not a target approval writes nothing. The next scope read includes the new row the same way any other operator scope row is included.

### Reading the Enforced Egress View

`GET /api/tasks/{id}/egress` (operator auth) returns what the per-task proxy was started with and what it decided lately, so an operator can tell a blocked host from a host nothing approved: the sandbox mode, the allowlist as it was handed to `artex-egress-<id>` (`domains` and `cidrs`, derived exactly as the proxy derives them — operator-approved task scope, frozen company grants and operator task allow rules), the count of task allow rules that also grant egress, whether `/app/data/egress-audit/<id>/egress.jsonl` exists (`audit_written`, with `audit_size` and `audit_mtime`), and the most recent decision lines from it (`entries`: task, time, host, port, resolved address, protocol, decision, bytes), with `entries_truncated` when older lines were cut. Degraded reads stay `200`: an audit file that does not exist yet returns `audit_written=false` with no entries, and an unavailable PostgreSQL scope read returns a non-empty `scope_error` instead of failing the request. The task Overview tab renders this in its `Task egress` card.

### Cross-Task Data Boundaries

Workers can send anything they read to their in-scope target, so what an agent inside a task can read is bounded to that task's program:

- **Assets by id.** `add_intent` refuses `asset_ids` outside the task's operator-approved scope (the task plus its declared source tasks, `GetByIDsInScope`), and the worker and the task brief load an intent's assets through the same filter, so another program's asset (with its `auth` and `params`) never reaches a worker prompt.
- **Orchestration tools.** `get_task_graph`, `list_task_findings`, `get_task_node_detail`, `get_task_worker_trace`, `list_task_worker_traces`, `search_task_worker_traces`, `add_task_hint`, `pause_task` and the `task_id` forms of `set_goals` / `set_constraints` take a `task_id` from the model. A run bound to a task (planner, workers, the main agent, and chat runs fired by a task event such as the reporter) may name only its own task and that task's declared source tasks. A run with no task context, the operator-facing Auto agent or a chat the operator starts, keeps cross-task access: it exists to operate every task, and its output reaches a target only through a task it creates or steers (`spawn_task`, `add_task_hint`). Treat what Auto reads from a task as target-controlled.
- **`spawn_task` inheritance.** From a run bound to a task, `source_task_ids` must be that task, one of its sources or a task linked to the same approved company. With `company_ids` (any caller, Auto included) every source must be linked to one of those companies.
- **`list_companies`** inside a task lists only the companies its approved scope links to.
- **Asset credentials.** The asset library is global: `auth` (and `params`) stored on an asset is visible to every task whose approved scope covers that host, including another task of a different program that targets the same host. Store per-engagement secrets with `save_task_credential` (task-scoped), not on assets.

Not covered: the finding dedup pool compares findings across tasks (it returns ids only), and opt-in RSI lessons share short summaries across tasks.

### Kubernetes Backend Notes

- **Cluster ranges on the panel.** The chart gives the panel the same `ARTEX_KUBE_CLUSTER_CIDRS` as the runner (`sandbox.clusterCIDRs` plus `networkPolicy.apiServerCIDRs`). Panel-side tools (`WebFetch`, HTTP custom tools, wire tools, the shared browser) add those ranges and their NAT64 forms to their never-list, and `POST /api/tasks/{id}/scope` and the company scope endpoints refuse an `ip` or `cidr` entry that overlaps them. The value is not on the agent environment allowlist, so it never reaches agent shells. With `networkPolicy.enabled=false` this check is what keeps a panel-side tool off cluster services.
- **Quotas and disk.** `resourceQuota.enabled` adds a ResourceQuota for the release namespace (off by default; see `values.yaml`). It caps the number of task pods, Services and NetworkPolicies, not what a task writes: every task shares the sandbox claim, so one task can fill it for the others and for the egress audit logs. Size the claim, alert on its usage, or back it with a filesystem that enforces per-directory (project) quotas on `tasks/<id>`. A worker's own writable layer and memory volumes are capped at 1Gi of ephemeral storage.
- **Operator-listed ranges.** Isolation from the cluster rests on `sandbox.clusterCIDRs` and `networkPolicy.apiServerCIDRs` being complete; the chart only checks that they are set. Compare them with `kubectl get nodes -o wide`, `kubectl get servicecidrs` and the `kubernetes` EndpointSlice before installing and after cluster changes.
- **No traffic capture.** The Kubernetes egress proxy has no recording leg: there is no captured traffic, MITM evidence or in-tunnel host check for task commands. Scope enforcement (CONNECT host, SNI and Host checks, never-list) is the same as in Docker.
- **In-cluster transport.** The panel calls the runner over plain HTTP with a bearer token, and the bundled PostgreSQL uses `sslmode=disable` with SCRAM passwords; both rely on the release NetworkPolicies. Use an external database with `postgres.external.sslMode: verify-full` where that is not enough.
- **Images.** Images can be referenced by tag; set `images.*.digest` to pin them. A mutating admission webhook that changes task pods makes them fail the chart's admission policies, closed.

### Upgrade Notes (Migration `0023`)

- Migration `0023_task_scope_operator_approval.sql` adds `task_scope.approved_by_operator BOOLEAN NOT NULL DEFAULT FALSE` and backfills `approved_by_operator = TRUE` for all existing `source = 'manual'` rows so upgraded operator-scoped tasks retain sandbox egress immediately.
- Goal-derived/agent scopes (`source = 'agent'`, created via `add_task_scope`) and auto-discovered scopes (`source = 'auto'`, created via `insert_assets`) remain `approved_by_operator = FALSE` (coverage-only) and **must be re-approved once via the Task Scope UI (`POST /api/tasks/{id}/scope`)** if sandbox egress is required for those hosts.
