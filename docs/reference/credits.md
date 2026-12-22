# Credits

ARTEX-claude-bughunter-kai stands on the work of two projects upstream of it.
Almost everything in it, from the planner and workers to the sandbox and the
traffic capture, was written there. This page says who built what.

## ARTEX

[**BaaRai/ARTEX**](https://github.com/BaaRai/ARTEX) is the self-hosted multi-agent
penetration testing platform this repository is built on. It was originally created by
[Autumn-27](https://github.com/Autumn-27), and [BaaRai](https://github.com/BaaRai)
maintains it as an open community project with
[many contributors](https://github.com/BaaRai/ARTEX/graphs/contributors).

From ARTEX come the engine (planner, workers, exploration and asset graphs), the
tools and skills, the container sandbox and egress proxy, approvals and intercept
rules, traffic capture and evidence, the web console, and most of this
documentation. The agent loop library, [Norma](https://github.com/BaaRai/Norma), is
also theirs. ARTEX is licensed under the
[GNU AGPL-3.0](https://github.com/BaaRai/ARTEX/blob/main/LICENSE).

Pages on this site that come from ARTEX end with a note that links back to it.

## The Claude subscription bridge

[**cos7/ARTEX-claude-bughunter**](https://github.com/cos7/ARTEX-claude-bughunter), by
[cos7](https://github.com/cos7), added the `claude-oauth` format that runs ARTEX on a
personal Claude subscription. That work includes:

- the Node.js sidecar that drives the Claude Agent SDK, and its wire protocol;
- the Go provider: history hashing, session rebuilds and the refusal handling;
- quota holds that pause tasks when a usage window runs low;
- the dashboard usage panel and the profile UI;
- the bridge documentation, design notes and diagrams.

This repository is a fork of cos7's, and it follows cos7's main branch, which in turn
merges ARTEX regularly.

## This fork

[Unbenanntes/ARTEX-claude-bughunter-kai](https://github.com/Unbenanntes/ARTEX-claude-bughunter-kai)
adds the following on top of those two projects:

- the [December 2026 security review](../security/security-review-2026-12.md);
- the [hardening changes](../security/hardening-changes.md) that followed from it;
- this documentation site, with the reorganized docs, the restored upstream README
  pages, the bug bounty setup guide and the Chinese translations.

*Kai* (改) means "modified".

## Built with

- The [Claude Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview) and
  Claude Code by Anthropic, which the bridge runs.
- [Astro](https://astro.build) and [Starlight](https://starlight.astro.build), which
  build this site, and [Mermaid](https://mermaid.js.org) for its diagrams.
- The open source security tools ARTEX bundles, credited in the upstream
  [references and prior art](legal.md#references-and-prior-art).

## License

This fork is distributed under the same AGPL-3.0 license as ARTEX. See
[License and disclaimer](legal.md) for the terms, permitted use and the obligations
that come with modifying and running it.
