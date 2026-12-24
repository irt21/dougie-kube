import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: { chunkSizeWarningLimit: 900 },
  // `make run` starts the Go backend on 8080.
  server: { proxy: { "/api": "http://localhost:8080" } },
});
