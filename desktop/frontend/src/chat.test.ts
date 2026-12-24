import { describe, expect, it } from 'vitest'
import type { Chat, ChatState, Event, TierState, Turn, Usage } from '../bindings/openrouting/internal/chat/models'
import { Outcome } from '../bindings/openrouting/internal/confidence/models'
import {
  applyEvent, budgetTone, chatTitle, compact, failoverNotice, fillTone, isAuthError, outcomeLabel, percent,
  pickModel, scoreTone, signInCommand, splitBlocks, usageTotal,
} from './chat'
import type { Block } from './chat'

const usage: Usage = { Input: 1, CacheWrite: 2, CacheRead: 4, Output: 8 }
const turn: Turn = {
  prompt: 'Hi', steers: null, reply: 'Hello', tools: null, model: 'base', usage,
  context_tokens: 15, outcome: Outcome.Completed, error: '', started: '', ended: '',
}
const chat: Chat = {
  id: 'chat', title: '', project: '', account: '', backend: '', mode: '', model: 'base',
  session_id: '', budget: 0, context_window: 0, turns: [turn], seeded_from: '', created: '', updated: '',
}
const state: ChatState = {
  Chat: chat, Score: { Value: 0, Context: 0, Track: 0, Fill: 0 }, Tiers: null,
  Used: 0, BudgetState: '', Running: false,
}
const event: Event = {
  Kind: 'text', Text: ' there', Tool: 'search', SessionID: '', Model: '', Usage: usage,
  ContextWindow: 0, Error: 'request failed',
}

it('sums all four usage counters', () => {
  expect(usageTotal(usage)).toBe(15)
})

it('recognizes authentication errors without matching unrelated failures', () => {
  expect(isAuthError('Not logged in · Please run /login')).toBe(true)
  expect(isAuthError('unexpected status 401 Unauthorized: Missing bearer or basic authentication in header')).toBe(true)
  expect(isAuthError('Request timed out after 1401 ms')).toBe(false)
})

it('recognizes only login and logout slash commands at the start of the trimmed draft', () => {
  expect(['/login', '  /LoGoUt  ', '/LOGIN account', '/logout account'].map(signInCommand))
    .toEqual([true, true, true, true])
  expect(['login', '/logins', '/logout-now', 'please run /login'].map(signInCommand))
    .toEqual([false, false, false, false])
})

it('formats compact counts', () => {
  expect([950, 1_234, 15_561, 1_250_000].map(compact)).toEqual(['950', '1.2K', '15.6K', '1.3M'])
})

it('rounds and clamps percentages, with zero for nonpositive totals', () => {
  expect([percent(2, 3), percent(-1, 2), percent(3, 2), percent(1, 0), percent(1, -2)])
    .toEqual([67, 0, 100, 0, 0])
})

it('classifies score, fill, and budget at their thresholds', () => {
  expect([39, 40, 69, 70].map(scoreTone)).toEqual(['bad', 'warn', 'warn', 'good'])
  expect([0.49, 0.5, 0.79, 0.8].map(fillTone)).toEqual(['good', 'warn', 'warn', 'bad'])
  expect(['', 'warn', 'over'].map(budgetTone)).toEqual(['good', 'warn', 'bad'])
})

it('prefers an unlocked requested model, then the current model, then the last unlocked tier', () => {
  const tier = (model: string, Unlocked: boolean): TierState => ({
    Tier: { model, min_score: 0, label: model, cost: 0 }, Unlocked, Reason: '',
  })
  const tiers = [tier('base', true), tier('high', true), tier('locked', false)]
  expect(pickModel({ ...state, Tiers: tiers }, 'high')).toBe('high')
  expect(pickModel({ ...state, Tiers: tiers }, 'locked')).toBe('base')
  expect(pickModel({ ...state, Chat: { ...chat, model: 'locked' }, Tiers: tiers }, '')).toBe('high')
  expect(pickModel({ ...state, Tiers: [tier('base', false)] }, 'base')).toBe('')
  expect(pickModel(state, 'base')).toBe('')
})

