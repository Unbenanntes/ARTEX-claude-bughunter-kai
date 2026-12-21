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
//
// A Markdown file under docs/ that is not listed here fails `npm run check`, so
// a page added by an upstream merge is noticed and filed into a section.

export const sections = [
  {
    dir: "getting-started",
    label: { en: "Getting started", "zh-CN": "入门" },
    items: [
      { src: "docs/getting-started/overview.md" },
      { src: "docs/getting-started/quick-start.md" },
      { src: "docs/getting-started/install.md" },
      { src: "docs/getting-started/bug-bounty-setup.md" },
      { src: "docs/getting-started/how-it-works.md" },
      { src: "docs/getting-started/features.md" },
    ],
  },
  {
    dir: "claude-oauth",
    label: { en: "Claude subscription bridge", "zh-CN": "Claude 订阅桥接" },
    items: [
      { src: "docs/claude-oauth/index.md" },
      { src: "docs/claude-oauth/design.md" },
      { src: "docs/claude-oauth/implementation-notes.md" },
      { src: "sidecar/claude-bridge/PROTOCOL.md", slug: "protocol" },
    ],
  },
  {
    dir: "guides",
    label: { en: "User guides", "zh-CN": "使用指南" },
    items: [
      { src: "docs/guides/external-surface-methodology.md" },
      { src: "scripts/submission_review/README.md", slug: "submission-review" },
      { src: "docs/guides/network-access.md" },
      { src: "docs/guides/identity-diff.md" },
      { src: "docs/guides/vulnerability-traffic-evidence.md" },
      { src: "docs/guides/operator-advisory-review.md" },
      { src: "docs/guides/scanner-user-agent.md" },
      { src: "sidequestion/README.md", slug: "side-questions" },
      { src: "docs/guides/chat-bridge.md" },
      { src: "docs/guides/mcp-server.md" },
      { src: "docs/guides/dreamer-settings.md" },
      { src: "docs/guides/dreamer-background.md" },
      { src: "docs/guides/ghidra.md" },
      { src: "docs/guides/world-model.md" },
      { src: "jepa_service/README.md", slug: "world-model-service" },
      { src: "docs/guides/vedas-catalog.md" },
    ],
  },
  {
    dir: "traffic",
    label: { en: "Traffic capture", "zh-CN": "流量捕获" },
    items: [
      { src: "docs/traffic/har.md" },
      { src: "docs/traffic/rewrite-rules.md" },
      { src: "docs/traffic/tamper-hooks.md" },
      { src: "docs/traffic/socks5.md" },
      { src: "docs/traffic/socks5-udp.md" },
      { src: "docs/traffic/transparent.md" },
    ],
  },
  {
    dir: "security",
    label: { en: "Security and isolation", "zh-CN": "安全与隔离" },
    items: [
      { src: "SECURITY.md", slug: "policy" },
      { src: "docs/security/security-review-2026-12.md" },
      { src: "docs/security/hardening-changes.md" },
      { src: "docs/security/sandbox.md" },
      { src: "docs/security/landlock.md" },
      { src: "docs/security/mcp-containers.md" },
      { src: "docs/security/runtime-script-targets.md" },
      { src: "docs/security/managed-execution-scope-and-audit.md" },
      { src: "egress-guard/README.md", slug: "egress-guard" },
      { src: "hardening/README.md", slug: "third-party-code-approval" },
    ],
  },
  {
    dir: "operations",
    label: { en: "Deployment and operations", "zh-CN": "部署与运维" },
    items: [
      { src: "docs/operations/index.md" },
      { src: "docs/operations/configuration.md" },
      { src: "docs/operations/external-postgres.md" },
      { src: "docs/operations/reverse-proxy.md" },
      { src: "docs/operations/backups-and-updates.md" },
      { src: "docs/operations/troubleshooting.md" },
      { src: "docs/operations/systemd.md" },
      { src: "docs/operations/local-models.md" },
      { src: "docs/operations/provider-cache-affinity.md" },
      { src: "docs/operations/task-archive-storage.md" },
      { src: "docs/operations/context-telemetry.md" },
      { src: "scripts/sql/README.md", slug: "online-indexes" },
    ],
  },
  {
    dir: "agent",
    label: { en: "Agent capabilities", "zh-CN": "Agent 能力" },
    items: [
      { src: "skills", slug: "skills", generated: true },
      { src: "knowledge/README.md", slug: "knowledge-pack" },
      { src: "wordlists/README.md", slug: "wordlists" },
    ],
  },
  {
    dir: "reference",
    label: { en: "Reference", "zh-CN": "参考" },
    items: [
      { src: ".env.example", slug: "environment", generated: true },
      { src: "docs/reference/fork-vs-upstream.md" },
      { src: "docs/reference/legal.md" },
      { src: "CHANGELOG.md", slug: "changelog" },
    ],
  },
  {
    dir: "development",
    label: { en: "Development", "zh-CN": "开发" },
    items: [
      { src: "docs/development/architecture.md" },
      { src: "CONTRIBUTING.md", slug: "contributing" },
      { src: "docs/development/go-test-isolation.md" },
      { src: "docs/development/browser-navigation.md" },
      { src: "docs/development/xbow-benchmark.md" },
      { src: "scripts/benchmark/README.md", slug: "benchmark" },
      { src: "sidequestion/CONTEXT_BUDGET.md", slug: "side-question-context-budget" },
    ],
  },
  {
    dir: "archive",
    label: { en: "Design archive", "zh-CN": "设计档案" },
    items: [
      { src: "docs/archive/index.md" },
      { src: "docs/archive/rsi.md", badge: { text: "Shadow mode", variant: "note" } },
      { src: "docs/archive/rsi-lessons.md", badge: { text: "Shadow mode", variant: "note" } },
      { src: "docs/archive/dreamer-proposal.md", badge: { text: "Superseded", variant: "caution" } },
      { src: "docs/archive/bubblewrap-backend-plan.md", badge: { text: "Superseded", variant: "caution" } },
      { src: "docs/archive/sandbox-runtime-evaluation.md", badge: { text: "Decision record", variant: "default" } },
      { src: "docs/archive/ai-pr-review-technology.md", badge: { text: "Research", variant: "tip" } },
      { src: "sidequestion/VALIDATION.md", slug: "side-question-validation", badge: { text: "Record", variant: "default" } },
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
export const assets = ["docs/claude-oauth/diagrams/*.svg", "screenshots/*.png"];

export const repo = {
  owner: "hannesgao",
  name: "ARTEX-claude-bughunter-kai",
  branch: "main",
};
