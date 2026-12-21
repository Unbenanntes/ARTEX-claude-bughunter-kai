// Builds the environment variable reference from .env.example, which documents
// each setting in the comment block above it. Blocks are separated by blank
// lines; `NAME=value` sets a value in a fresh .env, `# NAME=value` shows an
// optional setting with its default or an example.

import fs from "node:fs";
import path from "node:path";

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
    "[`.env.example`](.env.example); edit them there.",
    "",
    "- **Set in `.env.example`** means a fresh `.env` contains the line; the value",
    "  shown is what it ships with.",
    "- **Optional** means the line is commented out; the value shown is the default",
    "  or an example, as the description says.",
    "- **Not passed by `docker-compose.yml`** marks a variable the default Compose file",
    "  does not hand to any container (it is used by scripts, overlays or native",
    "  installs).",
    "",
  ];

  let count = 0;
  for (const block of blocks) {
    const vars = [];
    const prose = [];
    for (const line of block) {
      const m = line.match(VAR);
      if (m) vars.push({ name: m[2], value: m[3], optional: Boolean(m[1]) });
      else if (line.startsWith("#")) prose.push(line.replace(/^#\s?/, ""));
    }
    if (!vars.length) {
      // A comment-only block is a section heading or a note.
      const heading = prose.length === 1 && prose[0].length < 90 && !/[.:]$/.test(prose[0]);
      if (heading) out.push(`## ${escape(prose[0])}`, "");
      else if (prose.length) out.push(escape(prose.join("\n")), "");
      continue;
    }
    count += vars.length;
    out.push(`### ${vars.map((v) => `\`${v.name}\``).join(", ")}`, "");
    if (prose.length) out.push("```text", ...prose, "```", "");
    for (const v of vars) {
      const state = v.optional ? "Optional" : "Set in `.env.example`";
      const value = v.value === "" ? "empty" : `\`${v.value.replace(/`/g, "'")}\``;
      const passed = compose.includes(`\${${v.name}`) || compose.includes(`${v.name}:`) ? "" : " · Not passed by `docker-compose.yml`";
      out.push(`- \`${v.name}\`: ${state}, ${value}${passed}`);
    }
    out.push("");
  }
  out.splice(12, 0, `It covers ${count} variables.`, "");
  return { title: "Environment variables", body: out.join("\n") };
}
