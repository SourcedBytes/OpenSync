import type { Chat, ChatState, Event, Turn, Usage } from '../bindings/openrouting/internal/chat/models'

export function isAuthError(text: string): boolean {
  return /\b(?:not logged in|please run \/login|401|unauthorized|missing bearer|invalid api key|authentication|login required)\b/i.test(text)
}

export function signInCommand(text: string): boolean {
  return /^\/(?:login|logout)(?:\s|$)/i.test(text.trim())
}

export function usageTotal(u: Usage): number {
  return u.Input + u.CacheWrite + u.CacheRead + u.Output
}

export function compact(n: number): string {
  const magnitude = Math.abs(n)
  const sign = n < 0 ? '-' : ''
  if (magnitude >= 1_000_000) return `${sign}${Math.round(magnitude / 100_000) / 10}M`
  if (magnitude >= 1_000) return `${sign}${Math.round(magnitude / 100) / 10}K`
  return String(n)
}

export function percent(part: number, whole: number): number {
  if (whole <= 0) return 0
  return Math.max(0, Math.min(100, Math.round((part / whole) * 100)))
}

type Tone = 'good' | 'warn' | 'bad'

export function scoreTone(value: number): Tone {
  return value >= 70 ? 'good' : value >= 40 ? 'warn' : 'bad'
}

export function fillTone(fill: number): Tone {
  return fill < 0.5 ? 'good' : fill < 0.8 ? 'warn' : 'bad'
}

export function budgetTone(state: string): Tone {
  return state === 'over' ? 'bad' : state === 'warn' ? 'warn' : 'good'
}

export function pickModel(state: ChatState, wanted: string): string {
  const unlocked = (state.Tiers ?? []).filter(tier => tier.Unlocked).map(tier => tier.Tier.model)
  if (unlocked.includes(wanted)) return wanted
  const current = state.Chat?.model
  if (current !== undefined && unlocked.includes(current)) return current
  return unlocked[unlocked.length - 1] ?? ''
}

export function applyEvent(state: ChatState, chatID: string, e: Event): ChatState {
  const chat = state.Chat
  if (!chat || chat.id !== chatID || !chat.turns) return state
  const turns = chat.turns
  const last = turns[turns.length - 1]
  if (!last) return state

  let updated: Turn
  switch (e.Kind) {
    case 'text':
      updated = { ...last, reply: last.reply + e.Text }
      break
    case 'tool':
      updated = { ...last, tools: [...(last.tools ?? []), e.Tool] }
      break
    case 'error':
      updated = { ...last, error: e.Error }
      break
    default:
      return state
  }
  return { ...state, Chat: { ...chat, turns: [...turns.slice(0, -1), updated] } }
}

export type Block = { kind: 'text' | 'code'; text: string; lang?: string }

export function splitBlocks(markdown: string): Block[] {
  const blocks: Block[] = []
  markdown.split('```').forEach((part, index) => {
    if (index % 2 === 0) {
      if (part) blocks.push({ kind: 'text', text: part })
    } else {
      const newline = part.indexOf('\n')
      const lang = newline < 0 ? '' : part.slice(0, newline).trim()
      const text = newline < 0 ? part : part.slice(newline + 1)
      blocks.push(lang ? { kind: 'code', text, lang } : { kind: 'code', text })
    }
  })
  return blocks
}

export function outcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'completed': return 'Done'
    case 'failed': return 'Failed'
    case 'stopped': return 'Stopped'
    case 'steered': return 'Steered'
    case '': return 'Running'
    default: return outcome
  }
}

const failoverReasons: Record<string, string> = {
  quota: 'hit its usage limit', rate_limit: 'was rate limited', auth: 'lost its sign-in', provider_error: 'had a provider outage',
}

// failoverNotice describes the chat's latest handoff: who took over, or who
// waits for the user's confirmation. null when no account has taken over.
export function failoverNotice(chat: Pick<Chat, 'handoffs'>): { text: string; pending: boolean } | null {
  const last = chat.handoffs?.[chat.handoffs.length - 1]
  if (!last) return null
  const why = failoverReasons[last.reason] ?? `failed (${last.reason})`
  if (last.pending) {
    return { text: `${last.from} ${why}. ${last.to} can take over, but ${last.blocked || 'this needs your confirmation'}. Check the files first.`, pending: true }
  }
  return { text: `${last.to} took over from ${last.from}, which ${why}.`, pending: false }
}

export function chatTitle(chat: { title: string }): string {
  return chat.title || 'New chat'
}
