import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  root: "renderer",
  base: "./",
  plugins: [react()],
  server: { strictPort: true },
  build: { outDir: "../dist", emptyOutDir: true },
});
