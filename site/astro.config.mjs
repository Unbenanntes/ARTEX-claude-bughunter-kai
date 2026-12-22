// @ts-check
import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import mermaid from "astro-mermaid";
import fs from "node:fs";
import { sections, routeOf, repo } from "./scripts/manifest.mjs";
import { site, base } from "./site.config.mjs";

const repoRoot = new URL("..", import.meta.url);
const hasChinese = (item) =>
  !item.generated && item.src.endsWith(".md") && fs.existsSync(new URL(item.src.replace(/\.md$/, ".zh.md"), repoRoot));

// The sidebar, built from the manifest: one group per section, sub-groups
// where the manifest has them, and each page under its short label in both
// languages. Pages without a Chinese version are marked so the Chinese
// sidebar can flag them (see custom.css).
const sidebarItem = (section) => (item) =>
  item.group
    ? {
        label: item.group.en,
        translations: { "zh-CN": item.group["zh-CN"] },
        collapsed: item.collapsed ?? false,
        items: item.items.map(sidebarItem(section)),
      }
    : {
        slug: routeOf(section, item),
        ...(item.label && { label: item.label.en, translations: { "zh-CN": item.label["zh-CN"] } }),
        ...(item.badge && { badge: item.badge }),
        attrs: hasChinese(item) ? {} : { "data-en-only": "" },
      };

export default defineConfig({
  site,
  base,
  trailingSlash: "always",
  integrations: [
    // Renders ```mermaid blocks in the browser from the bundled library (no CDN).
    // It must run before Starlight's Markdown processing.
    mermaid({ theme: "neutral", autoTheme: true, enableLog: false }),
    starlight({
      title: "ARTEX-claude-bughunter-kai",
      description:
        "Self-hosted multi-agent pentest platform, running on a Claude subscription. Documentation for the Unbenanntes fork of ARTEX.",
      logo: { src: "./public/logo.svg", alt: "ARTEX" },
      favicon: "/logo.svg",
      defaultLocale: "root",
      locales: {
        root: { label: "English", lang: "en" },
        "zh-cn": { label: "简体中文", lang: "zh-CN" },
      },
      social: [
        { icon: "github", label: "GitHub", href: `https://github.com/${repo.owner}/${repo.name}` },
      ],
      customCss: ["./src/styles/custom.css"],
      // Adds the upstream credit line under every page.
      components: { Footer: "./src/components/Footer.astro" },
      sidebar: sections.map((s) => ({
        label: s.label.en,
        translations: { "zh-CN": s.label["zh-CN"] },
        collapsed: s.collapsed ?? false,
        items: s.items.map(sidebarItem(s)),
      })),
      // Code blocks: a touch smaller than body text, with room between lines.
      expressiveCode: {
        styleOverrides: { codeFontSize: "0.875rem", codeLineHeight: "1.65", borderRadius: "0.5rem" },
      },
      pagination: true,
      tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
    }),
  ],
});
