import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The Go gateway embeds the build output, so it lands inside internal/gateway.
export default defineConfig({
  plugins: [react()],
  build: { outDir: "../internal/gateway/dist/app", emptyOutDir: true },
  server: { proxy: { "/api": "http://localhost:8080" } },
});
