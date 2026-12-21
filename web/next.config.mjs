import { fileURLToPath } from "node:url";

// Static export: `NEXT_EXPORT=1 next build` produces a pure static directory at web/out,
// ready to drop into an nginx web root. Dev (next dev) leaves the variable unset, keeping the /api reverse proxy and hot reload.
const isExport = process.env.NEXT_EXPORT === "1";
// Vercel demo: the whole site runs on mock, no backend, no /api reverse proxy needed.
const isMock = process.env.NEXT_PUBLIC_MOCK === "1";

/** @type {import('next').NextConfig} */
const nextConfig = {
  // Prevent a parent directory's lockfile from affecting root inference and asset path generation.
  turbopack: { root: fileURLToPath(new URL(".", import.meta.url)) },
  reactCompiler: true,
  // Origins allowed to load dev resources (/_next/*, HMR) from `next dev`. Next always
  // allows localhost and *.localhost and the -H hostname; the dev server binds 127.0.0.1
  // (package.json), so loopback is all it serves. To develop from another machine, bind
  // a LAN address with `npm run dev -- -H <ip>` and add that exact IP here: a wildcard
  // would let any page that reaches the dev server read its source and HMR stream.
  allowedDevOrigins: ["127.0.0.1"],
  compiler: {
    removeConsole: process.env.NODE_ENV === "production",
  },
  ...(isExport
    ? {
        // Pure static export: no Node runtime; images unoptimized; each route emits <route>/index.html.
        output: "export",
        images: { unoptimized: true },
        trailingSlash: true,
      }
    : isMock
      ? {
          // Vercel mock demo: no backend, no /api reverse proxy needed.
          images: { unoptimized: true },
        }
      : {
          // Dev: reverse-proxy /api/* to the Go backend (default 127.0.0.1:8787, the address
          // scripts/dev.sh binds; override with AUTOPENTEST_API).
          // No gzip: compressing a proxied event stream buffers it until it ends, and the
          // live streams have to go through this proxy, because the session is a
          // same-origin cookie (see sseUrl in src/lib/api.ts).
          compress: false,
          async rewrites() {
            const backend = process.env.AUTOPENTEST_API ?? "http://127.0.0.1:8787";
            return [{ source: "/api/:path*", destination: `${backend}/api/:path*` }];
          },
        }),
};

export default nextConfig;
