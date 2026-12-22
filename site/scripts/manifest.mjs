// The site's table of contents. Every published page is listed here exactly
// once, in sidebar order, with the repository file it is built from.
//
// Sections are ordered by the reader's journey: start, use, secure, operate,
// look up, develop, and finally the design archive. A section's `dir` is the
// URL prefix of its pages; `collapsed: true` folds it in the sidebar until the
// reader opens it (or is on one of its pages).
//
// A section's `items` are pages and, where a section is long, sub-groups:
// `{ group: { en, "zh-CN" }, items: [pages] }`. Sub-groups only shape the
// sidebar; the URL of a page does not depend on its group, so pages can move
// between groups without breaking links.
//
// Each page:
// - `src` is a path relative to the repository root. A sibling `<name>.zh.md`
//   is published as the Simplified Chinese version of the same page; a page
//   without one falls back to English on the Chinese site.
// - `slug` is the page's URL path under its section. It defaults to the file
//   name without `.md` (`index` is the section's landing page).
// - `label` is the short sidebar label in both languages; the page keeps its
//   full title as its heading. Without a label the sidebar shows the title.
// - `badge` marks a page in the sidebar (used for the design archive's status);
//   its `text` may be `{ en, "zh-CN" }`.
// - `generated: true` pages are written by scripts/generate-*.mjs during sync.
// - `origin` says who wrote the page, and sync-docs.mjs ends it with a matching
//   credit: "upstream" (BaaRai/ARTEX, unchanged), "upstream-readme" (adapted from
//   the upstream README), "cos7" (written for cos7/ARTEX-claude-bughunter),
//   "cos7-translated" (translated from cos7's Chinese original) or "fork" (this
//   fork; no note).
//
// A Markdown file under docs/ that is not listed here fails `npm run check`, so
// a page added by an upstream merge is noticed and filed into a section.

const l = (en, zh) => ({ en, "zh-CN": zh });
const status = {
  shadow: { text: l("Shadow mode", "影子模式"), variant: "note" },
  superseded: { text: l("Superseded", "已取代"), variant: "caution" },
  decision: { text: l("Decision record", "决策记录"), variant: "default" },
  research: { text: l("Research", "调研"), variant: "tip" },
  record: { text: l("Record", "记录"), variant: "default" },
};

