# Quick start

This page gets ARTEX running with Docker Compose and connected to a Claude subscription. It takes the shortest path; the [Install guide](install.md) covers every option, source builds and troubleshooting.

> [!WARNING]
> **Read before your first real target**
> The defaults are fine for a lab. Before you point ARTEX at a bug bounty program or any other real target, go through [Bug bounty setup](bug-bounty-setup.md): scope, approvals, rate limits and the program's rules all need to be set first.

## Prerequisites

- **Docker** Engine 24+ with the **Compose v2** and **Buildx** plugins (Docker Desktop on Windows and macOS includes both). Check with `docker compose version` and `docker buildx version`.
- **Claude Code CLI** on any machine with a web browser, to generate a subscription token with `claude setup-token`. It does not have to be the machine that runs ARTEX; the container brings its own Claude Code binary.
- **Free ports** `8787` (web console) and `8788` (traffic recording proxy) on `127.0.0.1`.
- `git` and `openssl` (or another way to generate random hex strings).

## 1. Clone

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
```

> [!NOTE]
> **Build from this checkout**
> Do not use `deploy/compose/ghcr.yml`, the prebuilt release binaries, or upstream's one-click install paths. They pull upstream [ARTEX](https://github.com/BaaRai/ARTEX) builds (`ghcr.io/baarai/artex`), which have no `claude-bridge` sidecar and no fork database migrations, so the Claude OAuth format is missing. See [Fork vs. upstream](../reference/fork-vs-upstream.md).

## 2. Configure `.env`

```bash
cp .env.example .env
openssl rand -hex 24   # value for POSTGRES_PASSWORD
openssl rand -hex 32   # value for ARTEX_RUNNER_TOKEN
```

Open `.env` and paste the two values:

```ini
POSTGRES_PASSWORD=<output of openssl rand -hex 24>
ARTEX_RUNNER_TOKEN=<output of openssl rand -hex 32>
```

- `POSTGRES_PASSWORD` is the database password. Replace the `change-me-please` placeholder.
- `ARTEX_RUNNER_TOKEN` is the shared secret between the panel and `artex-runner`. It is empty in `.env.example` on purpose, and Compose refuses to start while it is empty. Paste the literal value: Compose does not run commands found in `.env`, so `ARTEX_RUNNER_TOKEN=$(openssl rand -hex 32)` does not work.

Do not put `CLAUDE_CODE_OAUTH_TOKEN` (or any Claude token) in `.env`. Subscription tokens live only in encrypted LLM profiles in the web UI; the environment variable is ignored and scrubbed at startup. The [Environment reference](../../.env.example) describes every other setting.

## 3. Build and start

```bash
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

Both `build` commands are required. `artex-worker` and `artex-egress-proxy` are per-task images that the runner starts on demand; `docker compose up -d --build` skips them, and the first task then fails with `No such image: artex-egress-proxy:local`.

The first build takes a while: it compiles the Go server, the Next.js UI and the `claude-bridge` sidecar, and installs the Claude Code binary for your platform.

### Docker Desktop (Windows and macOS)

Docker Desktop bind mounts do not keep the file ownership that ARTEX's startup isolation self-test checks, so `artex` restarts in a loop (`self-test failed`). Run the same two `build` commands, then start with the Desktop overlay, which keeps runtime directories in named volumes:

```bash
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml up -d
```

Keep passing `-f docker-compose.yml -f deploy/compose/desktop.yml` on later `up`, `down`, `ps` and `logs` commands. Or add `COMPOSE_FILE=docker-compose.yml:deploy/compose/desktop.yml` to `.env` (use `;` instead of `:` on Windows), and plain `docker compose` commands pick up both files.

## 4. First login

The server prints a one-time setup token when it initializes:

```bash
docker compose logs artex | grep -i "setup token"
```

Open `http://localhost:8787`, paste the setup token on the `/setup` page, and choose an administrator password. To check that the stack is healthy:

```bash
docker compose ps
curl -sS http://127.0.0.1:8787/api/health   # {"ok":true}
```

By default the console is bound to `127.0.0.1:8787` on the host. To reach it from another machine, see the [Install guide](install.md#accessing-the-console-from-another-machine).

## 5. Create a Claude OAuth profile

1. On a machine with a browser, run `claude setup-token`, sign in, and copy the printed token (`sk-ant-oat01-...`).
2. In ARTEX, open **LLM** in the sidebar (under AI & Tools), go to **Model profiles → Create**, and choose the **Claude OAuth** format.
3. Paste the token into `CLAUDE_CODE_OAUTH_TOKEN`. The field is write-only.
4. Keep the defaults (model `opus`, effort `high`) or pick another model and effort.
5. Click **Test connection**, then **Set as active** on the profile card. New profiles are not activated automatically.

If many parallel workers drain your usage windows too fast, create a second Claude OAuth profile with the same token and model `sonnet`, and bind the worker agent to it. When a window gets close to its limit, tasks pause and resume on their own after the reset; see [quota holds](../claude-oauth/index.md#quota-exhaustion-holds-and-automatic-resume).

Prefer an API key? Create a profile with the `anthropic` or an OpenAI-compatible format instead; everything else works the same.

## 6. Run a first task

Start with a target you control, such as a deliberately vulnerable lab application, before anything real.

1. Open **Tasks** and click **New task**.
2. Describe the target and what is in scope in the description, and state what the task should achieve in the goal.
3. Click **Create**. The planner decomposes the goal, and workers start running intents in their own containers.
4. Follow the task's detail page: the exploration graph, worker transcripts, captured traffic, approvals waiting for you, and findings with their evidence.

While a task runs, the dashboard's **Claude subscription usage** panel shows how much of each window is left.

## Next steps

- [Bug bounty setup](bug-bounty-setup.md): configure ARTEX for a real program.
- [Running ARTEX on a Claude subscription](../claude-oauth/index.md): profile options, quota holds, refusal fallback and the bridge's limitations.
- [Install guide](install.md): updates, backups and troubleshooting.
