# External PostgreSQL

This page explains how to run ARTEX against your own PostgreSQL server instead of the `postgres`
service bundled in `docker-compose.yml`, and what changes in the Compose file when you do.

ARTEX already supports an external PostgreSQL 16+ instance — the `postgres` service in
`docker-compose.yml` is only the bundled default. Because the database is startup configuration and
the system's single source of truth, there is no runtime database switcher in the UI: change the
environment variables and restart the server to point at another instance.

## Connection settings

Configure the connection with either a full connection string or individual parts:

- **`ARTEX_PG_DSN`**: full PostgreSQL connection URL (for example
  `postgres://artex:pass@db.example.internal:5432/artex?sslmode=require`). When set, it takes
  precedence over the `ARTEX_PG_*` variables and you are responsible for percent-encoding any
  URL-special characters in the username or password.
- **`ARTEX_PG_*` parts** (recommended when passwords contain `/`, `?`, `%`, `@`, `:`, or spaces —
  ARTEX percent-encodes the user and password and removes `ARTEX_PG_PASSWORD` from the environment
  at startup):
  - `ARTEX_PG_HOST` — PostgreSQL host
  - `ARTEX_PG_PORT` — PostgreSQL port (default `5432`)
  - `ARTEX_PG_USER` — database user
  - `ARTEX_PG_PASSWORD` — database password (raw, not URL-encoded)
  - `ARTEX_PG_DBNAME` — database name
  - `ARTEX_PG_SSLMODE` — TLS mode (`disable`, `require`, `verify-ca`, `verify-full`)

A binary run outside Docker can use the `database` block of `config.json` instead; see
[Configuration](configuration.md#database). The full resolution order is in the
[Operations precedence table](index.md#2-configuration-precedence).

Require password authentication for every connection the ARTEX host can make to the server. The
bundled service sets `POSTGRES_HOST_AUTH_METHOD: scram-sha-256` for this reason: at startup the
server's isolation self-test checks that agent processes cannot connect to the database without
the password.

## Compose without the bundled `postgres` service

To run ARTEX against an external PostgreSQL server with Docker Compose, edit `docker-compose.yml`:

1. Remove the `postgres` service and the `pgdata` entry under the top-level `volumes:`.
2. In the `artex` service, remove `postgres` from `depends_on` (keep `artex-runner`).
3. In the `artex` service's `environment`, point the `ARTEX_PG_*` variables at your database.
   Leave the rest of the service (build, networks, volumes, the other variables) as it is.

```yaml
services:
  artex:
    # build:, image:, networks:, volumes: ... unchanged
    depends_on:
      artex-runner:
        condition: service_healthy
    environment:
      # Option A: individual parts (recommended; percent-encodes special characters)
      ARTEX_PG_HOST: ${ARTEX_PG_HOST:?Set ARTEX_PG_HOST in .env}
      ARTEX_PG_PORT: ${ARTEX_PG_PORT:-5432}
      ARTEX_PG_USER: ${ARTEX_PG_USER:-artex}
      ARTEX_PG_PASSWORD: ${ARTEX_PG_PASSWORD:?Set ARTEX_PG_PASSWORD in .env}
      ARTEX_PG_DBNAME: ${ARTEX_PG_DBNAME:-artex}
      ARTEX_PG_SSLMODE: ${ARTEX_PG_SSLMODE:-require}
      # Option B: full DSN (overrides ARTEX_PG_* when set)
      # ARTEX_PG_DSN: ${ARTEX_PG_DSN}
      # ... the other variables unchanged
```

`POSTGRES_PASSWORD` is then no longer needed in `.env`; set `ARTEX_PG_HOST`, `ARTEX_PG_PASSWORD`
and the other parts there instead. For a database on the Docker host itself, the `artex` service
already maps `host.docker.internal` to the host gateway.

> [!NOTE]
> **Upstream snippet**
> [Upstream's README](https://github.com/BaaRai/ARTEX/blob/521e0121694664128d6d6bde0832a51fe9b12a84/README.md#external-postgresql) showed a stand-alone `artex` service using the prebuilt
> `ghcr.io/baarai/artex` image. That image does not contain this fork's Claude subscription bridge,
> and a service without the runner networks cannot start sandboxed tasks, so this page edits the
> checkout's own `docker-compose.yml` instead.

`scripts/backup.sh` dumps the database through the bundled `postgres` service. With an external
server, back it up with your own `pg_dump` (or the provider's snapshots), and keep backing up
`keys/` and `data/` as described in [Backups](backups-and-updates.md#backups).

## Local disk usage (`data/`)

Moving PostgreSQL to an external host does **not** move the runtime `data/` directory off local
disk; traffic blobs, transcripts, task files and local archives still live there. See
[Local disk usage](configuration.md#local-disk-usage-data).
