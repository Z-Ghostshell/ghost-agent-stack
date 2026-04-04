import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type KeyboardEvent,
} from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  Check,
  ChevronDown,
  ChevronRight,
  Hash,
  ImagePlus,
  Loader2,
  MessageSquare,
  MessagesSquare,
  Send,
  Users,
  Wifi,
  X,
} from 'lucide-react'
import { api } from '../api/client'
import { ghostPaths, unwrapAgentsList } from '../api/ghostPaths'
import { useChat, useChannel } from '../features/chat/ChatContext'
import type { ChatMessage, ChatStatus, ImagePart, RepoContext } from '../features/chat/types'
import { RepoSidebar } from '../features/repos/RepoSidebar'
import { agentHasGithubRepoTool } from '../features/repos/repoApi'
import type { ChannelMessage } from '../features/chat/channelSession'
import { gits } from '../theme/gitsUi'
import { useTabParam } from '../hooks/useTabParam'

// ── Shared types ────────────────────────────────────────────────────────────

interface AgentRow {
  id: string
  name?: string
  status?: string
}

interface ChannelInfo {
  name: string
  creator_id: string
  members: string[]
}

type ChatTab = 'agents' | 'channels'

const LAST_AGENT_CHAT_KEY = 'gis.chat.lastAgent'
const LAST_WORLD_CHANNEL_KEY = 'gis.chat.lastWorldChannel'

/** Viewport cap for in-panel scroll (agent thread, channel stream, channel list). */
const maxViewportScrollClass = 'max-h-[calc(100dvh-26rem)]'
const chatMessageScrollClass = `min-h-0 ${maxViewportScrollClass} flex-1 overflow-y-auto overscroll-y-contain`

// ── Agent Chat tab components ───────────────────────────────────────────────

function connectionLabel(s: ChatStatus): string | null {
  switch (s) {
    case 'connecting':
      return 'Connecting...'
    case 'reconnecting':
      return 'Reconnecting...'
    case 'error':
      return 'Connection error'
    case 'closed':
      return 'Disconnected'
    default:
      return null
  }
}

function ConnectionBanner({ status, error }: { status: ChatStatus; error: string | null }) {
  const label = connectionLabel(status)
  if (!label) return null
  const displayError =
    error && (error === 'Failed to fetch' || error.toLowerCase().includes('networkerror'))
      ? 'Network issue — retrying…'
      : error
  return (
    <div className="flex items-center justify-center gap-2 border-b border-amber-500/25 bg-amber-950/40 px-3 py-2 text-xs font-medium text-amber-200/90">
      <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
      <span>{displayError || label}</span>
    </div>
  )
}

function ChannelBubble({ message }: { message: ChatMessage }) {
  return (
    <div className="mb-2 flex justify-start">
      <div className="flex max-w-[85%] items-start gap-2">
        <MessageSquare className="mt-1 h-3.5 w-3.5 shrink-0 text-cyan-500/60" />
        <div className="rounded-2xl rounded-bl-md border border-cyan-500/20 bg-slate-900/80 px-3 py-2">
          <p className="whitespace-pre-wrap break-words text-xs leading-relaxed text-slate-300">{message.content}</p>
        </div>
      </div>
    </div>
  )
}

