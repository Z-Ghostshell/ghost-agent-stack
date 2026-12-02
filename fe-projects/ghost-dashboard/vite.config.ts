import path from 'node:path'
import { fileURLToPath } from 'node:url'

import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, loadEnv } from 'vite'

import { vadAssetsPlugin } from './vite-plugin-vad-assets'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoEnvDir = path.resolve(__dirname, '../..')

// https://vite.dev/config/
export default defineConfig(({ mode }) => {
  // `.env` is not on `process.env` until loadEnv (see Vite docs).
  const env = loadEnv(mode, repoEnvDir, ['VITE_', 'LOCAL_'])
  // Shell (e.g. `make up-dashboard ENV=dev`) must override gis/.env — loadEnv is file-first.
  const proxyTarget =
    process.env.VITE_DEV_PROXY_TARGET ||
    process.env.LOCAL_GHOST_SERVER_URL ||
    env.VITE_DEV_PROXY_TARGET ||
    env.LOCAL_GHOST_SERVER_URL ||
    'http://localhost:2368'
  /** When the target is an HTTPS edge (e.g. app.example.com), Ghost is at `/ghost/api` and `/ghost/ws`, not `/api`. */
  const proxyGhostPrefix =
    process.env.VITE_DEV_PROXY_GHOST_PREFIX === '1' ||
    process.env.VITE_DEV_PROXY_GHOST_PREFIX === 'true' ||
    env.VITE_DEV_PROXY_GHOST_PREFIX === '1' ||
    env.VITE_DEV_PROXY_GHOST_PREFIX === 'true'

  const rawBase = env.VITE_DASHBOARD_BASE || '/'
  const base = rawBase === '/' ? '/' : rawBase.endsWith('/') ? rawBase : `${rawBase}/`

  return {
    base,
    // Load `gis/.env` for `import.meta.env` in the app.
    envDir: repoEnvDir,
    // Expose `VITE_*` and `LOCAL_*` (shared names with ghostctl CLI).
    envPrefix: ['VITE_', 'LOCAL_'],
    plugins: [vadAssetsPlugin({ projectRoot: __dirname, base }), react(), tailwindcss()],
    server: {
      host: true,
      port: Number(process.env.FE_DEV_PORT) || 5175,
      proxy: {
        '/ghost/api': {
          target: proxyTarget,
          changeOrigin: true,
          rewrite: (p) =>
            proxyGhostPrefix ? p : p.replace(/^\/ghost\/api/, '/api'),
        },
        '/ghost/ws': {
          target: proxyTarget,
          changeOrigin: true,
          ws: true,
          rewrite: (p) =>
            proxyGhostPrefix ? p : p.replace(/^\/ghost\/ws/, '/ws'),
        },
        '/api': {
          target: proxyTarget,
          changeOrigin: true,
          rewrite: proxyGhostPrefix ? (p) => `/ghost${p}` : undefined,
        },
        '/ws': {
          target: proxyTarget,
          changeOrigin: true,
          ws: true,
          rewrite: proxyGhostPrefix ? (p) => `/ghost${p}` : undefined,
        },
      },
    },
    build: {
      outDir: 'dist',
    },
  }
})
