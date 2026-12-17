import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";
import { i18n } from "./i18n/plugin";

// The bundle is embedded into the Go binary (internal/web).
const outDir = resolve(import.meta.dirname, "../internal/web/ui");
const daemon = process.env.BRINE_DEV_DAEMON ?? "http://127.0.0.1:7433";

/** emptyOutDir wipes the committed README; put it back. */
function keepReadme(): Plugin {
  return {
    name: "brine-keep-readme",
    closeBundle() {
      writeFileSync(
        resolve(outDir, "README.md"),
        "# UI bundle\n\n`pnpm --filter brine-ui build` writes the Brine UI here; it is embedded into the\nbinary with go:embed. Only this file is committed.\n",
      );
    },
  };
}

/**
 * main.tsx loads the app only after this device's texts (see lib/i18n.ts). A
 * modulepreload fetches the app meanwhile, without running it, so the texts
 * cost no extra round trip.
 */
function preloadApp(): Plugin {
  return {
    name: "brine-preload-app",
    transformIndexHtml: {
      order: "post",
      handler(_html, { bundle }) {
        const app = Object.values(bundle ?? {}).find(
          (c) => c.type === "chunk" && c.facadeModuleId?.replaceAll("\\", "/").endsWith("/src/app.tsx"),
        );
        if (app?.type !== "chunk") return [];
        const entry = Object.values(bundle ?? {}).find((c) => c.type === "chunk" && c.isEntry);
        return [app.fileName, ...app.imports]
          .filter((f) => f !== entry?.fileName)
          .map((f) => ({
            tag: "link",
            attrs: { rel: "modulepreload", crossorigin: true, href: `/${f}` },
            injectTo: "head",
          }));
      },
    },
  };
}

export default defineConfig({
  plugins: [i18n(), react(), tailwindcss(), keepReadme(), preloadApp()],
  build: { outDir, emptyOutDir: true, sourcemap: false, chunkSizeWarningLimit: 900 },
  server: {
    // Dev: proxy the API to a running `brine up`, presenting the daemon's own
    // origin so its Host allowlist and CSRF check accept the requests.
    proxy: {
      "/api": {
        target: daemon,
        changeOrigin: true,
        ws: true,
        configure: (proxy) => {
          proxy.on("proxyReq", (req) => req.setHeader("origin", daemon));
          proxy.on("proxyReqWs", (req) => req.setHeader("origin", daemon));
        },
      },
    },
  },
  test: { environment: "node" },
});
