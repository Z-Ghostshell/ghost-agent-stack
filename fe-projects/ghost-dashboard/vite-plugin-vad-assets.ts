/**
 * Silero / ONNX Runtime assets cannot live under Vite `public/` — ORT loads `.mjs` via dynamic
 * `import()`, which Vite forbids for `public` files. Sync to `.vad-assets/` instead; this plugin
 * serves them in dev and copies them into `dist/` on build.
 */
import type { ServerResponse } from 'node:http'
import fs from 'node:fs'
import path from 'node:path'
import type { Plugin } from 'vite'

function mimeType(file: string): string {
  if (file.endsWith('.wasm')) return 'application/wasm'
  if (file.endsWith('.mjs') || file.endsWith('.js')) return 'text/javascript'
  if (file.endsWith('.onnx')) return 'application/octet-stream'
  return 'application/octet-stream'
}

function safeJoin(dir: string, rel: string): string | null {
  if (!rel || rel.includes('\0')) return null
  const base = path.resolve(dir)
  const candidate = path.resolve(base, rel)
  const prefix = base.endsWith(path.sep) ? base : `${base}${path.sep}`
  if (candidate !== base && !candidate.startsWith(prefix)) return null
  return candidate
}

function serveFile(filePath: string, res: ServerResponse, next: () => void): void {
  if (!fs.existsSync(filePath) || !fs.statSync(filePath).isFile()) {
    next()
    return
  }
  res.setHeader('Content-Type', mimeType(filePath))
  fs.createReadStream(filePath).pipe(res)
}

export function vadAssetsPlugin(options: { projectRoot: string; base: string }): Plugin {
  const { projectRoot, base } = options
  const basePath = base === '/' ? '' : base.replace(/\/$/, '')

  const vadPrefix = `${basePath}/vad-web/`
  const ortPrefix = `${basePath}/onnxruntime-web/`

  const vadDir = path.join(projectRoot, '.vad-assets', 'vad-web')
  const ortDir = path.join(projectRoot, '.vad-assets', 'onnxruntime-web')

  return {
    name: 'vad-assets',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = (req.url ?? '').split('?')[0] ?? ''
        if (url.startsWith(vadPrefix)) {
          const rel = url.slice(vadPrefix.length)
          const file = safeJoin(vadDir, rel)
          if (!file) return next()
          serveFile(file, res, next)
          return
        }
        if (url.startsWith(ortPrefix)) {
          const rel = url.slice(ortPrefix.length)
          const file = safeJoin(ortDir, rel)
          if (!file) return next()
          serveFile(file, res, next)
          return
        }
        next()
      })
    },
    closeBundle() {
      const dist = path.join(projectRoot, 'dist')
      if (!fs.existsSync(vadDir) || !fs.existsSync(ortDir)) {
        console.warn('[vad-assets] missing .vad-assets — run npm run sync-vad-assets')
        return
      }
      fs.cpSync(vadDir, path.join(dist, 'vad-web'), { recursive: true })
      fs.cpSync(ortDir, path.join(dist, 'onnxruntime-web'), { recursive: true })
    },
  }
}
