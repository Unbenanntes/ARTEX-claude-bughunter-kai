// @ts-check
import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import mermaid from "astro-mermaid";
import { sections, repo } from "./scripts/manifest.mjs";
import { site, base } from "./site.config.mjs";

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
        "Self-hosted multi-agent pentest platform, running on a Claude subscription. Documentation for the hannesgao fork of ARTEX.",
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
      // One sidebar group per manifest section; pages inside are ordered by the
      // `sidebar.order` that scripts/sync-docs.mjs writes from the manifest.
      sidebar: sections.map((s) => ({
        label: s.label.en,
        translations: { "zh-CN": s.label["zh-CN"] },
        collapsed: s.dir === "archive" || s.dir === "development",
        items: [{ autogenerate: { directory: s.dir } }],
      })),
      pagination: true,
      tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
    }),
  ],
});
