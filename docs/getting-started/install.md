# Install Guide

ARTEX is self-hosted. The primary deployment method is Docker Compose, which builds and runs the ARTEX control panel, PostgreSQL, the sandbox runner, and per-task worker/egress-proxy images together. The web console starts without LLM credentials so you can configure either a **Claude subscription profile (`claude-oauth`)** or a standard API key in the UI after logging in.

> **Build from this repository checkout**: Do not use upstream's prebuilt `ghcr.io/baarai/artex` images (`deploy/compose/ghcr.yml`) if you want the Claude subscription bridge. Upstream images do not include the `claude-bridge` sidecar or fork database migrations.

| Method | Requirements | Best For |
| --- | --- | --- |
| **Docker Compose (Manual)** | Docker Engine 24+ or Docker Desktop, Compose v2, Buildx | Linux, Windows, and macOS deployments with full control over overlays |
| **Interactive Script (`scripts/install.sh`)** | Native Linux with Docker + Compose v2 | Quick guided setup on a Linux host |
| **Source Build** | Go 1.26+, Node.js 22+, PostgreSQL 16, Linux started as root (the sidecar's `npm ci` installs the Claude Code binary for `claude-oauth`) | Development or environments where the control panel runs outside Docker |

---

## Requirements

- **Container engine**: Docker Engine 24+ with the **Compose v2** and **Buildx** plugins (Docker Desktop on Windows and macOS bundles both). Builds fail with `failed to parse platform` if Buildx is missing.
  - *Rootless Podman*: Supported when its Docker-compatible Unix socket is reachable. `artex-runner` always connects to `/var/run/docker.sock` inside its container, mapped from `ARTEX_DOCKER_SOCK` on the host (`scripts/install.sh` and `scripts/update.sh` detect rootless Podman via `podman info` and record the path in `.env`). Task networking, cgroup limits, and port publishing under rootless Podman remain experimental.
- **Database**: PostgreSQL 16 (started automatically in Docker Compose deployments; required externally for standalone binary runs).
- **LLM credentials**: Either a Claude subscription token generated with `claude setup-token` (on any machine with Claude Code and a browser; entered in the web UI after startup) or an Anthropic / OpenAI-compatible API key (in the web UI, or as `ANTHROPIC_API_KEY` / `OPENAI_API_KEY` in `.env`).
- **Host ports**: `8787` (web console) and `8788` (traffic recording proxy) free on `127.0.0.1`.

---

## Option 1: Docker Compose (Recommended)

### 1. Clone and Configure `.env`

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
[ -f .env ] || cp .env.example .env   # keeps an existing .env
```

Edit `.env` and set the required secrets:

- `POSTGRES_PASSWORD`: Choose a strong database password.
- `ARTEX_RUNNER_TOKEN`: Required shared secret between the panel and `artex-runner`. It is empty in `.env.example` on purpose, so each installation gets its own value: paste what `openssl rand -hex 32` prints after `ARTEX_RUNNER_TOKEN=`. Compose refuses to start if this is empty, and it runs no command it finds in `.env`, so `ARTEX_RUNNER_TOKEN=$(openssl rand -hex 32)` is refused too. The panel and the runner refuse a token shorter than 16 characters.

In PowerShell, where `cp` and `openssl` may be missing:

```powershell
if (-not (Test-Path .env)) { Copy-Item .env.example .env }   # keeps an existing .env
$b = New-Object byte[] 32
[System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b)
-join ($b | ForEach-Object { $_.ToString('x2') })   # paste the output after ARTEX_RUNNER_TOKEN=
```

> Do **not** put `CLAUDE_CODE_OAUTH_TOKEN` in `.env`. Subscription tokens are stored exclusively inside encrypted LLM profiles in the web UI; any environment variable with that name is ignored and scrubbed at startup.

### 2. Build and Start on Native Linux

```bash
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

Both `build` commands are mandatory: `artex-worker` and `artex-egress-proxy` are per-task images instantiated dynamically by `artex-runner`. A plain `docker compose up -d --build` skips `build-only` profiles, causing the first task to fail with `No such image: artex-egress-proxy:local`.

### 3. Build and Start on Docker Desktop (Windows and macOS)

Docker Desktop bind mounts do not preserve POSIX ownership semantics required by ARTEX's startup isolation self-test, causing `artex` to restart in a loop (`self-test failed`). Layer `deploy/compose/desktop.yml` to store `data`, `keys`, and `skills` in named Docker volumes instead:

```bash
# 1. Build main services
docker compose build artex artex-runner

# 2. Build per-task sandbox images
docker compose --profile build-only build artex-worker artex-egress-proxy

# 3. Start the stack with the desktop overlay
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml up -d
```

Keep passing `-f docker-compose.yml -f deploy/compose/desktop.yml` on subsequent `logs`, `ps`, `up`, and `down` commands. (If you run Docker Engine inside WSL2 with the checkout under `/mnt/c`, either move the checkout to the native WSL2 filesystem or use the desktop overlay above.)

### 4. First Login and Health Check

Retrieve the one-time setup token printed during initialization:

```bash
docker compose logs artex | grep -i "setup token"
```

Open `http://localhost:8787`, paste the setup token at `/setup`, and choose your administrator password.

Verify that the stack is healthy:

```bash
docker compose ps
curl -sS http://127.0.0.1:8787/api/health
```

`/api/health` returns `{"ok":true}` without authentication.

---

## Option 2: Interactive Script (Native Linux)

On native Linux hosts, `scripts/install.sh` automates `.env` creation, random secret generation, version stamping, and image builds:

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
scripts/install.sh
```

Select **`1) All-Docker install`**, then grab your setup token with `docker compose logs artex | grep -i "setup token"` and visit `http://localhost:8787`.

