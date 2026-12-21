#!/usr/bin/env node
// Builds the Starlight content collection from the repository's Markdown.
//
// The Markdown in the repository stays the source of truth and keeps reading
// well on GitHub (a leading "# Title", relative links to code). This script
// copies every page listed in manifest.mjs into src/content/docs/, and on the
// way:
//   - turns the leading H1 into frontmatter (Starlight renders the title),
//   - adds the sidebar order and an "Edit page" link to the source file (the
//     sidebar itself, with labels and badges, is built in astro.config.mjs),
//   - rewrites relative links: to another page → its site URL, to an asset →
//     the copied file, to anything else in the repository → GitHub,
//   - publishes `<name>.zh.md` siblings as the Simplified Chinese pages.
//
// `--strict` (npm run check) fails on Markdown under docs/ that no section
// lists and on relative links that point at nothing.

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { sections, pagesOf, routeOf, unpublished, assets, repo, upstreams } from "./manifest.mjs";
import { base } from "../site.config.mjs";
import { generateSkills } from "./generate-skills.mjs";
import { generateEnvironment } from "./generate-env.mjs";

const siteDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const root = path.resolve(siteDir, "..");
const outDir = path.join(siteDir, "src/content/docs");
const assetOut = path.join(siteDir, "public/generated");
const strict = process.argv.includes("--strict");
const ZH = "zh-cn";

const problems = [];
const problem = (msg) => problems.push(msg);
const posix = (p) => p.split(path.sep).join("/");
const exists = (rel) => fs.existsSync(path.join(root, rel));
const read = (rel) => fs.readFileSync(path.join(root, rel), "utf8");
const githubUrl = (rel, kind = "blob") =>
  `https://github.com/${repo.owner}/${repo.name}/${kind}/${repo.branch}/${rel}`;

// --- Glob matching (only "*" within a segment and "**" across segments). ---
function globToRegExp(glob) {
  let re = "";
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i];
    if (c === "*" && glob[i + 1] === "*") {
      re += ".*";
      i++;
      if (glob[i + 1] === "/") i++;
    } else if (c === "*") re += "[^/]*";
    else re += c.replace(/[.+?^${}()|[\]\\]/g, "\\$&");
  }
  return new RegExp(`^${re}$`);
}
const matchesAny = (rel, globs) => globs.some((g) => globToRegExp(g).test(rel));

function walk(dir) {
  const abs = path.join(root, dir);
  if (!fs.existsSync(abs)) return [];
  return fs.readdirSync(abs, { withFileTypes: true }).flatMap((e) => {
    const rel = posix(path.join(dir, e.name));
    return e.isDirectory() ? walk(rel) : [rel];
  });
}

// --- The page map: repository path → URL path, per locale. ---
const pages = new Map(); // src → { route, zhRoute, section, order, item }
for (const section of sections) {
  pagesOf(section).forEach((item, order) => {
    const route = routeOf(section, item);
    const zhSrc = item.src.replace(/\.md$/, ".zh.md");
    const hasZh = !item.generated && zhSrc !== item.src && exists(zhSrc);
    if (pages.has(item.src)) problem(`${item.src} is listed twice in manifest.mjs`);
    pages.set(item.src, { route, zhRoute: hasZh ? `${ZH}/${route}` : null, zhSrc: hasZh ? zhSrc : null, section, order, item });
  });
}

