# Backups and updates

This page covers backing up an ARTEX installation (database, `data/` and keys), restoring it,
and updating to newer code. Read the fork caution below before updating: most of upstream
[ARTEX](https://github.com/BaaRai/ARTEX)'s update paths install upstream builds.

> [!WARNING]
> **Updating this fork**
> Upstream's one-click update paths do not update this fork as such. The prebuilt GHCR images
> (`ghcr.io/baarai/artex*`, `deploy/compose/ghcr.yml`) and the release binaries are **upstream ARTEX
> builds without the Claude subscription bridge** (no `claude-bridge` sidecar, no fork migrations),
> and `scripts/update.sh` only runs `git pull --ff-only` from the branch's tracked remote (normally
> `origin`, your fork) before rebuilding. To take in new upstream changes, fetch them, review them,
> merge, and rebuild locally:
>
> ```bash
> git fetch upstream                     # the repository you follow, e.g. git remote add upstream <url>
> git log --oneline HEAD..upstream/main  # what is new
> git log -p HEAD..upstream/main         # review the actual changes before running them
> git merge upstream/main
> docker compose build artex artex-runner
> docker compose --profile build-only build artex-worker artex-egress-proxy
> docker compose up -d                   # Docker Desktop: add -f docker-compose.yml -f deploy/compose/desktop.yml
> ```
>
> ARTEX runs with access to your LLM credentials and launches offensive tooling, so read what a
> merge brings in rather than pulling blindly. Source builds also rebuild the sidecar
> (`cd sidecar/claude-bridge && npm ci && npm run build`) before rebuilding the binary; see the
> [install guide](../getting-started/install.md#updating).
>
> The optional update banner (`ARTEX_UPDATE_CHECK=1`, below) checks the **upstream ARTEX** releases on
> GitHub, so it can announce a release this fork has not merged yet.

## Backups

Back up three things together: the PostgreSQL database, `./data`, and `./keys/`. Encrypted
credentials, including `claude-oauth` tokens and API keys, cannot be decrypted from a database
dump without `keys/secret.key`.

`scripts/backup.sh` dumps the Postgres database (and optionally the data directory) with
timestamped output and rotation:

```bash
scripts/backup.sh --with-data          # db dump + host data/ archive, keep 14
scripts/backup.sh --keep 7             # db only, keep 7
```

The dump runs inside the bundled `postgres` Compose service. With an
[external PostgreSQL](external-postgres.md) server, use your own `pg_dump` or the provider's
snapshots instead.

> [!NOTE]
> **With `deploy/compose/desktop.yml` (named volumes)**
> `--with-data` archives the host `./data`
> directory, not the Docker-managed `data` volume. Back up the named volume directly via
> `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml cp artex:/app/data ./data`
> (use `--project-directory . -f deploy/compose/ghcr.yml -f deploy/compose/desktop.yml` for GHCR), or archive it with
> `docker run --rm -v <project>_data:/from:ro -v "$PWD/backups":/to alpine tar -czf /to/artex-data.tar.gz -C /from .`
> (where `<project>_data` is the Compose project's `data` volume — inspect volume names with
> `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml config --volumes` and
> `docker volume ls`; back up the project's `keys` volume the same way). The runner still uses the
> `./data/tasks` and `./data/egress-audit` bind mounts on the host.

With the `postgres` service running and the target database empty, restore the dump:

```bash
gunzip -c backups/artex-db-<timestamp>.sql.gz | docker compose exec -T postgres \
  sh -c 'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
```

Stored secrets (LLM API keys, proxies and gateway custom headers, MCP env, task credentials, notification channel config,
the chat bot token,
Brave/Tavily search keys, web search and global proxies, the execution spec of custom tools, the
capture-proxy rewrite rules) are
encrypted in the database with the key in `keys/secret.key` (generated at first start, mode 0600,
next to `jwt.key`). **A database backup without that key cannot restore those secrets**: back up
`keys/` with the dump, separately. Deployments without a persistent disk set
`ARTEX_SECRET_KEY` (32 bytes, base64 or hex, e.g. `openssl rand -base64 32`). ARTEX refuses to start
when the database holds encrypted secrets and no key is available.

### Captured traffic at rest

The request and response header blocks of captured traffic (`exchange_bodies.req_head` and
`resp_head` in `data/traffic/_index/index.sqlite`, which carry the Cookie, Authorization and
session headers of targets and test accounts) are sealed with AES-256-GCM under the **traffic
store key**. That key is a random 32-byte value stored in the database as the secret setting
`traffic_store_key`, itself sealed with `keys/secret.key`, so a secret key rotation re-seals it
and nothing in the traffic store. Consequences:

- **Restore `data/traffic/` together with the database dump it was captured under** (and the
  secret key). A traffic directory restored beside another database, or after `traffic_store_key`
  was deleted, cannot be read: the recorder logs `[traffic] disabled: captured-header encryption:
  ...` and stays off rather than recording beside history it cannot open.
- Captures recorded by earlier versions are plaintext. They stay readable, and after an upgrade a
  background pass seals them (progress is kept in the store's `store_meta` table, so it resumes
  after a restart). SQLite does not overwrite freed pages, so the old plaintext can linger in free
  pages and the WAL until they are reused; *Delete all traffic* ends with a full compaction that
  removes them.
- The full-text index (`ex_fts`) does not carry the values of credential headers (Cookie,
  Set-Cookie, Authorization, Proxy-Authorization, and headers named like token, secret, session,
  api-key, auth, csrf): a trigram index can be read back into its text. Header names, the
  Authorization scheme, cookie names, other header values and bodies stay searchable; searching
  for a session token finds it in bodies and URLs, not in those headers.
- **Bodies, URLs and stream payloads are not encrypted.** Inline bodies are scanned in SQL by the
  passive analysers (signals, surface, object flow), spilled bodies are content-addressed files
  shared between exchanges, and both feed the full-text index, so sealing them would cost
  search and dedup. They can carry credentials (login forms, tokens in JSON): keep the data
  directory on an encrypted volume. HAR exports and task archives hold headers and bodies in
  clear by design (they are restored under the importer's key).

Daily cron example (03:20, operator crontab):

```
20 3 * * * cd /path/to/ARTEX-claude-bughunter-kai && scripts/backup.sh --with-data >> backups/backup.log 2>&1
```

Restore rehearsal, forward-only migrations and key rotation are covered in
[Operations](index.md#3-backup-and-restore).

## Updating and upgrading

Upgrading swaps the program and never touches data: the Postgres volume `pgdata`, `./data`
(traffic index, task files, transcripts), `./keys` (`jwt.key`, `secret.key`) and `./skills` are
preserved. **No manual database step is needed**: on every start ARTEX applies its embedded
`schema.sql` baseline, then any pending numbered migration from `db/migrations/`, in order, each
in its own transaction; this fork then applies its own migrations from `db/migrations_fork/`,
tracked in a separate table. Restarting the new binary is the upgrade. Back up `./data`, `keys/` and
the database before upgrading.

> [!NOTE]
> **Docker Desktop overlay (Windows/macOS)**
> On the [Docker Desktop overlay](../getting-started/install.md#3-build-and-start-on-docker-desktop-windows-and-macos),
> `data`, `keys` and `skills` are named volumes rather than host directories. `data` and `keys` carry
> across upgrades the same way, but the `skills` volume is seeded from the image only when it is
> first created, so a newer image's updated built-in skills do not reach an existing volume. After
> upgrading, either refresh it from a local checkout with `docker compose -f docker-compose.yml -f
> deploy/compose/desktop.yml cp ./skills/. artex:/app/skills`, or — for GHCR installs without a
> checkout — stop the stack first (`docker compose --project-directory . -f deploy/compose/ghcr.yml -f
> deploy/compose/desktop.yml down`, or `-f docker-compose.yml` for local builds) before removing the
> volume (`docker volume rm <project>_skills`, checking the project's volume name via
> `docker compose ... config --volumes` / `docker volume ls`) so the next start re-seeds built-in
> skills from the new image (alternatively, bind-mount a host directory of custom skills).

**Update banner (opt-in, off by default)**: start ARTEX with `ARTEX_UPDATE_CHECK=1` to ask the
public GitHub releases API for the latest tag of upstream ARTEX, at most once per 24 hours (cached
in memory; a failed check is not retried within that window). When the release is newer, the web
UI shows a dismissible strip linking to Releases. The request sends only
`User-Agent: artex-update-check`. Unset, ARTEX makes no update request and shows no banner.

The options below are the **upstream ARTEX instructions**. Options 1, 2 (checkout build) and 4
rebuild from your checkout and so keep the bridge; the GHCR image path in option 2 and option 3
install upstream builds without it.

### Upgrading from a clone made before 2026-10-23

This applies to clones of upstream `BaaRai/ARTEX`. The repository history was rewritten that day
to drop a personal email address from the commit
metadata. A clone made before then cannot fast-forward, and `scripts/update.sh` now stops instead of
silently rebuilding stale code. Recover once, then upgrade normally:

```bash
git stash                 # only if you have local changes
git fetch origin
git reset --hard origin/main
git stash pop             # only if you stashed
```

Your data is unaffected: `./data`, the `pgdata` volume and `./skills` are not part of git history.

### Option 1: one-click update script

```bash
cd ARTEX-claude-bughunter-kai
scripts/update.sh
```

The script optionally `git pull`s, then offers **① Docker update** (rebuilds the panel, runner and
sandbox images, then recreates `artex` and `artex-runner`) or **② local build update** (rebuild the
frontend static assets, then recompile `./artex`; restart the process for it to take effect).
Option ② does not rebuild the `claude-bridge` sidecar; run `npm ci && npm run build` in
`sidecar/claude-bridge` yourself.

### Option 2: Docker (Compose or GHCR image)

```bash
cd ARTEX-claude-bughunter-kai
git pull
docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d artex artex-runner
docker image prune -f            # optional
```

The `--profile build-only` build keeps the per-task sandbox images current with the checkout, the
same as `scripts/update.sh` does; without it a pull that changed `docker/Dockerfile.worker` or
`docker/Dockerfile.egress-proxy` would leave the running stack on the old images (#900).

If running the prebuilt `ghcr.io/baarai/artex` container directly, pull the new tag (`docker pull
ghcr.io/baarai/artex:latest` or a pinned `:v<version>`) and recreate the container with the same
`/app/data` and `/app/keys` mounts. If you run the prebuilt Compose stack, the update is:

```bash
docker compose --project-directory . -f deploy/compose/ghcr.yml --profile build-only pull
docker compose --project-directory . -f deploy/compose/ghcr.yml up -d
```

Before an image upgrade, merge changes from the target release's
`deploy/compose/ghcr.yml` into your local copy. Preserve your `.env` and local
overrides. For Landlock, the `artex-runner` environment needs
`ARTEX_LANDLOCK: ${ARTEX_LANDLOCK:-enforce}`. Pulling images alone leaves
older Compose files unchanged. The runner's startup log shows the configured
mode. [Interactive results](../security/landlock.md#interactive-sessions) include
`landlock_warning` when the worker reports degraded enforcement. Set
`ARTEX_LANDLOCK=required` if workers must refuse to run without Landlock.

Changing the mode replaces existing workers at each task's next command. For immediate
enforcement, stop and remove the affected workers during the upgrade; their background processes
and interactive sessions otherwise keep the old policy. See the
[Landlock upgrade steps](../security/landlock.md#upgrading).

### Option 3: prebuilt binaries

Download the new zip, stop the old process, overwrite `artex` and `skills/` (keep `config.json` and
`data/`), then restart:

```bash
cp -r <extracted dir>/skills ./ && cp <extracted dir>/artex ./
./start.sh
```

### Option 4: build from source

```bash
git pull
(cd sidecar/claude-bridge && npm ci && npm run build)   # this fork's sidecar
cd web && npm ci && npm run build:static && cd ..
rm -rf server/webui/dist && mkdir -p server/webui && cp -r web/out server/webui/dist
CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
# restart scripts/start.sh
```
