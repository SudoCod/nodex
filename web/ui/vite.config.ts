import { defineConfig } from "vite";

// The build output is embedded into the Go binary (see ../web.go).
// During development, API calls are proxied to a running agent.
export default defineConfig({
  base: "./",
  build: {
    outDir: "../dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
  },
  server: {
    proxy: {
      "/api": { target: process.env.NODEX_URL ?? "http://127.0.0.1:7878", changeOrigin: true },
    },
  },
});
