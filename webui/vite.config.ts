import { defineConfig } from "vitest/config";

// The dev server proxies API calls to a locally running mnemon-server
// (default `mnemon-server serve --addr :7443` with TLS off via --addr only;
// point MNEMON_DEV_SERVER elsewhere to develop against another instance).
export default defineConfig({
  base: "/ui/",
  build: { outDir: "dist" },
  server: {
    proxy: {
      "/v1": {
        target: process.env.MNEMON_DEV_SERVER ?? "http://localhost:7443",
        changeOrigin: true,
        secure: false,
      },
      "/oauth": {
        target: process.env.MNEMON_DEV_SERVER ?? "http://localhost:7443",
        changeOrigin: true,
        secure: false,
      },
    },
  },
  test: { environment: "node" },
});