const urlFor = (route, anchor = "") => `${base}/${route}/${anchor}`.replace(/\/+/g, "/").replace(/\/#/, "/#");

// Resolve one link target written in `fromSrc` (a repository path).
function rewriteTarget(target, fromSrc, zh) {
  if (/^([a-z][a-z0-9+.-]*:|#|\/\/)/i.test(target) || target.startsWith("/")) return target;
  const [pathPart, ...rest] = target.split("#");
  const anchor = rest.length ? `#${rest.join("#")}` : "";
  if (pathPart === "") return target;
  let decoded = pathPart;
  try {
    decoded = decodeURI(pathPart);
  } catch {}
  const rel = path.posix.normalize(path.posix.join(path.posix.dirname(fromSrc), decoded)).replace(/\/$/, "");
  if (rel.startsWith("..")) {
    problem(`${fromSrc}: link leaves the repository: ${target}`);
    return target;
  }
  // A link to a Chinese sibling resolves to the page that publishes it.
  const pageSrc = rel.endsWith(".zh.md") ? rel.replace(/\.zh\.md$/, ".md") : rel;
  const page = pages.get(pageSrc);
  if (page) {
    // A Chinese page stays in the Chinese site: Starlight serves the English
    // text under zh-cn/ for a page without a translation.
    if (zh) return urlFor(page.zhRoute ?? `${ZH}/${page.route}`, anchor);
    if (rel.endsWith(".zh.md") && page.zhRoute) return urlFor(page.zhRoute, anchor);
    return urlFor(page.route, anchor);
  }
  if (matchesAny(rel, assets)) return `${base}/generated/${rel}`.replace(/\/+/g, "/");
  if (!exists(rel)) {
    problem(`${fromSrc}: broken link: ${target}`);
    return githubUrl(rel) + anchor;
  }
  const isDir = fs.statSync(path.join(root, rel)).isDirectory();
  return githubUrl(rel, isDir ? "tree" : "blob") + anchor;
}

// GitHub alerts ("> [!NOTE]" blockquotes) render on GitHub; Starlight renders
// the same notes as asides. Sources use the GitHub form so both read well.
const ALERTS = { NOTE: ["note"], TIP: ["tip"], IMPORTANT: ["note", "Important"], WARNING: ["caution"], CAUTION: ["danger"] };
function alertsToAsides(text) {
  return text.replace(/^>[ \t]*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\][ \t]*\n((?:>.*(?:\n|$))*)/gm, (_, kind, body) => {
    const [type, title] = ALERTS[kind];
    const inner = body.replace(/^>[ \t]?/gm, "").replace(/\n$/, "");
    return `:::${type}${title ? `[${title}]` : ""}\n${inner}\n:::\n`;
  });
}

// Rewrite Markdown and HTML links outside code fences and inline code.
function rewriteLinks(body, fromSrc, zh) {
  const fix = (t) => rewriteTarget(t, fromSrc, zh);
  const rewriteProse = (text) =>
    text
      .split(/(`+[^`\n]*`+)/g) // keep inline code spans untouched
      .map((part, i) =>
        i % 2
          ? part
          : part
              // [text](target "title") and ![alt](<target>)
              .replace(/\]\(\s*(<[^>]+>|[^)\s]+)(\s+"[^"]*")?\s*\)/g, (_, t, title = "") => {
                const angled = t.startsWith("<");
                const raw = angled ? t.slice(1, -1) : t;
                const out = fix(raw);
                return `](${angled ? `<${out}>` : out}${title})`;
              })
              // reference definitions: [label]: target
              .replace(/^(\s{0,3}\[[^\]]+\]:\s*)(\S+)/gm, (_, lead, t) => lead + fix(t))
              // HTML attributes
              .replace(/\b(src|href)="([^"]+)"/g, (_, attr, t) => `${attr}="${fix(t)}"`),
      )
      .join("");
  const out = [];
  let fence = null;
  let chunk = [];
  const flush = () => {
    if (chunk.length) out.push(fence ? chunk.join("\n") : rewriteProse(alertsToAsides(chunk.join("\n"))));
    chunk = [];
  };
  for (const line of body.split("\n")) {
    const m = line.match(/^\s{0,3}(`{3,}|~{3,})/);
    if (m && !fence) {
      flush();
      fence = m[1];
      chunk.push(line);
    } else if (m && fence && m[1][0] === fence[0] && m[1].length >= fence.length) {
      chunk.push(line);
      flush();
      fence = null;
    } else chunk.push(line);
  }
  flush();
  return out.join("\n");
}

