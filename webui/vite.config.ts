/// <reference types="vitest" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";

// Vitest 3.x pulls in a vendored copy of vite (currently v6) for its
// own type definitions; using `defineConfig` from `vitest/config` makes
// `server.proxy` fail to type-check against the project's top-level
// Vite 8 `ProxyOptions`. Keep `defineConfig` from `vite` for strict
// typing, and attach the `test` block via a single, scoped cast so
// `vite build` ignores it and `vitest run` picks it up via the
// triple-slash reference at the top of this file.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/api": "http://localhost:8000",
      "/proxy": "http://localhost:8000",
    },
  },
  build: {
    outDir: "dist",
    sourcemap: true,
    rollupOptions: {
      output: {
        // Vite 8 only accepts a ManualChunksFunction callback for manualChunks
        // (the Record<string,string[]> object form was removed). Strategy is
        // unchanged: keep the chart library and Radix primitives out of the
        // initial bundle so the dashboard shell paints first and HTTP/2 caches
        // the vendor chunk across routes. recharts pulls react-is as an
        // optional dep, so it is grouped into the same vendor chunk.
        manualChunks(id) {
          if (id.includes("node_modules/recharts")) return "recharts";
          if (id.includes("node_modules/react-is")) return "recharts";
          if (
            id.includes("node_modules/@radix-ui/react-dialog") ||
            id.includes("node_modules/@radix-ui/react-dropdown-menu") ||
            id.includes("node_modules/@radix-ui/react-tabs") ||
            id.includes("node_modules/@radix-ui/react-tooltip")
          ) {
            return "radix";
          }
        },
      },
    },
  },
  ...({
    test: {
      environment: "node",
      include: ["src/**/__tests__/**/*.test.ts"],
    },
  } as Record<string, unknown>),
});