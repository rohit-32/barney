import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Development: vite serves the React app and proxies /api to barneyd.
// Production: dist/ is embedded in the Go binary and served by Echo.
export default defineConfig({
  plugins: [react()],
  server: { proxy: { "/api": "http://127.0.0.1:8080" } },
  build: { outDir: "dist", emptyOutDir: true }
});
