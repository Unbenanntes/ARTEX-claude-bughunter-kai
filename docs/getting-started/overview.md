# Overview

ARTEX is a self-hosted, LLM-driven penetration testing platform. A planner splits a goal into intents, workers execute them with real tools inside per-task containers, and the results are written back into two linked graphs: one for what is known about the target, one for how the test is progressing. Every finding can carry the captured request and response that prove it, and every autonomous action passes through scope rules, approval gates and budgets. See [How it works](how-it-works.md) for the loop and [Features](features.md) for everything around it.

> [!WARNING]
> **Authorized testing only**
> ARTEX runs real offensive tools against real systems. Point it only at systems you own or have explicit, written permission to test, and stay inside the scope of that permission. See [License and disclaimer](../reference/legal.md).

## What this fork adds

This repository is a fork of [cos7/ARTEX-claude-bughunter](https://github.com/cos7/ARTEX-claude-bughunter), by [cos7](https://github.com/cos7), which builds on [ARTEX](https://github.com/BaaRai/ARTEX) (created by [Autumn-27](https://github.com/Autumn-27), maintained by BaaRai and contributors). Upstream ARTEX sends every model call through a pay-per-token API key. This fork adds one LLM format, `claude-oauth`, so ARTEX can run on a personal Claude subscription instead:

- **Claude subscription bridge.** The planner, workers, main agent and chat can run on a token from `claude setup-token`. Subscription tokens only work through the Claude Code binary, so the Go server talks over stdio (JSON Lines) to a Node.js sidecar that runs the [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) and the stock `claude` CLI. Claude Code's built-in tools are turned off; the model only sees ARTEX's own tools, and every command still runs in ARTEX's sandbox.
- **Quota waits instead of failover.** When a usage window reaches 90%, runs out, or starts billing paid extra usage, tasks pause after the current turn, freeze their timeout clock, and resume by themselves when the window resets. Work on a subscription profile never fails over to a paid API profile.
- **Usage panel.** The dashboard shows each token's five-hour and weekly window usage, read passively from the rate-limit events that come with normal responses.

Tools, container sandboxes, approvals, traffic capture and everything else above the model layer are the same as upstream. Standard API-key profiles keep working. The full description is in [Running ARTEX on a Claude subscription](../claude-oauth/index.md); what else differs from upstream is listed in [Fork vs. upstream](../reference/fork-vs-upstream.md).

![Bridge deployment view: the artex container holds the panel, the claude-bridge sidecar and the Claude Code CLI; the runner, per-task workers and egress proxies, and PostgreSQL run alongside it in Docker](../claude-oauth/diagrams/bridge-deployment.svg)

> [!NOTE]
> Check Anthropic's [legal and compliance page](https://code.claude.com/docs/en/legal-and-compliance) and your plan's terms before running ARTEX on subscription login. If in doubt, use an API-key profile.

## Who it is for

- **Bug bounty hunters and pentesters** who want an autonomous agent working through a program's scope, with every finding tied to the traffic that proves it, and who would rather spend an existing Claude subscription than API credit.
- **Security teams** that want a self-hosted, auditable agent: one Go binary with the web UI embedded, PostgreSQL, Docker sandboxes, approvals and budgets, with no third-party service in the loop besides the model provider.
- **Researchers and contributors** interested in agent orchestration, sandboxing or the bridge itself. The bridge's [design](../claude-oauth/design.md) and [wire protocol](../../sidecar/claude-bridge/PROTOCOL.md) are documented.

ARTEX is a self-hosted tool for one operator or a small team. It is not a hosted service, and the subscription bridge is meant for running your own subscription, not for sharing it with other users.

## Where to go next

- [Quick start](quick-start.md): build and start the stack with Docker Compose, log in, and connect a Claude subscription.
- [Bug bounty setup](bug-bounty-setup.md): scope, approvals, rate limits and evidence settings to review before your first real target.
- [Install guide](install.md): every install method, Docker Desktop, source builds and troubleshooting.
- [Sandbox](../security/sandbox.md): how commands are isolated, and what the isolation does and does not protect.
- [Environment reference](../../.env.example): every setting in `.env`.
