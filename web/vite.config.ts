import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// During development the UI runs on :5173 and proxies API calls to the Go
// engine started with `kvista serve` (default 127.0.0.1:8080).
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      // changeOrigin stays false: the engine checks that Host and Origin
      // match (localhost:5173 here), which stops DNS rebinding.
      "/api": {
        target: process.env.KVISTA_API ?? process.env.CLUSTERSIGHT_API ?? process.env.KURIX_API ?? "http://127.0.0.1:8080",
        changeOrigin: false,
      },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
  },
});