// Split off the leading H1 (after an optional HTML/badge preamble).
function takeTitle(text, src) {
  const lines = text.replace(/^\uFEFF/, "").split("\n");
  const i = lines.findIndex((l) => /^#\s+\S/.test(l));
  if (i === -1 || lines.slice(0, i).some((l) => /^#{1,6}\s/.test(l))) {
    problem(`${src}: no leading "# Title"`);
    return { title: path.posix.basename(src, ".md"), body: text };
  }
  // Starlight renders the title as plain text, so drop inline-code backticks.
  const title = lines[i]
    .replace(/^#\s+/, "")
    .replace(/\s+#*\s*$/, "")
    .replace(/`([^`]+)`/g, "$1")
    .trim();
  lines.splice(i, 1);
  return { title, body: lines.join("\n").replace(/^\s*\n/, "") };
}

const yaml = (v) => JSON.stringify(v); // JSON strings are valid YAML scalars

function frontmatter({ title, order, editUrl, extra = {} }) {
  const lines = ["---", `title: ${yaml(title)}`];
  if (editUrl) lines.push(`editUrl: ${yaml(editUrl)}`);
  lines.push("sidebar:", `  order: ${order}`);
  for (const [k, v] of Object.entries(extra)) lines.push(`${k}: ${typeof v === "string" ? yaml(v) : JSON.stringify(v)}`);
  lines.push("---", "");
  return lines.join("\n");
}

function writePage(route, content) {
  const isIndex = !route.includes("/") || route === `${ZH}/${route.split("/")[1]}`;
  const file = path.join(outDir, isIndex ? `${route}/index.md` : `${route}.md`);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, content);
}

// Strip a GitHub-only preamble (centered logo, language switch) that would
// duplicate the site's own header.
function stripPreamble(body) {
  return body.replace(/^<div align="center">[\s\S]*?<\/div>\s*/i, "").replace(/^---\s*\n/, "");
}

// A closing credit for pages this fork did not write, by the page's manifest
// `origin` (see manifest.mjs). Pages that come from a project upstream say so,
// with a link, in the reader's language.
function creditNote(origin, zh) {
  const { artex, bridge, original } = upstreams;
  const artexLink = `[${artex.name}](${artex.url})`;
  const bridgeLink = `[${bridge.name}](${bridge.url})`;
  const cos7 = `[${bridge.author}](${bridge.authorUrl})`;
  const readme = `${artex.url}/blob/${artex.readmeAt}/README.md`;
  const notes = {
    upstream: zh
      ? `本页来自上游 ${artexLink}（由 BaaRai 及贡献者维护，最初由 [${original.author}](${original.authorUrl}) 开发），按 AGPL-3.0 许可证收录；本分支做过的修改可在该文件的 Git 历史中查看。`
      : `This page comes from upstream ${artexLink}, maintained by BaaRai and contributors and originally created by [${original.author}](${original.authorUrl}). It is included under the AGPL-3.0 license; any changes this fork made are in the file's Git history.`,
    "upstream-readme": zh
      ? `本页改编自上游 ${artexLink} 的 [README](${readme})（由 BaaRai 及贡献者维护），按 AGPL-3.0 许可证收录，并针对本分支做了调整。`
      : `This page is adapted from the [README](${readme}) of upstream ${artexLink}, maintained by BaaRai and contributors, under the AGPL-3.0 license, with changes for this fork.`,
    cos7: zh
      ? `原文由 ${cos7} 为 ${bridgeLink} 撰写（英文），Claude 订阅桥接本身也由其设计实现；中文版由本分支翻译。`
      : `Written by ${cos7} for ${bridgeLink}, the fork that designed and built the Claude subscription bridge.`,
    "cos7-translated": zh
      ? `本文由 ${cos7} 为 ${bridgeLink} 撰写，Claude 订阅桥接本身也由其设计实现。`
      : `Translated by this fork from the Chinese original that ${cos7} wrote for ${bridgeLink}, the fork that designed and built the Claude subscription bridge.`,
  };
  // The Chinese text of a "cos7" page is this fork's translation; of a
  // "cos7-translated" page it is cos7's original (handled by the zh flag above).
  const text = notes[origin];
  if (!text) return "";
  // A quiet footnote rather than an aside: it closes every upstream page, so
  // it should not compete with the page's own notes (styled in custom.css).
  const heading = zh ? "来源与致谢" : "Source and credit";
  const lead = zh ? `**${heading}：**` : `**${heading}.** `;
  return `\n\n<aside class="source-credit" aria-label="${heading}">\n\n${lead}${text}\n\n</aside>\n`;
}

// --- Build. ---
fs.rmSync(outDir, { recursive: true, force: true });
fs.rmSync(assetOut, { recursive: true, force: true });

const generators = { skills: generateSkills, ".env.example": generateEnvironment };

for (const [src, page] of pages) {
  const { item, order, route } = page;
  if (item.generated) {
    const gen = generators[item.src];
    if (!gen) {
      problem(`no generator for ${item.src}`);
      continue;
    }
    const { title, body, frontmatter: extra } = gen(root);
    writePage(route, frontmatter({ title, order, extra }) + rewriteLinks(body, "README.md", false) + creditNote(item.origin, false));
    continue;
  }
  if (!exists(src)) {
    problem(`${src}: listed in manifest.mjs but missing`);
    continue;
  }
  for (const [file, zh, outRoute] of [[src, false, route], ...(page.zhSrc ? [[page.zhSrc, true, page.zhRoute]] : [])]) {
    const { title, body } = takeTitle(stripPreamble(read(file)), file);
    const editUrl = githubUrl(file, "edit");
    if (!item.origin) problem(`${src}: no origin in manifest.mjs`);
    const credit = creditNote(item.origin, zh);
    writePage(outRoute, frontmatter({ title: item.title ?? title, order, editUrl }) + rewriteLinks(body, file, zh) + credit);
  }
}

// Landing pages are site-only and live in site/pages/.
for (const [file, out] of [["index.mdx", "index.mdx"], ["index.zh.mdx", `${ZH}/index.mdx`]]) {
  const abs = path.join(siteDir, "pages", file);
  if (!fs.existsSync(abs)) continue;
  fs.mkdirSync(path.dirname(path.join(outDir, out)), { recursive: true });
  fs.copyFileSync(abs, path.join(outDir, out));
}

for (const rel of assets.flatMap((g) => walk(g.split("*")[0].replace(/\/$/, "")).filter((f) => matchesAny(f, [g])))) {
  const dest = path.join(assetOut, rel);
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.copyFileSync(path.join(root, rel), dest);
}

// Every Markdown file under docs/ must be a page or deliberately unpublished.
const listed = new Set([...pages.keys(), ...[...pages.values()].map((p) => p.zhSrc).filter(Boolean)]);
for (const rel of walk("docs").filter((f) => f.endsWith(".md"))) {
  if (!listed.has(rel) && !matchesAny(rel, unpublished)) problem(`${rel} is not listed in site/scripts/manifest.mjs`);
}

const count = [...pages.values()].reduce((n, p) => n + 1 + (p.zhSrc ? 1 : 0), 0);
console.log(`sync-docs: ${count} pages (${[...pages.values()].filter((p) => p.zhSrc).length} with a Chinese version)`);
if (problems.length) {
  console[strict ? "error" : "warn"](problems.map((p) => `  - ${p}`).join("\n"));
  if (strict) process.exit(1);
}
