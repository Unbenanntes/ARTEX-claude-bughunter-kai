# Bug bounty setup

A checklist for running ARTEX against a bug bounty program or any other real
target. The defaults suit a lab. A real program has a scope, exclusions, rate
expectations and rules about automation, and ARTEX only enforces what you
configure. Read the program's policy first. If it forbids automated scanning, do
not point ARTEX at it.

> [!WARNING]
> Assume every target is hostile. Page content, headers and tool output flow into
> the model's context, so a target can try to steer the agent (prompt injection).
> The sandbox and the egress proxy are what keep it inside the scope, not the
> model's judgement. Keep them on.

## 1. Install from this checkout

- Build locally as in the [Quick start](quick-start.md). Do not use
  `deploy/compose/ghcr.yml`, the release binaries or `scripts/install.sh`'s automatic
  Docker install: they pull upstream [ARTEX](https://github.com/BaaRai/ARTEX) builds
  or run remote scripts.
- Do not use `scripts/dev.sh` or the `bench` / `egress` Compose overlays for real work.
- Generate the secrets in `.env`:
  - `POSTGRES_PASSWORD`: `openssl rand -hex 24`
  - `ARTEX_RUNNER_TOKEN`: `openssl rand -hex 32`
- Keep `ARTEX_BIND_ADDR=127.0.0.1`. On WSL2 with mirrored networking, check from
  another machine that ports 8787 and 8788 are not reachable.
- Keep `ARTEX_SANDBOX=required` and `ARTEX_LANDLOCK=enforce` (the defaults).
  Never run with `ARTEX_SANDBOX=off` against a real target: commands would run
  on your machine with your network.

## 2. Limit what a task can spend

- Keep the run budgets from `.env.example` (`ARTEX_TASK_BUDGET_*`,
  `ARTEX_INTENT_BUDGET_*`) or set your own. Without them a task whose goal is
  never "met" keeps planning and dispatching workers until you stop it.
- Give each task a timeout when you create it. A timeout of 0 means no deadline.
- With a Claude subscription profile, usage windows pause tasks at 90% and
  resume them when the window resets, so an unbounded task resumes again and
  again. See [the bridge guide](../claude-oauth/index.md).

## 3. Encode the program's scope

- **Scope only what the program lists.** Add exact hostnames or the specific
  ranges you are allowed to test. Wildcard domains in ARTEX match every
  subdomain: approving `example.com` also covers `anything.example.com`.
- **Add every exclusion as a block rule.** Out-of-scope subdomains, third-party
  hosted services, status pages, payment providers: block rules are enforced by
  the egress proxy even when a broader domain is in scope. Not approving a host
  is not the same as blocking it.
- **Keep the target gate on** for program tasks, so new hosts the agent wants to
  reach wait for your approval.
- **Leave Turbo off** (the default). Turbo approves requests automatically.
- **Avoid private ranges** unless the program is an internal engagement. ARTEX
  refuses prefixes wider than `/8` and anything overlapping loopback, metadata
  or its own networks.
- A domain in scope means ARTEX trusts that domain's DNS answers. If an in-scope
  name resolves to a shared CDN address, the egress proxy also checks the TLS SNI
  and HTTP `Host` sent through the tunnel, but read
  [the limits of that check](../security/hardening-changes.md#scope-and-approvals).

## 4. Be gentle with the target

- Set a noise profile (`ARTEX_NOISE_PROFILE=quiet` or the **Target noise** card in
  System settings). It paces ARTEX's own requests and, with traffic capture on,
  proxied Bash tools; raw scanners such as nmap are not paced. See
  [Configuration](../operations/configuration.md#noise-profile).
- If the program asks for identification, use the
  [Scanner User-Agent](../guides/scanner-user-agent.md) or a custom header.
- Avoid destructive actions on in-scope systems yourself. Approval rules for
  "dangerous" commands are tripwires that a determined agent can bypass, not a
  guarantee.

## 5. Keep the platform and your credentials safe

- Paste the Claude token only into the model profile in the web UI, never into
  `.env`. Read the account notes in [the bridge guide](../claude-oauth/index.md)
  before automated use of a subscription. The refusal fallback is off by default;
  leave it off unless you have decided otherwise.
- Keep `ARTEX_SHARED_BROWSER` off: it runs Chromium without its sandbox in the
  panel container.
- Never import the MITM CA (`data/traffic/_ca/mitmproxy-ca-cert.pem`) into your
  system or browser trust store.
- Leave OpenTelemetry, notification channels and the chat bridge unconfigured
  unless you want target data sent to them.
- `./keys` holds the encryption and session keys; `./data` holds captured
  traffic, including credentials sent to targets. Keep them on an encrypted
  disk, back them up encrypted, and run `scripts/rotate-secrets.sh` if either
  leaks.
- On WSL2, consider `[interop] enabled=false` and `appendWindowsPath=false` in
  `/etc/wsl.conf`, so nothing in the Linux side can start Windows programs.

## 6. Before you submit

- Review each finding's evidence: ARTEX binds findings to captured traffic, but
  the model can still be wrong about impact.
- Use the [pre-submission report review](../../scripts/submission_review/README.md) against
  the program's eligibility rules.
- Exported Markdown reports contain text the target influenced. Read them in a
  plain editor before pasting them anywhere that renders HTML.

## Updating

Upstream ARTEX and this fork change often. Before updating, read
[Backups and updates](../operations/backups-and-updates.md), review the incoming
diff (`git fetch && git log -p HEAD..origin/main`), and recheck this page.
