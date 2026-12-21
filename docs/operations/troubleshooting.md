# Troubleshooting

This page collects fixes for problems in a running ARTEX installation and points to the other
troubleshooting material. Installation and first-start errors (missing runner token, the console
not responding, `self-test failed`, missing sandbox images, sidecar and token errors, SELinux,
Buildx, port conflicts, a lost setup token) are covered in the
[install guide's troubleshooting section](../getting-started/install.md#troubleshooting).

## Where to look first

- `docker compose ps` — `postgres`, `artex` and `artex-runner` should be `Up`, not `Restarting`.
- `curl -sS http://127.0.0.1:8787/api/health` — liveness, build version and provider health.
- **System → Logs** in the UI (or `GET /api/logs/stream`) — the live backend log, including the
  `[config] snapshot {...}` line with the effective configuration.
- `docker compose logs --tail=120 artex` — startup errors. Remove the setup token line and any
  secrets before sharing logs.

On Docker Desktop, pass `-f docker-compose.yml -f docker-compose.desktop.yml` to each of these
`docker compose` commands. More diagnostics are listed in
[Operations](index.md#5-diagnostics-and-local-verification).

## An empty tool call

In the task's session transcript, expand the affected tool call and compare **Command** and
**Output**. The `UNTRUSTED_OUTPUT` markers identify the boundary around tool output. They are
expected and should stay enabled while troubleshooting.

- **Command shows `{}`.** The recorded tool input is an empty JSON object. For a tool that
  requires a command, this means its command argument was missing. Check which model and version
  produced the call.
- **Command shows `(empty)` or `(failed to load)`.** The transcript has no input detail to display
  or could not fetch it. If the session record contains a command, include that discrepancy in a
  report.
- **Output shows `[]`.** This is the recorded result body. Check the row's success or failure
  indicator and its input separately before drawing conclusions about what ran.

For a recurring problem, share the ARTEX version or commit, the model and version, and a sanitized
excerpt of the affected input and result. Remove credentials, target data, and other sensitive
content before sharing.

## A worker pauses and asks for input

A worker that repeats the same read-only call with the same response, or hits the same error three
times, pauses for operator input instead of looping. This is the polling and failure-loop guard;
its thresholds and tool lists are in [Configuration](configuration.md#polling-and-failure-loops).

## A task stops early or ends in `timeout`

With run budgets set, a task enters a forced wrap-up near its budget and ends `timeout` if its goals
were not met; below about 50,000 tokens no worker starts at all. See
[Run budgets](configuration.md#run-budgets).

## Tasks pause on a Claude subscription

With a `claude-oauth` profile, tasks pause after the active turn when a usage window reaches 90%,
runs out, or enters paid overage, and resume when the window resets. This is expected; the
dashboard shows the window usage. See
[Quota exhaustion, holds, and automatic resume](../claude-oauth/index.md#quota-exhaustion-holds-and-automatic-resume).

## The activity stream never updates behind a proxy

The browser connects but receives no events when the reverse proxy buffers the SSE stream. Turn
buffering off and raise the read timeout; see [Reverse proxy deployment](reverse-proxy.md#nginx-configuration).

## All logins blocked behind a proxy

Behind a reverse proxy, every login appears to come from the proxy's address and shares one rate
limit budget. Set `ARTEX_TRUSTED_PROXIES`; see
[Login rate limit behind a proxy](reverse-proxy.md#login-rate-limit-behind-a-proxy).

## ARTEX refuses to start with encrypted secrets

ARTEX refuses to start when the database holds encrypted secrets and no key is available, for
example after restoring a dump without `keys/secret.key`, or on Docker Desktop with an empty `keys`
volume. Restore the key directory (or set `ARTEX_SECRET_KEY`); see [Backups](backups-and-updates.md#backups).

## Tasks do not start: sandbox runner unavailable

With the default `ARTEX_SANDBOX=required`, ARTEX refuses to start tasks and pauses running ones
when `artex-runner` is unreachable; there is no local fallback. Check that `artex-runner` is
healthy and that the panel and runner share the same `ARTEX_RUNNER_TOKEN`. See the
[container sandbox](../security/sandbox.md).

## Reviewing a published vulnerability advisory

See [Reviewing a published vulnerability advisory](../guides/operator-advisory-review.md) for the
CVE and GHSA review workflow.
