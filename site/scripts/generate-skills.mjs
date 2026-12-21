// Builds the skills catalog from skills/*/SKILL.md frontmatter. The skill files
// themselves are instructions for the agent, not pages for people, so the site
// lists what each one is for and links to its source.

import fs from "node:fs";
import path from "node:path";

function parseFrontmatter(text) {
  const m = text.match(/^---\n([\s\S]*?)\n---/);
  if (!m) return {};
  const out = {};
  for (const line of m[1].split("\n")) {
    const kv = line.match(/^([a-zA-Z_-]+):\s*(.*)$/);
    if (!kv) continue;
    let v = kv[2].trim();
    if (/^".*"$/.test(v)) v = JSON.parse(v);
    else if (/^'.*'$/.test(v)) v = v.slice(1, -1).replace(/''/g, "'");
    out[kv[1]] = v;
  }
  return out;
}

const escape = (s) => s.replace(/</g, "&lt;").replace(/>/g, "&gt;");

export function generateSkills(root) {
  const dir = path.join(root, "skills");
  const skills = fs
    .readdirSync(dir, { withFileTypes: true })
    .filter((e) => e.isDirectory() && fs.existsSync(path.join(dir, e.name, "SKILL.md")))
    .map((e) => {
      const rel = `skills/${e.name}`;
      const fm = parseFrontmatter(fs.readFileSync(path.join(root, rel, "SKILL.md"), "utf8"));
      const refs = fs
        .readdirSync(path.join(root, rel), { recursive: true })
        .map(String)
        .filter((f) => f.endsWith(".md") && f !== "SKILL.md");
      return { name: fm.name ?? e.name, description: fm.description ?? "", rel, refs };
    })
    .sort((a, b) => a.name.localeCompare(b.name));

  const body = [
    "Skills are task playbooks that ARTEX loads into an agent's context when the",
    "situation matches their description. Each lives in `skills/<name>/SKILL.md`, with",
    "optional reference files and scripts next to it. This page is generated from",
    "their frontmatter; the description is what the agent sees when it decides",
    "whether to load the skill. The skills come from upstream",
    "[ARTEX](https://github.com/BaaRai/ARTEX) (BaaRai and contributors, AGPL-3.0).",
    "",
    `There are ${skills.length} bundled skills.`,
    "",
    ...skills.flatMap((s) => [
      `## ${s.name}`,
      "",
      escape(s.description),
      "",
      `Source: [\`${s.rel}/SKILL.md\`](${s.rel}/SKILL.md)` +
        (s.refs.length ? ` · References: ${s.refs.map((r) => `[\`${r}\`](${s.rel}/${r})`).join(", ")}` : ""),
      "",
    ]),
  ].join("\n");
  return { title: "Skills catalog", body };
}
