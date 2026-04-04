import path from 'node:path'
import { fileURLToPath } from 'node:url'

import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, loadEnv } from 'vite'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoEnvDir = path.resolve(__dirname, '..')

// https://vite.dev/config/
export default defineConfig(({ mode }) => {
  // `.env` is not on `process.env` until loadEnv (see Vite docs).
  const env = loadEnv(mode, repoEnvDir, ['VITE_', 'LOCAL_'])
  const proxyTarget =
    env.LOCAL_GHOST_SERVER_URL ||
    env.VITE_DEV_PROXY_TARGET ||
    'http://localhost:2368'

  return {
    // Load `gis/.env` for `import.meta.env` in the app.
    envDir: repoEnvDir,
    // Expose `VITE_*` and `LOCAL_*` (shared names with ghostctl CLI).
    envPrefix: ['VITE_', 'LOCAL_'],
    plugins: [react(), tailwindcss()],
    server: {
      host: true,
      // Default dev port; Docker dashboard image uses host :5173 — use `make up-dashboard` or --port 5174.
      port: 5174,
      proxy: {
        '/api': {
          target: proxyTarget,
          changeOrigin: true,
        },
        '/ws': {
          target: proxyTarget,
          changeOrigin: true,
          ws: true,
        },
      },
    },
    build: {
      outDir: 'dist',
    },
  }
})
