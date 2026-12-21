// Builds the environment variable reference from .env.example, which documents
// each setting in the comment block above it. Blocks are separated by blank
// lines; `NAME=value` sets a value in a fresh .env, `# NAME=value` shows an
// optional setting with its default or an example.

import fs from "node:fs";
import path from "node:path";
import { repo } from "./manifest.mjs";

const VAR = /^(#\s)?([A-Z][A-Z0-9_]{2,})=(.*)$/;
const escape = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

export function generateEnvironment(root) {
  const text = fs.readFileSync(path.join(root, ".env.example"), "utf8");
  const compose = ["docker-compose.yml"]
    .map((f) => path.join(root, f))
    .filter(fs.existsSync)
    .map((f) => fs.readFileSync(f, "utf8"))
    .join("\n");

  const blocks = text.split(/\n\s*\n/).map((b) => b.split("\n").filter((l) => l.trim() !== ""));
  const out = [
    "Every setting below is read from `.env` (copy `.env.example`), which Docker",
    "Compose passes to the containers. This page is generated from the comments in",
    `[\`.env.example\`](https://github.com/${repo.owner}/${repo.name}/blob/${repo.branch}/.env.example); edit them there.`,
    "",
    "- **Set** means a fresh `.env` contains the line; the value shown is what it",
    "  ships with.",
    "- **Optional** means the line is commented out; the value shown is the default",
    "  or an example, as the description says.",
    "- **Compose: No** marks a variable the default `docker-compose.yml` does not",
    "  hand to any container (it is used by scripts, overlays or native installs).",
    "",
  ];

  // A commented line whose "value" reads as a sentence is prose that happens
  // to start with a name, e.g. "# RECORD=true keeps the archive ...".
  const isProse = (m) => Boolean(m[1]) && !/^['"]/.test(m[3]) && m[3].trim().split(/\s+/).length >= 3;
  const anchor = (name) => `env-${name.toLowerCase()}`;

  // One row per variable in a summary table, and one described block per
  // group of variables that share a comment in .env.example.
  const rows = [];
  const described = [];
  const seen = new Set();
  for (const block of blocks) {
    const vars = [];
    const prose = [];
    for (const line of block) {
      const m = line.match(VAR);
      if (m && !isProse(m)) {
        if (!vars.some((v) => v.name === m[2])) vars.push({ name: m[2], value: m[3], optional: Boolean(m[1]) });
      } else if (line.startsWith("#")) prose.push(line.replace(/^#\s?/, ""));
    }
    if (!vars.length) {
      // A comment-only block is a section heading or a note.
      const heading = prose.length === 1 && prose[0].length < 90 && !/[.:]$/.test(prose[0]);
      if (heading) described.push(`## ${escape(prose[0])}`, "");
      else if (prose.length) described.push(escape(prose.join("\n")), "");
      continue;
    }
    const id = anchor(vars[0].name);
    const names = vars.map((v) => `<code>${v.name}</code>`).join(" ");
    described.push(`<h3 id="${id}" class="env-vars">${names}</h3>`, "");
    if (prose.length) described.push("```text", ...prose, "```", "");
    for (const v of vars) {
      if (seen.has(v.name)) continue;
      seen.add(v.name);
      const value = v.value === "" ? "empty" : `\`${v.value.replace(/`/g, "'").replace(/\|/g, "\\|")}\``;
      const passed = compose.includes(`\${${v.name}`) || compose.includes(`${v.name}:`);
      rows.push(`| [\`${v.name}\`](#${id}) | ${v.optional ? "Optional" : "Set"} | ${value} | ${passed ? "Yes" : "No"} |`);
    }
  }
  out.push(
    `It covers ${rows.length} variables.`,
    "",
    "## All variables",
    "",
    "Each name links to its description below.",
    "",
    "| Variable | In `.env.example` | Value | Compose |",
    "| --- | --- | --- | --- |",
    ...rows,
    "",
    "## Descriptions",
    "",
    "Grouped as in `.env.example`: variables that share a comment are described together.",
    "",
    ...described,
  );
  // The summary table is the page's index; a table of contents listing every
  // group of names would only repeat it.
  return { title: "Environment variables", body: out.join("\n"), frontmatter: { tableOfContents: false } };
}
