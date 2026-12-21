// The site's table of contents. Every published page is listed here exactly
// once, in sidebar order, with the repository file it is built from.
//
// - `src` is a path relative to the repository root. A sibling `<name>.zh.md`
//   is published as the Simplified Chinese version of the same page; a page
//   without one falls back to English on the Chinese site.
// - `slug` is the page's URL path under its section. It defaults to the file
//   name without `.md` (`index` is the section's landing page).
// - `badge` marks a page in the sidebar (used for the design archive's status).
// - `generated: true` pages are written by scripts/generate-*.mjs during sync.
// - `origin` says who wrote the page, and sync-docs.mjs ends it with a matching
//   credit: "upstream" (BaaRai/ARTEX, unchanged), "upstream-readme" (adapted from
//   the upstream README), "cos7" (written for cos7/ARTEX-claude-bughunter),
//   "cos7-translated" (translated from cos7's Chinese original) or "fork" (this
//   fork; no note).
//
// A Markdown file under docs/ that is not listed here fails `npm run check`, so
// a page added by an upstream merge is noticed and filed into a section.

export const sections = [
  {
    dir: "getting-started",
    label: { en: "Getting started", "zh-CN": "入门" },
    items: [
      { src: "docs/getting-started/overview.md", origin: "fork" },
      { src: "docs/getting-started/quick-start.md", origin: "fork" },
      { src: "docs/getting-started/install.md", origin: "cos7" },
      { src: "docs/getting-started/bug-bounty-setup.md", origin: "fork" },
      { src: "docs/getting-started/how-it-works.md", origin: "upstream-readme" },
      { src: "docs/getting-started/features.md", origin: "upstream-readme" },
    ],
  },
  {
    dir: "claude-oauth",
    label: { en: "Claude subscription bridge", "zh-CN": "Claude 订阅桥接" },
    items: [
      { src: "docs/claude-oauth/index.md", origin: "cos7" },
      { src: "docs/claude-oauth/design.md", origin: "cos7-translated" },
      { src: "docs/claude-oauth/implementation-notes.md", origin: "cos7-translated" },
      { src: "sidecar/claude-bridge/PROTOCOL.md", slug: "protocol", origin: "cos7" },
    ],
  },
  {
    dir: "guides",
    label: { en: "User guides", "zh-CN": "使用指南" },
    items: [
      { src: "docs/guides/external-surface-methodology.md", origin: "upstream" },
      { src: "scripts/submission_review/README.md", slug: "submission-review", origin: "upstream" },
      { src: "docs/guides/network-access.md", origin: "upstream" },
      { src: "docs/guides/identity-diff.md", origin: "upstream" },
      { src: "docs/guides/vulnerability-traffic-evidence.md", origin: "upstream" },
      { src: "docs/guides/operator-advisory-review.md", origin: "upstream" },
      { src: "docs/guides/scanner-user-agent.md", origin: "upstream" },
      { src: "sidequestion/README.md", slug: "side-questions", origin: "upstream" },
      { src: "docs/guides/chat-bridge.md", origin: "upstream" },
      { src: "docs/guides/mcp-server.md", origin: "upstream" },
      { src: "docs/guides/dreamer-settings.md", origin: "upstream" },
      { src: "docs/guides/dreamer-background.md", origin: "upstream" },
      { src: "docs/guides/ghidra.md", origin: "upstream" },
      { src: "docs/guides/world-model.md", origin: "upstream" },
      { src: "jepa_service/README.md", slug: "world-model-service", origin: "upstream" },
      { src: "docs/guides/vedas-catalog.md", origin: "upstream" },
    ],
  },
  {
    dir: "traffic",
    label: { en: "Traffic capture", "zh-CN": "流量捕获" },
    items: [
      { src: "docs/traffic/har.md", origin: "upstream" },
      { src: "docs/traffic/rewrite-rules.md", origin: "upstream" },
      { src: "docs/traffic/tamper-hooks.md", origin: "upstream" },
      { src: "docs/traffic/socks5.md", origin: "upstream" },
      { src: "docs/traffic/socks5-udp.md", origin: "upstream" },
      { src: "docs/traffic/transparent.md", origin: "upstream" },
    ],
  },
  {
    dir: "security",
    label: { en: "Security and isolation", "zh-CN": "安全与隔离" },
    items: [
      { src: "SECURITY.md", slug: "policy", origin: "upstream" },
      { src: "docs/security/security-review-2026-12.md", origin: "fork" },
      { src: "docs/security/norma-review-2026-12.md", origin: "fork" },
      { src: "docs/security/hardening-changes.md", origin: "fork" },
      { src: "docs/security/sandbox.md", origin: "upstream" },
      { src: "docs/security/landlock.md", origin: "upstream" },
      { src: "docs/security/mcp-containers.md", origin: "upstream" },
      { src: "docs/security/runtime-script-targets.md", origin: "upstream" },
      { src: "docs/security/managed-execution-scope-and-audit.md", origin: "upstream" },
      { src: "deploy/egress-guard/README.md", slug: "egress-guard", origin: "upstream" },
      { src: "hardening/README.md", slug: "third-party-code-approval", origin: "upstream" },
    ],
  },
  {
    dir: "operations",
    label: { en: "Deployment and operations", "zh-CN": "部署与运维" },
    items: [
      { src: "docs/operations/index.md", origin: "upstream" },
      { src: "docs/operations/configuration.md", origin: "upstream-readme" },
      { src: "docs/operations/external-postgres.md", origin: "upstream-readme" },
      { src: "docs/operations/reverse-proxy.md", origin: "upstream-readme" },
      { src: "docs/operations/backups-and-updates.md", origin: "upstream-readme" },
      { src: "docs/operations/troubleshooting.md", origin: "upstream-readme" },
      { src: "docs/operations/systemd.md", origin: "upstream" },
      { src: "docs/operations/local-models.md", origin: "upstream" },
      { src: "docs/operations/provider-cache-affinity.md", origin: "upstream" },
      { src: "docs/operations/task-archive-storage.md", origin: "upstream" },
      { src: "docs/operations/context-telemetry.md", origin: "upstream" },
      { src: "scripts/sql/README.md", slug: "online-indexes", origin: "upstream" },
    ],
  },
  {
    dir: "agent",
    label: { en: "Agent capabilities", "zh-CN": "Agent 能力" },
    items: [
      { src: "skills", slug: "skills", generated: true, origin: "fork" },
      { src: "knowledge/README.md", slug: "knowledge-pack", origin: "upstream" },
      { src: "wordlists/README.md", slug: "wordlists", origin: "upstream" },
    ],
  },
  {
    dir: "reference",
    label: { en: "Reference", "zh-CN": "参考" },
    items: [
      { src: ".env.example", slug: "environment", generated: true, origin: "fork" },
      { src: "docs/reference/fork-vs-upstream.md", origin: "fork" },
      { src: "docs/reference/credits.md", origin: "fork" },
      { src: "docs/reference/legal.md", origin: "upstream-readme" },
      { src: "CHANGELOG.md", slug: "changelog", origin: "upstream" },
    ],
  },
  {
    dir: "development",
    label: { en: "Development", "zh-CN": "开发" },
    items: [
      { src: "docs/development/architecture.md", origin: "upstream" },
      { src: "CONTRIBUTING.md", slug: "contributing", origin: "upstream" },
      { src: "docs/development/go-test-isolation.md", origin: "upstream" },
      { src: "docs/development/browser-navigation.md", origin: "upstream" },
      { src: "docs/development/xbow-benchmark.md", origin: "upstream" },
      { src: "scripts/benchmark/README.md", slug: "benchmark", origin: "upstream" },
      { src: "sidequestion/CONTEXT_BUDGET.md", slug: "side-question-context-budget", origin: "upstream" },
    ],
  },
  {
    dir: "archive",
    label: { en: "Design archive", "zh-CN": "设计档案" },
    items: [
      { src: "docs/archive/index.md", origin: "fork" },
      { src: "docs/archive/rsi.md", badge: { text: "Shadow mode", variant: "note" }, origin: "upstream" },
      { src: "docs/archive/rsi-lessons.md", badge: { text: "Shadow mode", variant: "note" }, origin: "upstream" },
      { src: "docs/archive/dreamer-proposal.md", badge: { text: "Superseded", variant: "caution" }, origin: "upstream" },
      { src: "docs/archive/bubblewrap-backend-plan.md", badge: { text: "Superseded", variant: "caution" }, origin: "upstream" },
      { src: "docs/archive/sandbox-runtime-evaluation.md", badge: { text: "Decision record", variant: "default" }, origin: "upstream" },
      { src: "docs/archive/ai-pr-review-technology.md", badge: { text: "Research", variant: "tip" }, origin: "upstream" },
      { src: "sidequestion/VALIDATION.md", slug: "side-question-validation", badge: { text: "Record", variant: "default" }, origin: "upstream" },
    ],
  },
];

// Files under docs/ that are deliberately not pages: fixtures that tests read,
// diagram sources, and internal production material.
export const unpublished = [
  "docs/examples/**",
  "docs/claude-oauth/diagrams/**",
  "docs/archive/install-video-script.md",
];

// Static files the pages link to, copied as-is into the site.
export const assets = ["docs/claude-oauth/diagrams/*.svg", "docs/assets/screenshots/*.png"];

// The projects this fork builds on, credited on every page that comes from them.
export const upstreams = {
  artex: { name: "BaaRai/ARTEX", url: "https://github.com/BaaRai/ARTEX", readmeAt: "521e0121694664128d6d6bde0832a51fe9b12a84" },
  bridge: { name: "cos7/ARTEX-claude-bughunter", url: "https://github.com/cos7/ARTEX-claude-bughunter", author: "cos7", authorUrl: "https://github.com/cos7" },
  original: { author: "Autumn-27", authorUrl: "https://github.com/Autumn-27" },
};

export const repo = {
  owner: "hannesgao",
  name: "ARTEX-claude-bughunter-kai",
  branch: "main",
};
