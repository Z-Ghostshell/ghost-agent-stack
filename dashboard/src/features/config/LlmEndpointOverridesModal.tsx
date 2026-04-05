import { useCallback, useEffect, useState } from 'react'
import { Loader2, Route, Sparkles, X } from 'lucide-react'
import { gits } from '../../theme/gitsUi'
import {
  deleteDevtoolsSecret,
  upsertDevtoolsSecret,
  type DevtoolsSecretRow,
} from './secretsApi'

const ENDPOINT_SECTIONS = [
  {
    title: 'OpenAI',
    blurb: 'Chat Completions-compatible root. Default is https://api.openai.com/v1 plus /chat/completions.',
    fields: [
      {
        key: 'OPENAI_BASE_URL',
        label: 'OpenAI base URL',
        hint: 'e.g. https://api.openai.com/v1 or a proxy. Ghost appends /chat/completions unless you paste a full .../chat/completions URL.',
      },
    ],
  },
  {
    title: 'Anthropic',
    blurb: 'Messages API base. Default is https://api.anthropic.com/v1/messages.',
    fields: [
      {
        key: 'ANTHROPIC_BASE_URL',
        label: 'Anthropic base URL',
        hint: 'e.g. https://api.anthropic.com or https://api.anthropic.com/v1. Ghost appends /v1/messages or /messages as needed, unless you paste a full .../messages URL.',
      },
    ],
  },
  {
    title: 'Google Gemini',
    blurb: 'Generative Language API roots. Most setups only need GOOGLE_API_KEY on the main tab.',
    fields: [
      {
        key: 'GEMINI_BASE_URL',
        label: 'Gemini base URL',
        hint: 'Origin only; Ghost appends /v1beta/models. Ignored if API base is set.',
      },
      {
        key: 'GEMINI_API_BASE',
        label: 'Gemini API base',
        hint: 'Full REST prefix before /{model}:generateContent (overrides base URL above).',
      },
    ],
  },
] as const

const ALL_ENDPOINT_KEYS = ENDPOINT_SECTIONS.flatMap((s) => s.fields.map((f) => f.key))

function maskedFor(rows: DevtoolsSecretRow[], key: string): string | null {
  const r = rows.find((x) => x.scope === 'global' && x.secret_key === key)
  return r ? r.masked_value : null
}

function rowIdFor(rows: DevtoolsSecretRow[], key: string): string | null {
  const r = rows.find((x) => x.scope === 'global' && x.secret_key === key)
  return r?.id ?? null
}

type Props = {
  open: boolean
  onClose: () => void
  rows: DevtoolsSecretRow[]
  onSaved: () => Promise<void>
}