function ActivityBubble({ message }: { message: ChatMessage }) {
  const [expanded, setExpanded] = useState(false)
  const steps = useMemo(() => message.activitySteps || [], [message.activitySteps])
  const active = message.isActive ?? false
  const count = steps.length

  const lastMeaningful = useMemo(() => {
    for (let i = steps.length - 1; i >= 0; i--) {
      const l = steps[i].label
      if (l && !l.startsWith('✓')) return l
    }
    return steps[count - 1]?.label || 'Working...'
  }, [steps, count])

  const summary = active ? lastMeaningful : `${count} step${count !== 1 ? 's' : ''} completed`

  return (
    <div className="mb-2 flex justify-start">
      <div className="max-w-[90%]">
        <button
          type="button"
          onClick={() => setExpanded((p) => !p)}
          className="flex items-center gap-1.5 py-1 text-xs text-slate-500 transition-colors hover:text-slate-300"
        >
          {active ? (
            <Loader2 className="h-3 w-3 shrink-0 animate-spin text-cyan-500/80" />
          ) : (
            <Check className="h-3 w-3 shrink-0 text-emerald-500/80" />
          )}
          <span className="max-w-[280px] truncate">{summary}</span>
          {expanded ? <ChevronDown className="h-3 w-3 shrink-0" /> : <ChevronRight className="h-3 w-3 shrink-0" />}
        </button>
        {expanded && (
          <div className="ml-1 max-h-48 space-y-0.5 overflow-y-auto border-l border-dashed border-cyan-500/20 pb-1 pl-3">
            {steps.map((step, i) => (
              <div key={i} className="flex items-start gap-2 text-xs">
                {active && i === count - 1 ? (
                  <Loader2 className="mt-0.5 h-2.5 w-2.5 shrink-0 animate-spin text-slate-500" />
                ) : (
                  <Check className="mt-0.5 h-2.5 w-2.5 shrink-0 text-emerald-500/70" />
                )}
                <span className="break-words text-slate-500">{step.label}</span>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}

function ResponseBubble({ message }: { message: ChatMessage }) {
  return (
    <div className="mb-2.5 flex justify-start">
      <div className="max-w-[85%] rounded-2xl rounded-bl-md border border-cyan-500/15 bg-slate-900/70 px-3.5 py-2 text-slate-100">
        <p className="whitespace-pre-wrap break-words text-sm leading-relaxed">
          {message.content}
          {message.isStreaming && <span className="ml-0.5 inline-block animate-pulse">|</span>}
        </p>
      </div>
    </div>
  )
}

function ChatBubble({ message }: { message: ChatMessage }) {
  if (message.role === 'user') {
    const images = message.images
    return (
      <div className="mb-2.5 flex justify-end">
        <div className="max-w-[85%] rounded-2xl rounded-br-md border border-cyan-500/35 bg-cyan-950/50 px-3.5 py-2 text-slate-100">
          {images && images.length > 0 && (
            <div className="mb-1.5 flex flex-wrap gap-1.5">
              {images.map((img, i) => (
                <img
                  key={i}
                  src={`data:${img.mime_type};base64,${img.data}`}
                  alt={`Attached ${i + 1}`}
                  className="max-h-48 max-w-[240px] rounded-lg object-contain"
                />
              ))}
            </div>
          )}
          {message.content && (
            <p className="whitespace-pre-wrap break-words text-sm leading-relaxed">{message.content}</p>
          )}
        </div>
      </div>
    )
  }

  switch (message.type) {
    case 'channel':
      return <ChannelBubble message={message} />
    case 'activity':
      return <ActivityBubble message={message} />
    case 'greeting':
    default:
      return <ResponseBubble message={message} />
  }
}

function StreamingDots() {
  return (
    <div className="mb-2.5 flex justify-start">
      <div className="rounded-2xl rounded-bl-md border border-cyan-500/20 bg-slate-900/60 px-3.5 py-2.5">
        <div className="flex gap-1">
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-cyan-500/50 [animation-delay:0ms]" />
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-cyan-500/50 [animation-delay:150ms]" />
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-cyan-500/50 [animation-delay:300ms]" />
        </div>
      </div>
    </div>
  )
}

const ACCEPTED_IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif']
const MAX_PENDING_IMAGES = 5

function fileToImagePart(file: File): Promise<ImagePart> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      const result = reader.result as string
      const base64 = result.split(',')[1] ?? ''
      resolve({ data: base64, mime_type: file.type || 'image/png' })
    }
    reader.onerror = () => reject(new Error('Failed to read file'))
    reader.readAsDataURL(file)
  })
}

function ChatInput({ onSend, disabled }: { onSend: (content: string, images?: ImagePart[]) => void; disabled: boolean }) {
  const [text, setText] = useState('')
  const [pendingImages, setPendingImages] = useState<ImagePart[]>([])
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const hasSendable = text.trim() || pendingImages.length > 0

  const handleSend = () => {
    if (!hasSendable || disabled) return
    const trimmed = text.trim()
    const content = trimmed || (pendingImages.length > 0 ? 'What do you see in this image?' : '')
    onSend(content, pendingImages.length > 0 ? pendingImages : undefined)
    setText('')
    setPendingImages([])
    const el = textareaRef.current
    if (el) el.style.height = 'auto'
  }

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      handleSend()
    }
  }

  const handleInput = () => {
    const el = textareaRef.current
    if (el) {
      el.style.height = 'auto'
      el.style.height = `${Math.min(el.scrollHeight, 120)}px`
    }
  }

  const addImageFiles = async (files: FileList | File[]) => {
    const toProcess = Array.from(files).filter((f) => ACCEPTED_IMAGE_TYPES.includes(f.type))
    if (toProcess.length === 0) return
    const remaining = MAX_PENDING_IMAGES - pendingImages.length
    if (remaining <= 0) return
    const batch = toProcess.slice(0, remaining)
    const parts = await Promise.all(batch.map(fileToImagePart))
    setPendingImages((prev) => [...prev, ...parts].slice(0, MAX_PENDING_IMAGES))
  }

  const handlePaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items
    if (!items) return
    const imageFiles: File[] = []
    for (const item of Array.from(items)) {
      if (item.kind === 'file' && ACCEPTED_IMAGE_TYPES.includes(item.type)) {
        const f = item.getAsFile()
        if (f) imageFiles.push(f)
      }
    }
    if (imageFiles.length > 0) {
      e.preventDefault()
      void addImageFiles(imageFiles)
    }
  }

  const removeImage = (index: number) => {
    setPendingImages((prev) => prev.filter((_, i) => i !== index))
  }

  return (
    <div className="border-t border-cyan-500/15 bg-slate-950/90 px-3 py-3">
      {pendingImages.length > 0 && (
        <div className="mb-2 flex flex-wrap gap-2">
          {pendingImages.map((img, i) => (
            <div key={i} className="group relative">
              <img
                src={`data:${img.mime_type};base64,${img.data}`}
                alt={`Upload ${i + 1}`}
                className="h-16 w-16 rounded-lg border border-cyan-500/30 object-cover"
              />
              <button
                type="button"
                onClick={() => removeImage(i)}
                className="absolute -right-1.5 -top-1.5 flex h-5 w-5 items-center justify-center rounded-full border border-slate-600 bg-slate-800 text-slate-300 opacity-0 transition-opacity hover:bg-red-900 hover:text-red-200 group-hover:opacity-100"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          ))}
        </div>
      )}
      <div className="flex items-end gap-2">
        <input
          ref={fileInputRef}
          type="file"
          accept={ACCEPTED_IMAGE_TYPES.join(',')}
          multiple
          className="hidden"
          onChange={(e) => { if (e.target.files) void addImageFiles(e.target.files); e.target.value = '' }}
        />
        <button
          type="button"
          onClick={() => fileInputRef.current?.click()}
          disabled={disabled || pendingImages.length >= MAX_PENDING_IMAGES}
          title="Attach image"
          className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-cyan-500/25 bg-slate-900/60 text-slate-400 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 disabled:cursor-not-allowed disabled:opacity-40"
        >
          <ImagePlus className="h-4 w-4" />
        </button>
        <textarea
          ref={textareaRef}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={handleKeyDown}
          onInput={handleInput}
          onPaste={handlePaste}
          placeholder={pendingImages.length > 0 ? 'Add a message or send with images...' : 'Type a message...'}
          disabled={disabled}
          rows={1}
          className={`${gits.input} max-h-[120px] min-h-[44px] flex-1 resize-none py-2.5`}
        />
        <button
          type="button"
          onClick={handleSend}
          disabled={disabled || !hasSendable}
          className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-cyan-500/40 bg-cyan-950/60 text-cyan-200 transition-colors hover:border-cyan-400/60 hover:bg-cyan-950/80 disabled:cursor-not-allowed disabled:opacity-40"
        >
          <Send className="h-4 w-4" />
        </button>
      </div>
    </div>
  )
}

