<div align="center">

<img src="web/public/logo.svg" width="84" alt="ARTEX logo" />

# ARTEX-claude-bughunter-kai

Run [ARTEX](https://github.com/BaaRai/ARTEX) on a personal Claude subscription instead of a pay-per-token API key. *Kai* (改, "modified") marks this hardened and documented fork.

**[Documentation](https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/)** · [中文文档](https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/zh-cn/) · [简体中文 README](README.zh.md) · [Upstream ARTEX](https://github.com/BaaRai/ARTEX)

</div>

---

[ARTEX](https://github.com/BaaRai/ARTEX) is a self-hosted multi-agent pentest platform: a planner splits a goal into intents, workers run real tools in per-task containers, and every finding stays tied to the traffic that proves it. Upstream sends every LLM call through an API key. This fork adds a `claude-oauth` format so the planner, workers, main agent and chat can run on a `claude setup-token` credential instead, billing usage against your Claude subscription's 5-hour and weekly windows. Go talks over stdio JSON Lines to a Node.js sidecar running the [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) and the stock `claude` CLI; Claude Code's built-in tools are off, and every command still runs in ARTEX's sandbox. When a usage window nears its limit, tasks pause and resume after the reset instead of failing over to paid API profiles.

![Bridge deployment view](docs/claude-oauth/diagrams/bridge-deployment.svg)

This repository is [Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai), a fork of [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter), which built the Claude subscription bridge on top of [BaaRai/ARTEX](https://github.com/BaaRai/ARTEX).

> Check Anthropic's [legal and compliance page](https://code.claude.com/docs/en/legal-and-compliance) and your plan's terms before using subscription login this way. Standard API-key profiles still work as usual.

## Quick start

Requires Docker (Compose v2 and Buildx), plus the Claude Code CLI on any machine with a browser to generate a token.

```bash
git clone https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai.git
cd ARTEX-claude-bughunter-kai
cp .env.example .env
# Edit .env: set POSTGRES_PASSWORD (openssl rand -hex 24) and ARTEX_RUNNER_TOKEN (openssl rand -hex 32)

docker compose build artex artex-runner
docker compose --profile build-only build artex-worker artex-egress-proxy
docker compose up -d
```

On Docker Desktop (Windows / macOS), start with `docker compose -f docker-compose.yml -f deploy/compose/desktop.yml up -d` and keep both `-f` flags on later compose commands.

Then:

1. Run `docker compose logs artex | grep -i "setup token"`, open `http://localhost:8787`, and set your password.
2. Run `claude setup-token` on a machine with a browser and copy the `sk-ant-oat01-...` token.
3. Go to **LLM → Model profiles → Create**, select **Claude OAuth**, paste the token, run **Test connection**, and click **Set as active** on the profile card.

Build from this checkout: upstream's GHCR images and release binaries do not contain the bridge. The full walkthrough is in [Quick start](docs/getting-started/quick-start.md); read [Bug bounty setup](docs/getting-started/bug-bounty-setup.md) before your first real target.

## Documentation

The docs site is at **https://unbenanntes.github.io/ARTEX-claude-bughunter-kai/**. The same pages are in [`docs/`](docs/):

- Getting started: [Overview](docs/getting-started/overview.md) · [Quick start](docs/getting-started/quick-start.md) · [Install guide](docs/getting-started/install.md) · [Bug bounty setup](docs/getting-started/bug-bounty-setup.md) · [How it works](docs/getting-started/how-it-works.md) · [Features](docs/getting-started/features.md)
- Claude subscription bridge: [Usage guide](docs/claude-oauth/index.md) · [Design](docs/claude-oauth/design.md) · [Implementation notes](docs/claude-oauth/implementation-notes.md) · [Sidecar protocol](sidecar/claude-bridge/PROTOCOL.md)
- Security: [Sandbox](docs/security/sandbox.md) · [Security policy](SECURITY.md) · [Security hardening changes](docs/security/hardening-changes.md)
- Operations: [Operations](docs/operations/index.md) · [Configuration](docs/operations/configuration.md) · [Backups and updates](docs/operations/backups-and-updates.md) · [Troubleshooting](docs/operations/troubleshooting.md)
- Reference: [Environment variables](.env.example) · [Fork vs. upstream](docs/reference/fork-vs-upstream.md) · [License and disclaimer](docs/reference/legal.md) · [Changelog](CHANGELOG.md)

## Code layout

Bridge changes live in `agent/claude_bridge*.go`, `sidecar/claude-bridge/` (wire protocol in [PROTOCOL.md](sidecar/claude-bridge/PROTOCOL.md)), `server/task_llm_wait.go`, and `server/claude_usage.go`. Fork database migrations sit in `db/migrations_fork/` under their own tracking table so upstream merges do not collide on migration numbers. The documentation site is built from `docs/` by `site/` (Astro Starlight). For ARTEX itself, see [Architecture](docs/development/architecture.md), [Sandbox](docs/security/sandbox.md), and [Operations](docs/operations/index.md); for everything this fork changes, see [Fork vs. upstream](docs/reference/fork-vs-upstream.md).

## Credits

- [**ARTEX**](https://github.com/BaaRai/ARTEX): the platform itself, originally created by [Autumn-27](https://github.com/Autumn-27) and maintained by [BaaRai](https://github.com/BaaRai) and [contributors](https://github.com/BaaRai/ARTEX/graphs/contributors). Nearly everything here comes from it.
- [**cos7/ARTEX-claude-bughunter**](https://github.com/cos7/ARTEX-claude-bughunter): the Claude subscription bridge (sidecar, provider, quota holds, usage panel) by [cos7](https://github.com/cos7). This repository is a fork of it.

See [Credits](docs/reference/credits.md) for details.

## License

AGPL-3.0 ([LICENSE](LICENSE)), as upstream ARTEX. Test only systems you own or have explicit authorization to test.
