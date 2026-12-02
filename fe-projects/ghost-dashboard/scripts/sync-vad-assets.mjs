#!/usr/bin/env node
/**
 * Copy Silero VAD ONNX + worklet (@ricky0123/vad-web) and ONNX Runtime WASM bundles
 * into `.vad-assets/` (not `public/`) — ORT loads `.mjs` via dynamic import; Vite forbids that from public/.
 */
import { copyFileSync, existsSync, mkdirSync, readdirSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const root = join(__dirname, '..')

const vadSrc = join(root, 'node_modules/@ricky0123/vad-web/dist')
const ortSrc = join(root, 'node_modules/onnxruntime-web/dist')
const vadDest = join(root, '.vad-assets/vad-web')
const ortDest = join(root, '.vad-assets/onnxruntime-web')

function ensureDir(d) {
  mkdirSync(d, { recursive: true })
}

if (!existsSync(vadSrc)) {
  console.warn('[sync-vad-assets] skip: node_modules/@ricky0123/vad-web not found (run npm install)')
  process.exit(0)
}

ensureDir(vadDest)
for (const f of ['silero_vad_legacy.onnx', 'silero_vad_v5.onnx', 'vad.worklet.bundle.min.js']) {
  const from = join(vadSrc, f)
  if (!existsSync(from)) {
    console.error(`[sync-vad-assets] missing ${from}`)
    process.exit(1)
  }
  copyFileSync(from, join(vadDest, f))
}

if (!existsSync(ortSrc)) {
  console.warn('[sync-vad-assets] skip: node_modules/onnxruntime-web not found (run npm install)')
  process.exit(0)
}

ensureDir(ortDest)
const ortFiles = readdirSync(ortSrc).filter(
  (name) => name.endsWith('.wasm') || (name.startsWith('ort-wasm') && name.endsWith('.mjs')),
)
if (ortFiles.length === 0) {
  console.error('[sync-vad-assets] no onnxruntime wasm/mjs files found under', ortSrc)
  process.exit(1)
}
for (const name of ortFiles) {
  copyFileSync(join(ortSrc, name), join(ortDest, name))
}

console.log(
  `[sync-vad-assets] ok: vad-web (3 files) + onnxruntime-web (${ortFiles.length} wasm/mjs files) → .vad-assets/`,
)