function ChatThread({
  agentId,
  agentLabel,
  repoContext,
}: {
  agentId: string
  agentLabel: string
  repoContext?: RepoContext | null
}) {
  const { messages, status, error, awaitingResponse, sendMessage, clearHistory, requestGreeting } =
    useChat(agentId)
  const messagesEndRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages])

  const isConnecting = status === 'connecting'
  const isDisabled = status !== 'connected'
  const isAwaitingFirstToken = awaitingResponse && status === 'connected'

  return (
    <div className={`${gits.card} flex min-h-0 flex-1 flex-col overflow-hidden`}>
      <div className="flex items-center justify-between gap-2 border-b border-cyan-500/15 px-4 py-3">
        <div className="min-w-0">
          <h2 className="truncate text-sm font-semibold text-slate-100">{agentLabel}</h2>
          <p className="font-mono text-[10px] text-slate-500">{agentId}</p>
        </div>
        <div className="flex shrink-0 gap-2">
          <button type="button" onClick={() => requestGreeting()} disabled={status !== 'connected'} className={gits.btnGhostSm}>
            Greeting
          </button>
          <button type="button" onClick={() => clearHistory()} className={gits.btnGhostSm}>
            Clear
          </button>
        </div>
      </div>
      <ConnectionBanner status={status} error={error} />
      <div className={`${chatMessageScrollClass} px-3 py-3`}>
        {isConnecting && messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-slate-500">
            <Wifi className="mb-2 h-8 w-8 text-cyan-500/40" />
            <p className="text-xs">Connecting…</p>
          </div>
        ) : messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-center text-slate-500">
            <p className="text-sm">Send a message to start.</p>
          </div>
        ) : (
          <>
            {messages.map((m) => (
              <ChatBubble key={m.id} message={m} />
            ))}
            {isAwaitingFirstToken && <StreamingDots />}
            <div ref={messagesEndRef} />
          </>
        )}
      </div>
      {repoContext?.name?.trim() && (
        <div className="border-t border-cyan-500/15 bg-slate-950/85 px-3 py-2 text-center text-xs text-cyan-200/90">
          Working in{' '}
          <span className="font-mono font-medium text-cyan-300">{repoContext.name.trim()}</span>
          {repoContext.branch?.trim() ? (
            <span className="text-slate-500"> ({repoContext.branch.trim()})</span>
          ) : null}
        </div>
      )}
      <ChatInput
        onSend={(c, img) =>
          sendMessage(c, img, repoContext?.name?.trim() ? repoContext : undefined)
        }
        disabled={isDisabled}
      />
    </div>
  )
}