*(On macOS with Docker Desktop, use [Option 1](#3-build-and-start-on-docker-desktop-windows-and-macos) instead so `deploy/compose/desktop.yml` is applied. On Windows, the installer run from Git Bash layers that overlay itself by setting `COMPOSE_FILE` in `.env`, unless `./keys` already holds the keys of a bind-mount deployment: [migrate those first](#docker-desktop-why-the-overlay-and-migrating-an-existing-install).)*

---

## Option 3: Building from Source

Running the `artex` binary directly on the host requires **Go 1.26+**, **Node.js 22+**, an accessible **PostgreSQL 16** instance, and (if using `claude-oauth`) `node` on `PATH`. The Claude Code binary comes from the Agent SDK's platform package (`@anthropic-ai/claude-agent-sdk-<os>-<arch>`), which the sidecar's `npm ci` installs; no host Claude Code install is needed at runtime.

1. **Compile the `claude-bridge` sidecar**:

   ```bash
   cd sidecar/claude-bridge
   npm ci
   npm run build
   cd ../..
   ```

   ARTEX automatically locates `sidecar/claude-bridge/dist/main.js` relative to the binary or working directory. `scripts/install.sh`'s "Run locally" mode and `scripts/update.sh` do not build the sidecar; without this step `claude-oauth` fails with `sidecar not found`.

2. **Build the frontend and embedded Go binary**:

   ```bash
   cd web && npm ci --ignore-scripts && npm run build:static && cd ..
   rm -rf server/webui/dist && mkdir -p server/webui && cp -r web/out server/webui/dist
   CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
   ```

3. **Configure and run**: copy `config.example.json` to `config.json` (or set `ARTEX_PG_DSN`), then start `./artex` as root (for example `sudo scripts/start.sh`): agent processes run as an unprivileged executor (uid 10001), and startup stops when that isolation cannot be checked. A standalone binary defaults to `ARTEX_SANDBOX=required` and refuses to run tasks unless it can reach an `artex-runner` (`ARTEX_RUNNER_URL`, `ARTEX_RUNNER_TOKEN`); `ARTEX_SANDBOX=off` runs without a sandbox in degraded mode.

   For config.json details, degraded mode, systemd service units and production host configuration, see [docs/operations/systemd.md](../operations/systemd.md).

---

## Configuring a Claude Subscription Profile (`claude-oauth`)

1. Run `claude setup-token` on any machine with a browser and copy the printed OAuth token.
2. In the ARTEX web UI, open **LLM** in the sidebar (AI & Tools), go to **Model profiles → Create**, and set **Format** to **Claude OAuth**.
3. Paste the token into `CLAUDE_CODE_OAUTH_TOKEN`.
4. Leave Model and Effort at their defaults (`opus` and `high`) or customize them, click **Test connection** to verify with a live call, save the profile, then click **Set as active** on its card (new profiles are not activated automatically) or bind it to specific agents.

See [docs/claude-oauth/index.md](../claude-oauth/index.md) for quota hold behavior, usage tracking, and refusal fallback details.

---

## Accessing the Console from Another Machine

By default, ARTEX binds `127.0.0.1:8787`. To access an instance running on a remote Linux host or inside WSL, prefer an SSH tunnel:

```bash
ssh -L 8787:127.0.0.1:8787 user@server
```

Then browse to `http://localhost:8787` locally. If you explicitly need to listen on external interfaces, set `ARTEX_BIND_ADDR=0.0.0.0` in `.env` and recreate the container (`docker compose up -d artex`, adding the `-f` pair on Docker Desktop), placing the service behind a firewall or authenticated reverse proxy. The one-time setup token only guards initial account creation. The console answers only to `localhost`, IP addresses and single-label host names (a guard against DNS rebinding); if you open it under a domain name, for example through a reverse proxy, add that name to `ARTEX_ALLOWED_HOSTS` in `.env` (comma-separated), or requests get `421 Misdirected Request`.

The recording proxy published on `127.0.0.1:8788` serves the panel's own tools and the sandbox egress proxies, which authenticate. A client without credentials from outside the `artex` container, such as a browser on the host pointed at it to record manual browsing, is refused unless `ARTEX_CAPTURE_PROXY_OPEN=1` is set in `.env`.

---

## Updating and Backups

### Updating

Pull new commits (or merge upstream) and rebuild **both** the main containers and the `build-only` per-task images:

```bash
git pull
# Native Linux: scripts/update.sh
# Or manually (use -f docker-compose.yml -f deploy/compose/desktop.yml on up -d for Docker Desktop):
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

Source builds: re-run `npm ci && npm run build` in `sidecar/claude-bridge` after pulling, then rebuild the binary.

### Backups

Back up three items together (see [docs/operations/index.md](../operations/index.md) for full operational procedures):

1. The PostgreSQL database (`pg_dump`).
2. `./data` (on Docker Desktop: the `<project>_data` volume, e.g. `artex-claude-bughunter-kai_data`, plus the `./data/tasks` and `./data/egress-audit` bind mounts the runner still uses).
3. `./keys/` (`secret.key` and `jwt.key`; or `ARTEX_SECRET_KEY` / the `<project>_keys` volume on Docker Desktop). Encrypted credentials—including `claude-oauth` tokens and API keys—cannot be decrypted from a database dump without `secret.key`.

---

## Troubleshooting

### `required variable ARTEX_RUNNER_TOKEN is missing a value`

Compose stops before it builds or starts anything because `.env` is missing or its `ARTEX_RUNNER_TOKEN=` line is empty. `.env.example` ships no token, and only `scripts/install.sh` and `scripts/update.sh` generate one. Run Compose from the checkout, create `.env` if it does not exist, and set the token as shown in [Option 1](#1-clone-and-configure-env), which also has the PowerShell commands. If `.env` holds a token and the message stays, the shell has an empty `ARTEX_RUNNER_TOKEN` of its own, which Compose reads before `.env`: remove it with `unset ARTEX_RUNNER_TOKEN`, or `Remove-Item Env:ARTEX_RUNNER_TOKEN` in PowerShell.

### `http://localhost:8787` does not respond

1. Run `docker compose ps` and confirm `postgres`, `artex`, and `artex-runner` are `Up` rather than `Restarting`.
2. Check port mappings with `docker compose port artex 8787`. An empty result usually means an incomplete Compose command or conflicting override.
3. Test `curl -sS http://127.0.0.1:8787/api/health` directly on the Docker host.
4. Inspect `docker compose logs --tail=120 artex` (redact setup tokens and secrets before sharing logs).

### `artex` container restarts in a loop (`self-test failed`)

Host bind mounts on Docker Desktop (Windows/macOS) or WSL2 `/mnt/c` directories fail POSIX ownership checks. Bring the stack down and start it with `-f docker-compose.yml -f deploy/compose/desktop.yml` as shown in [Docker Desktop setup](#3-build-and-start-on-docker-desktop-windows-and-macos). On native Linux, ensure `./data`, `./keys`, and `./skills` reside on a native POSIX filesystem rather than NTFS/9p.

### First task fails with `No such image: artex-egress-proxy:local` or `artex-worker:local`

`docker compose up -d --build` does not build services behind the `build-only` profile. Run:

```bash
docker compose --profile build-only build artex-worker artex-egress-proxy
```

### `no usable Claude token (401)` or sidecar errors

- Verify that you pasted a `claude setup-token` value directly into the profile's `CLAUDE_CODE_OAUTH_TOKEN` field on its **LLM → Model profiles** card and saved it. Environment variables and host `claude` logins are intentionally ignored.
- On a local source build (non-Docker), make sure `node` (v22+) is on `PATH` and `sidecar/claude-bridge/dist/main.js` has been compiled via `npm ci && npm run build`.

### SELinux denies access to `./data`, `./keys`, or `./skills`

On Fedora, RHEL, Rocky, or AlmaLinux with SELinux enforcing, layer the SELinux overlay. It gives `./data` and `./keys` private `:Z` labels, so only the ARTEX container can read the keys, and `./skills` a shared `:z` label, because the sandbox workers read it too:

```bash
docker compose -f docker-compose.yml -f deploy/compose/selinux.yml up -d
```

Never use a shared `:z` label on `./data` or `./keys`: other containers on the host could then read `keys/secret.key`. Keep secrets out of `./skills` for the same reason.

A file in `./skills` can still end up with a label the workers cannot read: one created in the panel, or one moved in with `mv` or `cp -a`, keeps another label. Relabel the tree on the host, then check that the files show `container_file_t:s0`:

```bash
sudo chcon -R -H -t container_file_t -l s0 ./skills
ls -RZ ./skills/
```

### `docker buildx version` fails

Install the Buildx plugin for your platform:

- Debian / Ubuntu: `sudo apt-get install docker-buildx-plugin`
- Fedora: `sudo dnf install docker-buildx-plugin`
- macOS (Colima / Homebrew): `brew install docker-buildx`

### A local build stops with `agent isolation self-test failed`

A binary started outside Docker (`scripts/install.sh` option 2, `scripts/start.sh`, `./artex`) runs agent processes as an unprivileged executor (uid 10001), and startup is fail-closed when that isolation cannot be checked:

- `the server is not root` or `the privilege drop is off`: start ARTEX as root, for example `sudo scripts/start.sh`.
- `the probe did not run through the Bash shim: exit status 126 ... Permission denied`: the key directory is the directory of the `artex` binary, which the server makes 0700, so the executor cannot run the binary. Current builds default to `keys/` next to the binary. With an older build, start it with `ARTEX_JWT_KEY_DIR="$PWD/keys"`, after moving any existing `jwt.key` and `secret.key` into `keys/` (without `secret.key` the stored secrets cannot be decrypted), and `chmod 755` the binary's directory once.

### `fork/exec /usr/bin/bash: no such file or directory`

The Bash execution tool runs `bash` from `PATH`. In minimal custom environments where only `/bin/bash` or `/bin/sh` exists, install `bash` (`apt-get install -y bash` or `apk add bash`) or symlink `ln -s /bin/bash /usr/bin/bash` as root, then restart ARTEX. The repository's Dockerfiles already include `/usr/bin/bash`.

### Version badge in the UI says `dev`

Manual `docker compose build` runs default `ARTEX_VERSION` to `dev` unless `ARTEX_VERSION` and `ARTEX_REVISION` are populated in `.env` (which `scripts/install.sh` and `scripts/update.sh` stamp automatically from `git describe` and `git rev-parse HEAD`).

### Port `8787` or `8788` is already allocated

Identify and stop the conflicting local process (`ss -ltnp | grep 8787` on Linux, `netstat -ano | findstr :8787` on Windows) or adjust the host-side port binding in `docker-compose.yml` while keeping the container port unchanged.

### Lost the initial setup token

Re-read it from container logs if first-run setup has not been completed yet:

```bash
docker compose logs artex | grep -i "setup token"
```

Once `/setup` has been completed, log in with your console password instead (restarting containers does not reset an existing password; use `scripts/reset-password.sh -m docker`, then `docker compose restart artex`, if needed).

---

## More installation options (from upstream ARTEX)

These notes come from the [upstream ARTEX README](https://github.com/BaaRai/ARTEX/blob/521e0121694664128d6d6bde0832a51fe9b12a84/README.md) and cover cases the options above do not.

> **Upstream builds have no bridge.** The prebuilt GHCR images (`ghcr.io/baarai/artex*`, `deploy/compose/ghcr.yml`) and the release zips from [upstream Releases](https://github.com/BaaRai/ARTEX/releases) are built from upstream ARTEX: they do not contain the `claude-bridge` sidecar or this fork's migrations, so `claude-oauth` profiles do not work with them. Use them only if you want plain upstream ARTEX with API-key profiles.

### Docker Desktop: why the overlay, and migrating an existing install

Docker Desktop runs containers inside a Linux VM and serves `./data`, `./keys` and `./skills` into the container as bind mounts the server cannot lock down. At startup the server runs as root and `chown`/`chmod`s those paths so the uid-10001 agent executor cannot write to them; on Docker Desktop it cannot: Windows/WSL forces the bind mount world-writable (`0777`) and ignores `chown`/`chmod`, while macOS serves it as a `fakeowner` filesystem that reports `root:root 0755` inside the container but does not enforce it. (That is also why the `chmod -R go-w` workaround helps on WSL but does nothing on a Mac.) `deploy/compose/desktop.yml` swaps the three bind mounts for named volumes inside the VM's own filesystem, where the hardening takes effect, so isolation stays enabled.

If you are migrating an **existing bind-mount deployment** whose database already holds encrypted secrets, seed the named `keys` and `data` volumes **before the first `up`** (or set `ARTEX_SECRET_KEY`); otherwise ARTEX refuses to start against a database with sealed secrets and an empty `keys` volume:

```bash
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml create artex
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml cp ./keys/. artex:/app/keys
docker compose -f docker-compose.yml -f deploy/compose/desktop.yml cp ./data/. artex:/app/data
```

The named volumes persist across rebuilds, but `data` and `keys` are no longer browsable at the project path: copy them out with `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml cp artex:/app/data ./data` (the same for `/app/keys`). `/app/skills` is seeded from the image's built-in skills when the volume is first created; refresh it from the checkout with `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml cp ./skills/. artex:/app/skills`. Backups and upgrades on the overlay are covered in [Backups and updates](../operations/backups-and-updates.md).

### Optional: Ghidra static binary analysis

An optional sidecar adds Ghidra's `analyzeHeadless` behind the built-in `ghidra_*` tools and the `ghidra` skill. Binaries are analyzed, never executed:

```bash
docker compose -f docker-compose.yml -f deploy/compose/ghidra.yml up -d
```

The overlay runs a digest-pinned image on an isolated `internal: true` network with no host port and no outbound egress. Without it the tools report that the service is not configured. See [Ghidra](../guides/ghidra.md).

### Cross-platform release archives

`scripts/build.sh --release` builds and embeds the frontend, strips debug info, and writes zips for Linux amd64/arm64, macOS amd64/arm64 and Windows amd64 to `dist/artex-<version>-*.zip` (`ARTEX_TARGETS=linux/amd64,windows/amd64` narrows the set; `--upx` compresses, only after confirming the target runtime supports it). `scripts/build.sh` does not build the `claude-bridge` sidecar: for `claude-oauth`, build it as in [Option 3](#option-3-building-from-source) on the target platform (its `node_modules` holds a platform-specific Claude Code binary) and place the built package as `claude-bridge/` or `sidecar/claude-bridge/` next to the `artex` binary, with Node.js 22+ on `PATH`. Start a release build with `scripts/start.sh` / `scripts/start.bat`, a daemon script that restarts the process after a backoff, rather than `./artex`.

### Upstream prebuilt images and binaries

For plain upstream ARTEX (no bridge, see the warning above), upstream documents three more paths: the GHCR Compose stack (`docker compose --project-directory . -f deploy/compose/ghcr.yml --profile build-only pull`, then `up -d`; `--profile build-only` is needed to pull the per-task `artex-worker` and `artex-egress-proxy` images), a standalone `docker run` of `ghcr.io/baarai/artex` against an existing database, and the release zips. Each upstream release attaches `SHA256SUMS`, a CycloneDX SBOM and a GitHub build provenance attestation; verify with `sha256sum -c SHA256SUMS` and `gh attestation verify <zip> --repo BaaRai/ARTEX`. Details are in the [upstream README](https://github.com/BaaRai/ARTEX#installation).
