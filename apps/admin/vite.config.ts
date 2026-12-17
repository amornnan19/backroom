import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The browser talks to the API through this proxy, so the API needs no CORS.
const api = "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": api,
      "/healthz": api,
      "/readyz": api,
    },
  },
  build: {
    outDir: "dist",
  },
  test: {
    environment: "jsdom",
    globals: true,
    server: { deps: { inline: [/@refinedev\//] } },
    setupFiles: ["./src/test/setup.ts"],
  },
});