function AgentChatPanel() {
  const [searchParams, setSearchParams] = useSearchParams()
  const agentId = searchParams.get('agent')?.trim() ?? ''
  const [agents, setAgents] = useState<AgentRow[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState<string | null>(null)
  const [activeRepo, setActiveRepo] = useState<RepoContext | null>(null)
  const [githubReposUi, setGithubReposUi] = useState(false)

  const loadAgents = useCallback(async () => {
    setLoading(true)
    setListError(null)
    try {
      const res = await api.get<unknown>(ghostPaths.agents())
      if (res.success && res.data !== undefined) {
        const raw = unwrapAgentsList(res.data)
        setAgents(
          raw.map((r) => ({
            id: String(r.id ?? ''),
            name: r.name != null ? String(r.name) : undefined,
            status: r.status != null ? String(r.status) : undefined,
          })),
        )
      } else {
        setListError(res.error || 'Failed to load agents')
      }
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    const id = window.setTimeout(() => void loadAgents(), 0)
    return () => window.clearTimeout(id)
  }, [loadAgents])

  const selectedLabel = useMemo(() => {
    const a = agents.find((x) => x.id === agentId)
    return a?.name || a?.id || agentId
  }, [agents, agentId])

  const setAgentParam = (id: string) => {
    if (!id) writeLastAgentChat('')
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (!id) {
          next.delete('agent')
        } else {
          next.set('agent', id)
        }
        return next
      },
      { replace: true },
    )
  }

  // Persist the chosen agent for when the user returns via /chat with no ?agent=
  // (e.g. sidebar NavLink). Do not clear storage when agentId is empty on first
  // load — that would erase the key before the restoration effect can run.
  useEffect(() => {
    if (agentId) writeLastAgentChat(agentId)
  }, [agentId])

  useEffect(() => {
    setActiveRepo(null)
    if (!agentId) {
      setGithubReposUi(false)
      return
    }
    void agentHasGithubRepoTool(agentId).then(setGithubReposUi)
  }, [agentId])

  useEffect(() => {
    if (loading || listError || agents.length === 0 || agentId) return
    const stored = readLastAgentChat()
    if (!stored) return
    if (!agents.some((a) => a.id === stored)) return
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.set('agent', stored)
        return next
      },
      { replace: true },
    )
  }, [loading, listError, agents, agentId, setSearchParams])

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <label className="flex min-w-[200px] flex-1 flex-col gap-1">
          <span className={gits.hudLabel}>Agent</span>
          <select
            value={agentId}
            onChange={(e) => setAgentParam(e.target.value)}
            disabled={loading || !!listError}
            className={gits.input}
          >
            <option value="">Select an agent…</option>
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name ? `${a.name} (${a.id})` : a.id}
                {a.status ? ` — ${a.status}` : ''}
              </option>
            ))}
          </select>
        </label>
        <button type="button" onClick={() => void loadAgents()} className={`${gits.btnGhost} self-end`}>
          Refresh agents
        </button>
      </div>

      {listError && (
        <div className="rounded-lg border border-red-500/30 bg-red-950/40 px-4 py-3 text-sm text-red-200">
          {listError}
        </div>
      )}

      {loading && (
        <div className="flex items-center gap-2 text-slate-400">
          <Loader2 className="h-5 w-5 animate-spin" />
          Loading agents…
        </div>
      )}

      {!loading && !listError && agents.length === 0 && (
        <p className="text-sm text-slate-500">No agents available.</p>
      )}

      {agentId ? (
        <div className="flex min-h-0 flex-1 gap-0">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <ChatThread agentId={agentId} agentLabel={selectedLabel} repoContext={activeRepo} />
          </div>
          {githubReposUi ? (
            <RepoSidebar agentId={agentId} selected={activeRepo} onSelect={setActiveRepo} />
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

// ── World Channels tab components ───────────────────────────────────────────

function formatTime(ts: string): string {
  try {
    return new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return ts
  }
}

function ChannelMessageBubble({ msg }: { msg: ChannelMessage }) {
  return (
    <div className="mb-2 flex items-start gap-2">
      <div className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-cyan-500/30 bg-cyan-950/50 text-[9px] font-bold uppercase text-cyan-400/80">
        {msg.sender_name.slice(0, 2)}
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <span className="text-xs font-semibold text-cyan-300/90">{msg.sender_name}</span>
          <span className="text-[10px] text-slate-600">{formatTime(msg.timestamp)}</span>
        </div>
        <p className="mt-0.5 whitespace-pre-wrap break-words text-sm leading-relaxed text-slate-300">{msg.content}</p>
      </div>
    </div>
  )
}

function ChannelStream({ channelName }: { channelName: string }) {
  const { messages, status, error, clearHistory } = useChannel(channelName)
  const bottomRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages])

  const statusLabel = connectionLabel(status)

  return (
    <div className={`${gits.card} flex min-h-0 flex-1 flex-col overflow-hidden`}>
      <div className="flex items-center justify-between gap-2 border-b border-cyan-500/15 px-4 py-3">
        <div className="flex min-w-0 items-center gap-2">
          <Hash className="h-4 w-4 shrink-0 text-cyan-400/70" />
          <h2 className="truncate text-sm font-semibold text-slate-100">{channelName}</h2>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {status === 'connected' && (
            <span className="flex items-center gap-1.5 text-[10px] text-emerald-400/70">
              <span className="h-1.5 w-1.5 rounded-full bg-emerald-400/80" />
              Live
            </span>
          )}
          <button type="button" onClick={() => clearHistory()} className={gits.btnGhostSm}>
            Clear
          </button>
        </div>
      </div>

      {statusLabel && (
        <div className="flex items-center justify-center gap-2 border-b border-amber-500/25 bg-amber-950/40 px-3 py-2 text-xs font-medium text-amber-200/90">
          <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
          <span>{error || statusLabel}</span>
        </div>
      )}

      <div className={`${chatMessageScrollClass} px-4 py-3`}>
        {status === 'connecting' && messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-slate-500">
            <Wifi className="mb-2 h-8 w-8 text-cyan-500/40" />
            <p className="text-xs">Connecting to channel…</p>
          </div>
        ) : messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-center text-slate-500">
            <MessagesSquare className="mb-2 h-8 w-8 text-cyan-500/30" />
            <p className="text-sm">No messages yet. Waiting for agents to chat…</p>
          </div>
        ) : (
          <>
            {messages.map((m) => (
              <ChannelMessageBubble key={m.id} msg={m} />
            ))}
            <div ref={bottomRef} />
          </>
        )}
      </div>
    </div>
  )
}

