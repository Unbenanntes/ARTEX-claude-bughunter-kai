# Design archive

This section keeps design proposals, research notes, decision records, validation records and superseded plans. They are kept for history: to explain why ARTEX looks the way it does, and so that links from old issues and pull requests keep working. All of them were written for upstream [ARTEX](https://github.com/BaaRai/ARTEX) by its maintainers and contributors.

> [!WARNING]
> Pages in the archive describe what was proposed, measured or decided at the time they were written, not how ARTEX behaves today. Where a page and the user guides disagree, the guides are right. Each page's status below says how it relates to the current code.

| Page | Status | Summary |
|---|---|---|
| [Recursive self-improvement in ARTEX](rsi.md) | Contract for future work. Only measurement and shadow memory exist; the harness-optimization loop is not built | The three improvement loops (within a task, across tasks, on the harness) and the rules any future harness-editing loop must meet: benchmark-only adoption, owner approval, immutable safety surfaces, rollback. |
| [RSI lessons (shadow mode)](rsi-lessons.md) | Implemented, off by default (`ARTEX_RSI_LESSONS=off\|shadow\|inject`) | Evidence-gated lessons extracted from closed tasks: admission rules, extraction and backfill, how lessons are selected, and how `inject` mode appends them to planner and worker prompts. |
| [Proposal: Dreamer for background memory consolidation](dreamer-proposal.md) | Superseded by the [current Dreamer behaviour](../guides/dreamer-background.md) | The original display-only proposal (#1255): candidate memories stored apart from the task graph, never fed to the planner, and the planned split into storage, background processing and an opt-in switch. |
| [Execution backend decision: Docker supersedes the bubblewrap plan](bubblewrap-backend-plan.md) | Superseded by the Docker backend (reconciled 2026-12-02) | Why the planned Go/bubblewrap execution backend was dropped in favour of hardening the Docker runner upstream already ships, and which parts of the old requirements Docker does and does not cover. |
| [Sandbox runtime evaluation](sandbox-runtime-evaluation.md) | Decision record (reconciled 2026-12-02). Current backend: Docker | Summary of the 2026-11-27 comparison of SRT, bubblewrap and other runtimes, and why its selection was withdrawn once upstream's Docker architecture landed. |
| [AI PR review: analysis and ARTEX integration plan](ai-pr-review-technology.md) | Research and design (2026-10-22); not implemented | A reconstruction of a commercial AI pull-request security review pipeline (scan gating, context, taint and LLM discovery, validation, triage, GitHub checks) and a blueprint for building the same in ARTEX. |
| [`/btw` validation record](../../sidequestion/VALIDATION.md) | Record (2026-09-10) | The engineering checks and live-model tests run when side questions (`/btw`) were added: snapshot isolation, concurrency, persistence across restarts, and usage accounting. |