export default function LlmEndpointOverridesModal(props: Props) {
  const { open, onClose, rows, onSaved } = props
  const [draft, setDraft] = useState<Record<string, string>>({})
  const [saving, setSaving] = useState(false)
  const [removing, setRemoving] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      setDraft({})
      setError(null)
    }
  }, [open])

  const handleBackdropKey = useCallback(
    (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    },
    [onClose],
  )

  useEffect(() => {
    if (!open) return
    window.addEventListener('keydown', handleBackdropKey)
    return () => window.removeEventListener('keydown', handleBackdropKey)
  }, [open, handleBackdropKey])

  const save = async () => {
    setError(null)
    setSaving(true)
    try {
      for (const key of ALL_ENDPOINT_KEYS) {
        const v = (draft[key] ?? '').trim()
        if (v === '') continue
        await upsertDevtoolsSecret({ scope: 'global', key, value: v })
      }
      setDraft({})
      await onSaved()
      onClose()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Save failed')
    } finally {
      setSaving(false)
    }
  }

  const removeKey = async (key: string) => {
    const id = rowIdFor(rows, key)
    if (!id) return
    setError(null)
    setRemoving(key)
    try {
      await deleteDevtoolsSecret(id)
      await onSaved()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Remove failed')
    } finally {
      setRemoving(null)
    }
  }

  if (!open) {
    return null
  }

  return (
    <div
      className="fixed inset-0 z-[100] flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm"
      role="presentation"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div
        className={`${gits.card} relative max-h-[90vh] max-w-lg overflow-hidden shadow-2xl`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="llm-endpoint-overrides-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="relative border-b border-fuchsia-500/20 bg-gradient-to-r from-cyan-950/50 via-fuchsia-950/35 to-violet-950/40 px-6 py-4 pr-14">
          <button
            type="button"
            className="absolute right-3 top-3 rounded-lg p-1.5 text-slate-400 hover:bg-slate-900/80 hover:text-slate-200"
            onClick={onClose}
            aria-label="Close"
          >
            <X className="h-5 w-5" />
          </button>
          <span className="inline-flex items-center gap-1.5 rounded-full bg-fuchsia-500/15 px-2.5 py-0.5 text-[11px] font-medium text-fuchsia-200 ring-1 ring-fuchsia-400/25">
            <Route className="h-3 w-3" aria-hidden />
            Advanced
          </span>
          <h2 id="llm-endpoint-overrides-title" className="mt-2 text-lg font-semibold text-slate-50">
            LLM endpoint overrides
          </h2>
          <p className="mt-1 text-sm text-slate-400">
            Optional API roots for proxies or non-default hosts. Most people only need API keys on the main tab.
          </p>
        </div>
        <div className="max-h-[min(60vh,520px)] overflow-y-auto px-6 py-4">
        {error ? (
          <div className="mb-4 rounded-lg border border-amber-500/35 bg-gradient-to-r from-amber-950/50 to-amber-950/30 px-3 py-2 text-sm text-amber-50 shadow-[0_0_20px_-8px_rgba(245,158,11,0.35)]">
            {error}
          </div>
        ) : null}
        <div className="space-y-8">
          {ENDPOINT_SECTIONS.map((section) => (
            <section key={section.title}>
              <h3 className="text-sm font-semibold text-cyan-100/90">{section.title}</h3>
              <p className="mt-1 text-xs leading-relaxed text-slate-500">{section.blurb}</p>
              <div className="mt-4 space-y-5">
                {section.fields.map(({ key, label, hint }) => {
                  const masked = maskedFor(rows, key)
                  return (
                    <div key={key}>
                      <div className={gits.hudLabel}>{label}</div>
                      <div className="mt-0.5 font-mono text-[10px] text-slate-500">{key}</div>
                      <p className="mt-1 text-xs text-slate-500">{hint}</p>
                      {masked ? (
                        <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-slate-500">
                          <span>
                            Stored: <span className="font-mono text-slate-400">{masked}</span>
                          </span>
                          <button
                            type="button"
                            className={gits.btnGhostSm}
                            disabled={removing === key || saving}
                            onClick={() => void removeKey(key)}
                          >
                            {removing === key ? (
                              <>
                                <Loader2 className="mr-1 inline h-3.5 w-3.5 animate-spin" aria-hidden />
                                Removing…
                              </>
                            ) : (
                              'Remove'
                            )}
                          </button>
                        </div>
                      ) : (
                        <div className="mt-1 text-xs text-slate-600">Not set in database</div>
                      )}
                      <input
                        className={`${gits.input} mt-2 w-full font-mono text-sm`}
                        type="text"
                        autoComplete="off"
                        placeholder={masked ? 'Enter new value to replace' : 'https://…'}
                        value={draft[key] ?? ''}
                        onChange={(e) => setDraft((d) => ({ ...d, [key]: e.target.value }))}
                      />
                    </div>
                  )
                })}
              </div>
            </section>
          ))}
        </div>
        </div>
        <div className="flex flex-wrap justify-end gap-2 border-t border-cyan-500/15 bg-slate-950/60 px-6 py-4">
          <button type="button" className={gits.btnGhostSm} onClick={onClose} disabled={saving}>
            Cancel
          </button>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-400/40 bg-gradient-to-r from-cyan-600/25 to-fuchsia-600/20 px-4 py-2 text-sm font-semibold text-cyan-50 shadow-[0_0_22px_-6px_rgba(34,211,238,0.35)] transition hover:border-cyan-300/50 disabled:opacity-50"
            onClick={() => void save()}
            disabled={saving}
          >
            {saving ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
                Saving…
              </>
            ) : (
              <>
                <Sparkles className="h-4 w-4 text-cyan-200" aria-hidden />
                Save overrides
              </>
            )}
          </button>
        </div>
      </div>
    </div>
  )
}