function ChannelCard({ channel, active, onSelect }: { channel: ChannelInfo; active: boolean; onSelect: () => void }) {
  return (
    <button
      type="button"
      onClick={onSelect}
      className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
        active
          ? 'border-cyan-500/40 bg-cyan-950/40 shadow-[0_0_14px_-4px_rgba(34,211,238,0.2)]'
          : 'border-cyan-500/15 bg-slate-950/60 hover:border-cyan-500/30 hover:bg-slate-900/50'
      }`}
    >
      <div className="flex items-center gap-2">
        <Hash className="h-3.5 w-3.5 shrink-0 text-cyan-400/60" />
        <span className="truncate text-sm font-medium text-slate-100">{channel.name}</span>
      </div>
      <div className="mt-1.5 flex items-center gap-1.5 text-[10px] text-slate-500">
        <Users className="h-3 w-3" />
        <span>{channel.members.length} member{channel.members.length !== 1 ? 's' : ''}</span>
      </div>
      {channel.members.length > 0 && (
        <div className="mt-1 flex flex-wrap gap-1">
          {channel.members.slice(0, 6).map((m) => (
            <span key={m} className="rounded-md border border-slate-700/60 bg-slate-900/50 px-1.5 py-0.5 text-[9px] text-slate-400">
              {m}
            </span>
          ))}
          {channel.members.length > 6 && (
            <span className="rounded-md bg-slate-900/50 px-1.5 py-0.5 text-[9px] text-slate-500">
              +{channel.members.length - 6}
            </span>
          )}
        </div>
      )}
    </button>
  )
}

function readLastAgentChat(): string {
  try {
    return localStorage.getItem(LAST_AGENT_CHAT_KEY)?.trim() ?? ''
  } catch {
    return ''
  }
}

function writeLastAgentChat(id: string): void {
  try {
    if (id) localStorage.setItem(LAST_AGENT_CHAT_KEY, id)
    else localStorage.removeItem(LAST_AGENT_CHAT_KEY)
  } catch {
    /* ignore quota / private mode */
  }
}

function readLastWorldChannel(): string {
  try {
    return localStorage.getItem(LAST_WORLD_CHANNEL_KEY)?.trim() ?? ''
  } catch {
    return ''
  }
}

function writeLastWorldChannel(name: string): void {
  try {
    if (name) localStorage.setItem(LAST_WORLD_CHANNEL_KEY, name)
    else localStorage.removeItem(LAST_WORLD_CHANNEL_KEY)
  } catch {
    /* ignore quota / private mode */
  }
}

function WorldChannelsPanel() {
  const [searchParams, setSearchParams] = useSearchParams()
  const selectedChannel = searchParams.get('channel')?.trim() ?? ''
  const [channels, setChannels] = useState<ChannelInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [listError, setListError] = useState<string | null>(null)

  const loadChannels = useCallback(async () => {
    setLoading(true)
    setListError(null)
    try {
      const res = await api.get<unknown>(ghostPaths.channels())
      if (res.success && res.data !== undefined) {
        const data = Array.isArray(res.data) ? res.data : []
        setChannels(
          data.map((c: Record<string, unknown>) => ({
            name: String(c.name ?? ''),
            creator_id: String(c.creator_id ?? ''),
            members: Array.isArray(c.members) ? (c.members as string[]) : [],
          })),
        )
      } else {
        setListError(res.error || 'Failed to load channels')
      }
    } catch (e) {
      setListError(e instanceof Error ? e.message : 'Failed to load channels')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    const id = window.setTimeout(() => void loadChannels(), 0)
    return () => window.clearTimeout(id)
  }, [loadChannels])

  const setChannelParam = (name: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (!name) {
          next.delete('channel')
        } else {
          next.set('channel', name)
        }
        return next
      },
      { replace: true },
    )
  }

  useEffect(() => {
    writeLastWorldChannel(selectedChannel)
  }, [selectedChannel])

  useEffect(() => {
    if (loading || listError || channels.length === 0 || selectedChannel) return
    const stored = readLastWorldChannel()
    if (!stored) return
    if (!channels.some((c) => c.name === stored)) return
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        next.set('channel', stored)
        return next
      },
      { replace: true },
    )
  }, [loading, listError, channels, selectedChannel, setSearchParams])

  return (
    <div className="flex min-h-0 flex-1 gap-4">
      {/* Channel list sidebar */}
      <div className="flex min-h-0 w-64 shrink-0 flex-col gap-3">
        <div className="flex items-center justify-between">
          <span className={gits.hudLabel}>Channels</span>
          <button type="button" onClick={() => void loadChannels()} className={gits.btnGhostSm}>
            Refresh
          </button>
        </div>

        {loading && (
          <div className="flex items-center gap-2 py-4 text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span className="text-xs">Loading…</span>
          </div>
        )}

        {listError && (
          <div className="rounded-lg border border-red-500/30 bg-red-950/40 px-3 py-2 text-xs text-red-200">
            {listError}
          </div>
        )}

        {!loading && !listError && channels.length === 0 && (
          <div className="py-8 text-center text-xs text-slate-500">
            No channels active. Channels are created by agents at runtime.
          </div>
        )}

        <div className={`flex flex-col gap-2 overflow-y-auto overscroll-y-contain ${maxViewportScrollClass}`}>
          {channels.map((ch) => (
            <ChannelCard
              key={ch.name}
              channel={ch}
              active={selectedChannel === ch.name}
              onSelect={() => setChannelParam(ch.name === selectedChannel ? '' : ch.name)}
            />
          ))}
        </div>
      </div>

      {/* Channel stream */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {selectedChannel ? (
          <ChannelStream channelName={selectedChannel} />
        ) : (
          <div className={`${gits.card} flex flex-1 flex-col items-center justify-center gap-3 text-slate-500`}>
            <MessagesSquare className="h-10 w-10 text-cyan-500/25" />
            <p className="text-sm">Select a channel to view the live message stream.</p>
          </div>
        )}
      </div>
    </div>
  )
}

// ── Main ChatPage ───────────────────────────────────────────────────────────

const tabs: { key: ChatTab; label: string; icon: typeof MessageSquare }[] = [
  { key: 'agents', label: 'Agent Chat', icon: MessageSquare },
  { key: 'channels', label: 'World Channels', icon: Hash },
]

export default function ChatPage() {
  const tabIds = tabs.map((t) => t.key) as readonly ChatTab[]
  const [activeTab, setActiveTab] = useTabParam(tabIds, 'agents')

  return (
    <div className="flex min-h-[calc(100vh-10rem)] flex-col gap-4">
      <div>
        <h1 className={gits.pageTitle}>Chat</h1>
        <p className={gits.pageSub}>
          {activeTab === 'agents'
            ? 'WebSocket session with a GitS agent.'
            : 'Live view of world shared channels.'}
        </p>
      </div>

      <div className={gits.tabBar}>
        {tabs.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setActiveTab(key)}
            className={`${gits.tabBtn} ${activeTab === key ? gits.tabActive : gits.tabIdle}`}
          >
            <Icon className="h-4 w-4" />
            {label}
          </button>
        ))}
      </div>

      {activeTab === 'agents' && <AgentChatPanel />}
      {activeTab === 'channels' && <WorldChannelsPanel />}
    </div>
  )
}
