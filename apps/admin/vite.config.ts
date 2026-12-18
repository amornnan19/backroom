import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The browser talks to the API through this proxy, so the API needs no CORS.
// `changeOrigin` stays off: the API refuses a request whose `Origin` is not its
// own `scheme://host`, so the proxy must pass the browser's `Host` header on
// (http://127.0.0.1:5173) instead of rewriting it to the API's.
const api = "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: {
      "/api": { target: api, changeOrigin: false },
      "/healthz": api,
      "/readyz": api,
    },
  },
  build: {
    outDir: "dist",
  },
  test: {
    // Longer than the 5 s that `waitFor` is given (src/test/setup.ts): a test
    // that timed out first kept running into the next test's document.
    testTimeout: 15000,
    environment: "jsdom",
    globals: true,
    server: { deps: { inline: [/@refinedev\//] } },
    setupFiles: ["./src/test/setup.ts"],
  },
});