describe('applyEvent', () => {
  it('appends text and tools and sets the last turn error without mutating the input', () => {
    const initial = { ...state, Chat: { ...chat, turns: [{ ...turn, prompt: 'Older' }, turn] } }
    const before = structuredClone(initial)
    const text = applyEvent(initial, chat.id, event)
    expect(text).not.toBe(initial)
    expect(text.Chat).not.toBe(initial.Chat)
    expect(text.Chat?.turns).not.toBe(initial.Chat.turns)
    expect(text.Chat?.turns?.[0]).toBe(initial.Chat.turns[0])
    expect(text.Chat?.turns?.[1]).not.toBe(turn)
    expect(text.Chat?.turns?.[1]?.reply).toBe('Hello there')

    const tool = applyEvent(text, chat.id, { ...event, Kind: 'tool' })
    const nextTool = applyEvent(tool, chat.id, { ...event, Kind: 'tool', Tool: 'read' })
    const error = applyEvent(nextTool, chat.id, { ...event, Kind: 'error' })
    expect(error.Chat?.turns?.[1]).toEqual({ ...turn, reply: 'Hello there', tools: ['search', 'read'], error: event.Error })
    expect(tool.Chat?.turns?.[1]?.tools).toEqual(['search'])
    expect(nextTool.Chat?.turns?.[1]?.error).toBe('')
    expect(initial).toEqual(before)
  })

  it('returns the same state for an unknown chat ID or unrelated event kind', () => {
    expect(applyEvent(state, 'unknown', event)).toBe(state)
    for (const Kind of ['session', 'usage', 'done', 'fresh']) {
      expect(applyEvent(state, chat.id, { ...event, Kind })).toBe(state)
    }
  })
})

describe('splitBlocks', () => {
  it('extracts a language and preserves surrounding text and code verbatim', () => {
    const blocks: Block[] = [
      { kind: 'text', text: ' Before\n' },
      { kind: 'code', lang: 'ts', text: '  const x = 1\n' },
      { kind: 'text', text: '\nAfter ' },
    ]
    expect(splitBlocks(' Before\n```ts\n  const x = 1\n```\nAfter ')).toEqual(blocks)
  })

  it('keeps an unclosed fence through the end and drops empty text blocks', () => {
    expect(splitBlocks('```\n  unfinished\n')).toEqual([{ kind: 'code', text: '  unfinished\n' }])
    expect(splitBlocks('```\ncode```')).toEqual([{ kind: 'code', text: 'code' }])
  })

  it('keeps unfenced text as is and returns no blocks for an empty string', () => {
    expect(splitBlocks(' Plain\ntext ')).toEqual([{ kind: 'text', text: ' Plain\ntext ' }])
    expect(splitBlocks('')).toEqual([])
  })
})

it('labels outcomes and supplies a fallback chat title', () => {
  expect(['completed', 'failed', 'stopped', 'steered', ''].map(outcomeLabel))
    .toEqual(['Done', 'Failed', 'Stopped', 'Steered', 'Running'])
  expect(chatTitle({ title: 'Project notes' })).toBe('Project notes')
  expect(chatTitle(chat)).toBe('New chat')
})

describe('failoverNotice', () => {
  const base = { turn: 2, from: 'claude', to: 'codex', reason: 'quota', hit: 'usage limit', at: '' }
  it('is null without a handoff', () => {
    expect(failoverNotice({ handoffs: null })).toBeNull()
    expect(failoverNotice({})).toBeNull()
  })
  it('says who took over', () => {
    expect(failoverNotice({ handoffs: [base] })).toEqual({ text: 'codex took over from claude, which hit its usage limit.', pending: false })
  })
  it('asks before an edit chat hands over', () => {
    const n = failoverNotice({ handoffs: [{ ...base, reason: 'auth', pending: true, blocked: 'the failed turn changed files' }] })
    expect(n?.pending).toBe(true)
    expect(n?.text).toContain('claude lost its sign-in. codex can take over, but the failed turn changed files.')
  })
})
