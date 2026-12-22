# Fork vs. upstream

This repository ([Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai)) is a fork of [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter), which adds the Claude subscription bridge to upstream [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX) and merges upstream regularly. This page lists what differs from upstream ARTEX, how to take in new upstream changes, and what to watch out for.

Everything not listed here (the planner/worker loop, tools, sandboxes, approvals, traffic capture, skills, the API) is upstream ARTEX unchanged.

## What is different

To see the exact diff against the last merged upstream commit, run `git diff --stat <upstream-commit> HEAD` (at the time of writing, upstream `f72dd7bb`). The changes fall into these areas.

### Claude bridge provider (Go)

A new LLM format, `claude-oauth`, implemented as a provider that drives the sidecar. See [design](../claude-oauth/design.md) for how it works.

- `agent/claude_bridge.go`: the provider; decides between continuing a session, rebuilding it, or a one-shot call, and maps sidecar events and errors.
- `agent/claude_bridge_history.go`: history normalization, message digests, transcript replay.
- `agent/claude_bridge_process.go`: sidecar process lifecycle, per-session event queues, the session cap and idle reaping, environment filtering.
- `agent/claude_bridge_quota.go`, `agent/claude_bridge_usage.go`: per-token quota holds and the usage readings behind the dashboard panel.
- `agent/claude_bridge_refusal.go`: switching a conversation to `claude-opus-5` after a safeguard refusal.
- `agent/claude_bridge_models.go`: the model list (Anthropic Models API, with the CLI's list as fallback).
- Small hooks in `agent/provider.go` (format constant, no API key needed), `agent/planner_progress.go`, `agent/session_affinity.go`, `llmpool/pool.go` and `llmpool/health.go` (errors pinned to their profile never fail over and do not trip the circuit breaker).

### Node sidecar

`sidecar/claude-bridge/` is new: a TypeScript program that runs the [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) and the Claude Code CLI, exposes ARTEX's tools over an in-process MCP server, and talks to Go over stdio JSON Lines. The wire format is specified in [PROTOCOL.md](../../sidecar/claude-bridge/PROTOCOL.md); tests replace the SDK with a scripted stand-in (`test/fake.ts`).

### Server: quota waits, usage endpoint, profile handling

- `server/task_llm_wait.go`: tasks wait at a checkpoint while a subscription window is held, survive restarts, and resume automatically or when the operator saves the task's LLM settings.
- `server/claude_usage.go`: `GET /api/llm/claude-usage` for the dashboard panel.
- `server/claude_oauth.go`, `server/server_mgmt.go`: saving and validating `claude-oauth` profiles, and the model list (Anthropic Models API through the profile's proxy).
- Hooks in `server/task_llm.go`, `engine.go`, `engine_timeout.go`, `goals.go`, `scheduler.go`, `server.go`, `manager.go`, `llmpool.go`, `llm_affinity.go`, `task_resolution.go` and `dto.go`.
- `server/env_scrub.go`: `CLAUDE_CODE_OAUTH_TOKEN` is added to the startup secrets that are removed from the server's environment, so no child process can inherit a Claude login.

### Database: a separate fork migration track

Upstream numbers its migrations in `db/migrations/` without knowing about this fork, so a fork migration there would collide with upstream's next number. Fork DDL lives in `db/migrations_fork/` instead, numbered from `0001` on its own and recorded in its own table, `fork_schema_migrations` (`db/migrate_fork.go`). On startup the upstream track runs first, then the fork track, with the same fail-closed checksum rules.

| Fork migration | What it does |
|---|---|
| `0001_claude_oauth_profiles.sql` | Adds `claude-oauth` to the `llm_profiles.format` CHECK constraint |
| `0002_task_llm_waits.sql` | Creates `task_llm_waits` (tasks parked until a subscription window resets) |

`db/schema.sql` carries the same changes, because it is applied idempotently on every start. Early fork builds published these two migrations as upstream numbers `0030` and `0031`; on startup they are moved from `schema_migrations` to `fork_schema_migrations` once (`adoptLegacyForkMigrations`), matched by both version and file name so a real upstream `0030` is left alone. `db/task_llm_wait.go` holds the queries. CI (`.github/workflows/ci.yml`) also applies `db/migrations_fork/*.sql` in its SQL script check.

### Web UI

- The LLM profiles page (`web/src/app/(main)/system/llm/`) has a **Claude OAuth** format with a write-only `CLAUDE_CODE_OAUTH_TOKEN` field and a Models API model picker, and hides the fields that do not apply.
- The dashboard has a **Claude subscription usage** panel (`dashboard/_components/claude-usage-card.tsx`).
- The task detail page shows **Subscription limit · resumes `<time>`** while a task waits.
- `web/src/lib/api.ts`, `web/src/lib/types.ts` and the translated locale files carry the new fields and strings.

### Dockerfile

A `claude-bridge` build stage compiles the sidecar's TypeScript. The runtime stage installs the sidecar's production dependencies into `/app/claude-bridge`, which brings the Claude Code binary for the image's platform, removes the unused musl build, and runs `claude --version` so the build fails if the binary is missing or does not run.

### Repository layout

The repository root holds only the files that conventionally live there (README, LICENSE, `go.mod`, `docker-compose.yml`, `.env.example`, `config.example.json`, ...). Upstream keeps more at the root; this fork moved:

| Upstream path | This fork |
|---|---|
| `Dockerfile`, `Dockerfile.{runner,worker,egress-proxy,jepa,mcp-rea}`, `requirements-bbot*.lock` | `docker/` (same names; the build context is still the repository root) |
| `docker-compose.{desktop,orbstack,selinux,sandbox,egress,ghidra,jepa}.yml` | `deploy/compose/<name>.yml`, layered after `-f docker-compose.yml` as before |
| `docker-compose.ghcr.yml` | `deploy/compose/ghcr.yml`, run with `docker compose --project-directory . -f deploy/compose/ghcr.yml` |
| `docker-compose.bench.yml` | removed (it referenced files that are not in the repository) |
| `install.sh`, `update.sh`, `start.sh`, `start.bat`, `reset-password.sh`, `dev.sh`, `build.sh` | `scripts/` (run them as `scripts/<name>` from the repository root; release archives and the image still carry `start.sh` next to the binary) |
| `screenshots/` | `docs/assets/screenshots/` |
| `egress-guard/` | `deploy/egress-guard/` |
| `INSTALL.md`, `RSI.md`, `docs/*.md` | sections under `docs/` (see Documentation above) |

The Go packages stay at the root, where upstream has them, so upstream code merges without import-path changes.

### Vendored Norma (`third_party/`)

Upstream builds against the Norma agent library from the Go module proxy (`github.com/BaaRai/Norma v0.4.14` through a `replace` in `go.mod`). This fork keeps a patched copy in the repository instead:

- [`third_party/norma`](../../third_party/norma/PATCHES.md) is Norma v0.4.14, imported byte for byte, with one commit per fix for the findings of the [December 2026 Norma review](../security/norma-review-2026-12.md) (N1–N5, N9–N12, N14) and the upstream Autumn-27/Norma process-group kill and memory watchdog. `go.mod` keeps `require github.com/Autumn-27/norma v0.4.11` and replaces it with `./third_party/norma`.
- [`third_party/vt10x`](../../third_party/vt10x/PATCHES.md) is the terminal emulator Norma's interactive shell uses, patched so hostile escape sequences can no longer crash or hang it. Both `go.mod` files replace `github.com/hinshun/vt10x` with it.
- `third_party/norma/PATCHES.md` lists every patch (finding, change, files, whether it can go upstream) and how to re-sync with a newer Norma release. The Docker build stages that need Norma copy `third_party/` before `go mod download` (a test checks this), CI runs `go vet` and `go test -race` inside both modules, and the repository's `gofmt` check skips `third_party/` so the vendored files stay as upstream wrote them.
- Behaviour visible to operators: a local stdio MCP server now inherits only an allowlisted environment (the executor allowlist in `server/execenv_unix.go`) plus the variables configured for it, so a token it needs must be set in its MCP configuration rather than in the server's environment.

### Documentation

- `README.md` and `README.zh.md` are short entry points for this fork. Upstream's long README was split into pages on this site ([How it works](../getting-started/how-it-works.md), [Features](../getting-started/features.md), [Configuration](../operations/configuration.md) and others).
- The documentation is organized into sections under `docs/` and published as this site (`site/`, Astro Starlight). Upstream's files moved: for example `INSTALL.md` is now [docs/getting-started/install.md](../getting-started/install.md).
- New pages: everything under [Claude subscription bridge](../claude-oauth/index.md), this page, and the security review pages.

## Security hardening (this fork)

See [Security hardening changes](../security/hardening-changes.md).

## Merging upstream

The remotes are set up as follows:

| Remote | Repository | Role |
|---|---|---|
| `origin` | `Unbenanntes/ARTEX-claude-bughunter-kai` | This fork; push here |
| `upstream` | `cos7/ARTEX-claude-bughunter` | The bridge fork this one follows; it merges `BaaRai/ARTEX` |

Check with `git remote -v`. To take in new changes:

```bash
git fetch upstream
git log --oneline HEAD..upstream/main   # what is new
git log -p HEAD..upstream/main          # read the changes before you run them
git merge upstream/main
```

To follow upstream ARTEX directly, without waiting for the cos7 fork to merge it, add it as a third remote and merge it the same way:

```bash
git remote add artex https://github.com/BaaRai/ARTEX.git
git fetch artex
git merge artex/main
```

After a merge:

1. **Resolve conflicts by path.** Upstream still writes to its old paths (`INSTALL.md`, `docs/<name>.md`, the long `README.md`, root `Dockerfile*`, `docker-compose.*.yml` overlays and scripts; see [Repository layout](#repository-layout)). A new upstream file at an old location belongs in the matching new directory, and a new upstream test that reads a moved file needs its path updated. Git's rename detection usually carries edits over to the moved files; if it does not, apply them to the new location and keep this fork's short README. Then run `cd site && npm run check`: it fails on any new Markdown under `docs/` that is not filed in `site/scripts/manifest.mjs`.
2. **Keep `claude-oauth` in the format CHECK.** If upstream changes the `llm_profiles_format_check` constraint in `db/schema.sql` (for example to add a format), the merged constraint must still list `claude-oauth`, and a new fork migration must restate it.
3. **Do not add fork migrations to `db/migrations/`.** New fork DDL goes in `db/migrations_fork/` with the next fork number.
4. **Keep the Norma replace.** If upstream bumps Norma in `go.mod`, keep `replace github.com/Autumn-27/norma => ./third_party/norma` and re-sync the vendored copy as `third_party/norma/PATCHES.md` describes, rather than taking the proxy module.
5. **Rebuild and test.** `go build ./... && go test ./agent ./llmpool ./db ./server` (database tests need `ARTEX_PG_DSN`), `cd sidecar/claude-bridge && npm ci && npm test && npm run build`, then rebuild the images as in the [Quick start](../getting-started/quick-start.md#3-build-and-start).
6. **Review before running.** ARTEX holds your LLM credentials and launches offensive tooling. Read what a merge brings in, especially changes to `Dockerfile*`, `docker-compose*.yml`, the runner, skills and anything that executes on the host.

## Caveats

### Upstream builds do not contain the bridge

Several install and update paths that upstream documents give you upstream ARTEX, not this fork:

- The prebuilt GHCR images (`ghcr.io/baarai/artex*`, `deploy/compose/ghcr.yml`).
- The release zips from [upstream Releases](https://github.com/BaaRai/ARTEX/releases).
- The optional update banner (`ARTEX_UPDATE_CHECK=1`), which reports new **upstream** releases.

None of these include the `claude-bridge` sidecar or the fork migrations, so `claude-oauth` profiles do not work with them. Build from this checkout instead. `scripts/update.sh` is safe in that respect: it only runs `git pull --ff-only` from the branch's tracked remote (normally `origin`, this fork) and rebuilds locally; it does not merge upstream. Its local-build option does not rebuild the sidecar; run `npm ci && npm run build` in `sidecar/claude-bridge` yourself. See [Backups and updates](../operations/backups-and-updates.md).

### Downgrading to upstream fails while claude-oauth profiles exist

Upstream's `db/schema.sql` runs on every start and re-creates `llm_profiles_format_check` without `claude-oauth`. If the database holds any `claude-oauth` profile, adding that constraint fails and an upstream build does not start against the database. Delete or convert the `claude-oauth` profiles before going back to an upstream build.

Before pointing an upstream build at a database this fork has used, delete the `claude-oauth` profiles in the web UI (or switch them to another format), and take a backup first. The fork's other leftovers, the `task_llm_waits` and `fork_schema_migrations` tables, are ignored by upstream.
