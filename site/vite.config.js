import { defineConfig } from 'vite'

// Served from GitHub Pages at /<repo>/; BASE overrides it (use "/" for a custom domain).
export default defineConfig({
  base: process.env.BASE ?? '/OpenSync/',
  build: { outDir: 'dist', emptyOutDir: true },
})