export const sections = [
  {
    dir: "getting-started",
    label: l("Getting started", "入门"),
    items: [
      { src: "docs/getting-started/overview.md", label: l("Overview", "概览"), origin: "fork" },
      { src: "docs/getting-started/how-it-works.md", label: l("How it works", "工作原理"), origin: "upstream-readme" },
      { src: "docs/getting-started/features.md", label: l("Features", "功能一览"), origin: "upstream-readme" },
      { src: "docs/getting-started/quick-start.md", label: l("Quick start", "快速开始"), origin: "fork" },
      { src: "docs/getting-started/install.md", label: l("Installation", "安装"), origin: "cos7" },
      { src: "docs/getting-started/bug-bounty-setup.md", label: l("Bug bounty setup", "Bug bounty 安全配置"), origin: "fork" },
    ],
  },
  {
    dir: "claude-oauth",
    label: l("Claude subscription bridge", "Claude 订阅桥接"),
    items: [
      { src: "docs/claude-oauth/index.md", label: l("Usage guide", "使用说明"), origin: "cos7" },
      { src: "docs/claude-oauth/design.md", label: l("Architecture and design", "架构设计"), origin: "cos7-translated" },
      { src: "docs/claude-oauth/implementation-notes.md", label: l("Implementation notes", "实现笔记与状态"), origin: "cos7-translated" },
      { src: "sidecar/claude-bridge/PROTOCOL.md", slug: "protocol", label: l("Wire protocol (v5)", "通信协议（v5）"), origin: "cos7" },
    ],
  },
  {
    dir: "guides",
    label: l("User guides", "使用指南"),
    items: [
      {
        group: l("Methodology and reporting", "方法论与报告"),
        items: [
          { src: "docs/guides/external-surface-methodology.md", label: l("External attack-surface methodology", "外部攻击面方法论"), origin: "upstream" },
          { src: "docs/guides/identity-diff.md", label: l("Authorization-test diffing", "授权测试流量对比"), origin: "upstream" },
          { src: "docs/guides/vulnerability-traffic-evidence.md", label: l("Multi-traffic evidence", "多流量漏洞证据"), origin: "upstream" },
          { src: "docs/guides/operator-advisory-review.md", label: l("Advisory review", "安全公告审查"), origin: "upstream" },
          { src: "scripts/submission_review/README.md", slug: "submission-review", label: l("Pre-submission review", "提交前报告审查"), origin: "upstream" },
        ],
      },
      {
        group: l("Target access and tools", "目标访问与工具"),
        items: [
          { src: "docs/guides/network-access.md", label: l("Network access requests", "网络访问申请"), origin: "upstream" },
          { src: "docs/guides/scanner-user-agent.md", label: l("Scanner User-Agent", "扫描器 User-Agent"), origin: "upstream" },
          { src: "docs/guides/ghidra.md", label: l("Ghidra binary analysis", "Ghidra 二进制分析"), origin: "upstream" },
          { src: "docs/guides/vedas-catalog.md", label: l("Local VEDAS catalog", "本地 VEDAS 目录"), origin: "upstream" },
        ],
      },
      {
        group: l("Chat and integrations", "对话与集成"),
        items: [
          { src: "sidequestion/README.md", slug: "side-questions", label: l("Side questions (/btw)", "旁路提问（/btw）"), origin: "upstream" },
          { src: "docs/guides/chat-bridge.md", label: l("Chat bot bridge", "聊天机器人桥接"), origin: "upstream" },
          { src: "docs/guides/mcp-server.md", label: l("MCP stdio server", "MCP stdio 服务器"), origin: "upstream" },
        ],
      },
      {
        group: l("Optional services", "可选服务"),
        items: [
          { src: "docs/guides/dreamer-settings.md", label: l("Dreamer settings", "Dreamer 设置"), origin: "upstream" },
          { src: "docs/guides/dreamer-background.md", label: l("Dreamer background consolidation", "Dreamer 后台记忆整合"), origin: "upstream" },
          { src: "docs/guides/world-model.md", label: l("World model sidecar", "世界模型 sidecar"), origin: "upstream" },
          { src: "jepa_service/README.md", slug: "world-model-service", label: l("World model service", "世界模型服务"), origin: "upstream" },
        ],
      },
    ],
  },
  {
    dir: "traffic",
    label: l("Traffic capture", "流量捕获"),
    collapsed: true,
    items: [
      { src: "docs/traffic/har.md", label: l("HAR import and export", "HAR 导入与导出"), origin: "upstream" },
      { src: "docs/traffic/rewrite-rules.md", label: l("Rewrite rules", "改写规则"), origin: "upstream" },
      { src: "docs/traffic/tamper-hooks.md", label: l("Tamper hooks", "篡改钩子"), origin: "upstream" },
      { src: "docs/traffic/socks5.md", label: l("SOCKS5 TCP proxy", "SOCKS5 TCP 代理"), origin: "upstream" },
      { src: "docs/traffic/socks5-udp.md", label: l("SOCKS5 UDP", "SOCKS5 UDP"), origin: "upstream" },
      { src: "docs/traffic/transparent.md", label: l("Transparent TCP capture", "透明 TCP 捕获"), origin: "upstream" },
    ],
  },
  {
    dir: "agent",
    label: l("Agent capabilities", "Agent 能力"),
    collapsed: true,
    items: [
      { src: "skills", slug: "skills", generated: true, label: l("Skills catalog", "技能目录"), origin: "fork" },
      { src: "knowledge/README.md", slug: "knowledge-pack", label: l("Knowledge pack", "知识包"), origin: "upstream" },
      { src: "wordlists/README.md", slug: "wordlists", label: l("Wordlists", "内置字典"), origin: "upstream" },
    ],
  },
  {
    dir: "security",
    label: l("Security and isolation", "安全与隔离"),
    items: [
      {
        group: l("Policy and reviews", "策略与审查"),
        items: [
          { src: "SECURITY.md", slug: "policy", label: l("Security policy", "安全策略"), origin: "upstream" },
          { src: "docs/security/security-review-2026-12.md", label: l("Security review (Dec 2026)", "安全审查（2026 年 12 月）"), origin: "fork" },
          { src: "docs/security/norma-review-2026-12.md", label: l("Norma review (Dec 2026)", "Norma 审查（2026 年 12 月）"), origin: "fork" },
          { src: "docs/security/supplementary-review-2026-12.md", label: l("Supplementary review (Dec 2026)", "补充审查（2026 年 12 月）"), origin: "fork" },
          { src: "docs/security/hardening-changes.md", label: l("Hardening changes", "安全加固改动"), origin: "fork" },
        ],
      },
      {
        group: l("Isolation", "隔离机制"),
        items: [
          { src: "docs/security/sandbox.md", label: l("Sandbox", "沙箱"), origin: "upstream" },
          { src: "docs/security/landlock.md", label: l("Landlock filesystem policy", "Landlock 文件系统策略"), origin: "upstream" },
          { src: "docs/security/mcp-containers.md", label: l("MCP containers", "MCP 容器"), origin: "upstream" },
          { src: "deploy/egress-guard/README.md", slug: "egress-guard", label: l("Egress guard", "出站防护（egress-guard）"), origin: "upstream" },
        ],
      },
      {
        group: l("Scope and approvals", "范围与审批"),
        items: [
          { src: "docs/security/runtime-script-targets.md", label: l("Script target extraction", "脚本目标提取"), origin: "upstream" },
          { src: "docs/security/managed-execution-scope-and-audit.md", label: l("Execution scope and audit", "执行范围与访问审计"), origin: "upstream" },
          { src: "hardening/README.md", slug: "third-party-code-approval", label: l("Third-party code approval", "第三方代码审批"), origin: "upstream" },
        ],
      },
    ],
  },
  {
    dir: "operations",
    label: l("Deployment and operations", "部署与运维"),
    items: [
      { src: "docs/operations/index.md", label: l("Overview", "运维概览"), origin: "upstream" },
      {
        group: l("Deploy", "部署"),
        items: [
          { src: "docs/operations/configuration.md", label: l("Configuration", "配置"), origin: "upstream-readme" },
          { src: "docs/operations/reverse-proxy.md", label: l("Reverse proxy and HTTPS", "反向代理与 HTTPS"), origin: "upstream-readme" },
          { src: "docs/operations/external-postgres.md", label: l("External PostgreSQL", "外部 PostgreSQL"), origin: "upstream-readme" },
          { src: "docs/operations/systemd.md", label: l("systemd deployment", "systemd 部署"), origin: "upstream" },
        ],
      },
      {
        group: l("Maintain", "维护"),
        items: [
          { src: "docs/operations/backups-and-updates.md", label: l("Backups and updates", "备份与更新"), origin: "upstream-readme" },
          { src: "docs/operations/troubleshooting.md", label: l("Troubleshooting", "故障排查"), origin: "upstream-readme" },
          { src: "scripts/sql/README.md", slug: "online-indexes", label: l("Online task-query indexes", "在线任务查询索引"), origin: "upstream" },
          { src: "docs/operations/task-archive-storage.md", label: l("Task archive storage", "任务归档存储"), origin: "upstream" },
        ],
      },
      {
        group: l("Models and telemetry", "模型与遥测"),
        items: [
          { src: "docs/operations/local-models.md", label: l("Self-hosted models", "自托管模型"), origin: "upstream" },
          { src: "docs/operations/provider-cache-affinity.md", label: l("Provider cache affinity", "提供商缓存亲和"), origin: "upstream" },
          { src: "docs/operations/context-telemetry.md", label: l("Context size telemetry", "上下文大小遥测"), origin: "upstream" },
        ],
      },
    ],
  },
  {
    dir: "reference",
    label: l("Reference", "参考"),
    items: [
      { src: ".env.example", slug: "environment", generated: true, label: l("Environment variables", "环境变量"), origin: "fork" },
      { src: "docs/reference/fork-vs-upstream.md", label: l("Fork vs. upstream", "本分支与上游的差异"), origin: "fork" },
      { src: "CHANGELOG.md", slug: "changelog", label: l("Changelog", "更新日志"), origin: "upstream" },
      { src: "docs/reference/credits.md", label: l("Credits", "致谢"), origin: "fork" },
      { src: "docs/reference/legal.md", label: l("License and disclaimer", "许可证与免责声明"), origin: "upstream-readme" },
    ],
  },
  {
    dir: "development",
    label: l("Development", "开发"),
    collapsed: true,
    items: [
      { src: "docs/development/architecture.md", label: l("Architecture", "代码架构"), origin: "upstream" },
      { src: "CONTRIBUTING.md", slug: "contributing", label: l("Contributing", "贡献指南"), origin: "upstream" },
      { src: "docs/development/go-test-isolation.md", label: l("Go transport tests", "Go 传输与冷却测试"), origin: "upstream" },
      { src: "docs/development/browser-navigation.md", label: l("Browser navigation", "浏览器导航"), origin: "upstream" },
      { src: "sidequestion/CONTEXT_BUDGET.md", slug: "side-question-context-budget", label: l("Side questions: context budget", "旁路对话与上下文预算"), origin: "upstream" },
      {
        group: l("Benchmarks", "基准测试"),
        items: [
          { src: "docs/development/xbow-benchmark.md", label: l("XBOW benchmarks", "XBOW 基准测试"), origin: "upstream" },
          { src: "scripts/benchmark/README.md", slug: "benchmark", label: l("L3 benchmark", "L3 基准测试"), origin: "upstream" },
        ],
      },
    ],
  },
  {
    dir: "archive",
    label: l("Design archive", "设计档案"),
    collapsed: true,
    items: [
      { src: "docs/archive/index.md", label: l("About the archive", "关于设计档案"), origin: "fork" },
      { src: "docs/archive/rsi.md", label: l("Recursive self-improvement", "递归自我改进（RSI）"), badge: status.shadow, origin: "upstream" },
      { src: "docs/archive/rsi-lessons.md", label: l("RSI lessons", "RSI 经验"), badge: status.shadow, origin: "upstream" },
      { src: "docs/archive/dreamer-proposal.md", label: l("Dreamer proposal", "Dreamer 提案"), badge: status.superseded, origin: "upstream" },
      { src: "docs/archive/bubblewrap-backend-plan.md", label: l("Bubblewrap backend plan", "bubblewrap 后端计划"), badge: status.superseded, origin: "upstream" },
      { src: "docs/archive/sandbox-runtime-evaluation.md", label: l("Sandbox runtime evaluation", "沙箱运行时评估"), badge: status.decision, origin: "upstream" },
      { src: "docs/archive/ai-pr-review-technology.md", label: l("AI PR review", "AI PR 审查"), badge: status.research, origin: "upstream" },
      { src: "sidequestion/VALIDATION.md", slug: "side-question-validation", label: l("/btw validation", "/btw 验证"), badge: status.record, origin: "upstream" },
    ],
  },
];

// Every page of a section in sidebar order, with sub-groups flattened.
export const pagesOf = (section) => section.items.flatMap((i) => (i.group ? i.items : [i]));

// The content-collection id (and URL path) of a page: `<dir>/<name>`, or the
// section's `dir` for its `index` page.
export function routeOf(section, item) {
  const name = item.slug ?? item.src.split("/").pop().replace(/\.md$/, "");
  return name === "index" ? section.dir : `${section.dir}/${name}`;
}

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
  artex: { name: "BaaRai/ARTEX", url: "https://github.com/BaaRai/ARTEX", readmeAt: "f72dd7bb2da015b933315dc880eba9eb3837389f" },
  bridge: { name: "cos7/ARTEX-claude-bughunter", url: "https://github.com/cos7/ARTEX-claude-bughunter", author: "cos7", authorUrl: "https://github.com/cos7" },
  original: { author: "Autumn-27", authorUrl: "https://github.com/Autumn-27" },
};

export const repo = {
  owner: "Unbenanntes",
  name: "ARTEX-claude-bughunter-kai",
  branch: "main",
};
