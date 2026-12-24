import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Events } from '@wailsio/runtime'
import * as $events from '../../bindings/events'
import { AccountsService, ChatService } from '../../bindings/openrouting/desktop'
import type { ChatAccount } from '../../bindings/openrouting/desktop/models'
import type { Chat, ChatState } from '../../bindings/openrouting/internal/chat/models'
import { applyEvent, budgetTone, chatTitle, compact, failoverNotice, pickModel, signInCommand } from '../chat'
import ChatTurn from '../ChatTurn'
import Composer, { ContextMeter } from '../Composer'
import { errorText } from '../format'
import { Icon } from '../Icon'
import ModelPicker from '../ModelPicker'
import { useProjectRoot } from '../project'
import { elapsed, withAttachments } from '../tools'

type ChatSelection = { chatID: string; onChat: (id: string) => void; onAccounts: () => void }
const signInCommandError = "Sign-in doesn't work inside a chat. Sign in on the Accounts page."

export default function ChatPage({ projectID, chatID, onChat, onAccounts }: ChatSelection & { projectID: string }) {
  const { root, error } = useProjectRoot(projectID)
  if (!root) return <div className="page"><div className="card">
    {root === undefined ? 'Loading project…' : 'Pick a project in the sidebar to chat in its folder.'}
    {error && <p role="status">{error}</p>}
  </div></div>
  return <ProjectChat key={JSON.stringify([root, chatID])} root={root} chatID={chatID} onChat={onChat} onAccounts={onAccounts} />
}

function ProjectChat({ root, chatID, onChat, onAccounts }: ChatSelection & { root: string }) {
  const [state, setState] = useState<ChatState | null>(null)
  const [error, setError] = useState('')
  const selection = useRef(0)

  useEffect(() => {
    if (!chatID) return () => { ++selection.current }
    const request = selection.current
    const offEvent = Events.On($events.ChatEvent, ({ data }) => {
      const { ID, Event } = data
      if (ID !== chatID) return
      if (Event.Kind === 'fresh') {
        onChat(Event.Text)
      } else {
        setState(current => current && applyEvent(current, ID, Event))
      }
    })
    const offState = Events.On($events.ChatState, ({ data }) => {
      if (data.Chat?.id === chatID) setState(data)
    })
    ChatService.State(chatID).then(snapshot => {
      if (request === selection.current) setState(current => current ?? snapshot)
    }).catch(cause => {
      if (request === selection.current) setError(errorText(cause))
    })
    return () => {
      offEvent()
      offState()
      ++selection.current
    }
  }, [chatID, onChat])

  async function create(account: string, mode: 'read' | 'edit', budget: number, prompt: string) {
    const request = selection.current
    setError('')
    try {
      const next = await ChatService.New(root, account, mode, budget)
      if (!next.Chat) throw new Error('Could not create chat.')
      if (request !== selection.current) return
      const id = next.Chat.id
      await ChatService.Send(id, prompt, pickModel(next, ''))
      if (request === selection.current) onChat(id)
    } catch (cause) {
      if (request === selection.current) setError(errorText(cause))
    }
  }

  async function deleteChat(id: string) {
    if (!window.confirm('Delete this chat?')) return
    const request = selection.current
    await ChatService.Delete(id)
    if (request === selection.current) onChat('')
  }

  if (!chatID) return <NewChat root={root} create={create} error={error} reportError={setError} onAccounts={onAccounts} />
  if (state?.Chat) return <Conversation key={state.Chat.id} root={root} state={state} error={error} reportError={setError}
    deleteChat={deleteChat} onAccounts={onAccounts} />
  return <div className="page">{error ? <ChatError error={error} /> : <div className="card">Loading chat…</div>}</div>
}

function ChatError({ error, onAccounts }: { error: string; onAccounts?: () => void }) {
  return error ? <p className="chat-action-error" role="status">
    {error}
    {error === signInCommandError && onAccounts && <> <button type="button" className="chat-accounts-link" onClick={onAccounts}>Open Accounts</button></>}
  </p> : null
}

function NewChat({ root, create, error, reportError, onAccounts }: {
  root: string
  create: (account: string, mode: 'read' | 'edit', budget: number, prompt: string) => Promise<void>
  error: string
  reportError: (error: string) => void
  onAccounts: () => void
}) {
  const [accounts, setAccounts] = useState<ChatAccount[] | null>(null)
  const [account, setAccount] = useState('')
  const [statuses, setStatuses] = useState<Awaited<ReturnType<typeof AccountsService.Statuses>> | null>(null)
  const [mode, setMode] = useState<'read' | 'edit'>('read')
  const [budget, setBudget] = useState('300000')
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState('')
  const [attachments, setAttachments] = useState<string[]>([])
  const folder = root.split(/[\\/]/).filter(Boolean).pop() ?? root
  const validBudget = Number.isSafeInteger(Number(budget)) && Number(budget) > 0

  useEffect(() => {
    let active = true
    ChatService.Accounts(root).then(list => {
      if (!active) return
      setAccounts(list ?? [])
      setAccount(list?.[0]?.Name ?? '')
      if (list?.length) void AccountsService.Statuses(root).then(next => {
        if (!active) return
        setStatuses(next)
        const signedIn = list.find(item => next?.[item.Name]?.State === 'signed in')
        if (signedIn) setAccount(current => next?.[current]?.State === 'not signed in' ? signedIn.Name : current)
      }, () => { /* Status checks are advisory. */ })
    }).catch((cause: unknown) => {
      if (active) reportError(errorText(cause))
    })
    return () => { active = false }
  }, [root, reportError])

  async function submit() {
    const text = draft.trim()
    if (signInCommand(text)) return reportError(signInCommandError)
    if (!account || busy || !validBudget || !text) return
    setBusy(true)
    try { await create(account, mode, Number(budget), withAttachments(text, attachments)) } finally { setBusy(false) }
  }

  return <section className="chat-start">
    <header>
      <h2>What should we work on?</h2>
      <p className="chat-folder"><Icon name="folder" size={14} />{folder}</p>
    </header>
    <div>
      <ChatError error={error} onAccounts={onAccounts} />
      {accounts?.length ? <Composer value={draft} onChange={setDraft} onSubmit={() => void submit()}
        root={root} attachments={attachments} onAttachments={setAttachments}
        disabled={!account || busy || !validBudget} placeholder="Describe what you want to work on…"
        chips={<>
          <select className="composer-chip" aria-label="Account" value={account} disabled={busy}
            onChange={event => setAccount(event.target.value)}>
            {accounts.map(item => <option key={item.Name} value={item.Name}>
              {item.Name} ({item.CLI}){statuses?.[item.Name]?.State === 'not signed in' ? ' — not signed in' : ''}
            </option>)}
          </select>
          <button type="button" className="composer-chip" disabled={busy} onClick={() => setMode(current => current === 'read' ? 'edit' : 'read')}>
            {mode === 'read' && <Icon name="lock" size={13} />}{mode === 'edit' ? 'Can edit files' : 'Read only'}
          </button>
          <label className="composer-chip">Budget
            <input type="number" min={1} aria-label="Token budget" value={budget} disabled={busy}
              onChange={event => setBudget(event.target.value)} />
          </label>
        </>} /> : accounts ? <p className="chat-start-status">Add a Claude Code or Codex account on the Accounts page.</p> :
        !error && <p className="chat-start-status" role="status">Loading accounts…</p>}
      {statuses?.[account]?.State === 'not signed in' && <p className="chat-sign-in-hint">
        {account} isn't signed in.{' '}
        <button type="button" className="chat-accounts-link" onClick={onAccounts}>Sign in on the Accounts page</button>
      </p>}
    </div>
  </section>
}

function Conversation({ root, state, error, reportError, deleteChat, onAccounts }: {
  root: string
  state: ChatState
  error: string
  reportError: (error: string) => void
  deleteChat: (id: string) => Promise<void>
  onAccounts: () => void
}) {
  const [selectedModel, setSelectedModel] = useState('')
  const [draft, setDraft] = useState('')
  const [attachments, setAttachments] = useState<string[]>([])
  const [budget, setBudget] = useState('')
  const [sending, setSending] = useState(false)
  const [titleSlot, setTitleSlot] = useState<HTMLElement | null>(null)
  const [rightSlot, setRightSlot] = useState<HTMLElement | null>(null)
  const messages = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const chat = state.Chat
  const turns = chat?.turns

  useEffect(() => {
    setTitleSlot(document.getElementById('topbar-title-slot'))
    setRightSlot(document.getElementById('topbar-right-slot'))
  }, [])

  useLayoutEffect(() => {
    const pane = messages.current
    const list = content.current
    if (!pane || !list) return
    const scrollToBottom = () => { if (follow.current) pane.scrollTop = pane.scrollHeight }
    scrollToBottom()
    const observer = new ResizeObserver(scrollToBottom)
    observer.observe(pane)
    observer.observe(list)
    return () => observer.disconnect()
  }, [])

  if (!chat) return null
  const { id } = chat
  const { Running, Used, BudgetState } = state
  const model = pickModel(state, selectedModel)
  const over = BudgetState === 'over'

  async function act(action: () => Promise<unknown>) {
    reportError('')
    try { await action() } catch (cause) { reportError(errorText(cause)) }
  }

  async function submit() {
    const text = draft.trim()
    if (signInCommand(text)) return reportError(signInCommandError)
    if (!text || over || sending) return
    setSending(true)
    const prompt = withAttachments(text, attachments)
    try {
      await act(async () => {
        if (Running) await ChatService.Steer(id, prompt)
        else await ChatService.Send(id, prompt, model)
        setDraft(current => current === draft ? '' : current)
        setAttachments([])
      })
    } finally { setSending(false) }
  }

  async function retry(prompt: string) {
    if (Running || over || sending) return
    setSending(true)
    try { await act(() => ChatService.Send(id, prompt, model)) } finally { setSending(false) }
  }

  const lastTurn = turns?.[turns.length - 1]

  return <section className="chat-open">
    <ModelPicker state={state} value={model} onChange={setSelectedModel} disabled={Running || sending}
      onFresh={() => void act(() => ChatService.Fresh(id))} />
    {titleSlot && createPortal(<div className="chat-top-title">
      {chatTitle(chat)} <span>· {chat.account} · {chat.mode === 'edit' ? 'Can edit files' : 'Read only'}</span>
    </div>, titleSlot)}
    {rightSlot && createPortal(<>
      {Running && lastTurn && <RunningPill started={lastTurn.started} />}
      <button type="button" className="chat-quiet" aria-label="Delete chat"
        onClick={() => void act(() => deleteChat(id))}><Icon name="x" size={14} />Delete</button>
    </>, rightSlot)}

    <div className="chat-scroll" ref={messages} onScroll={event => {
      const pane = event.currentTarget
      follow.current = pane.scrollHeight - pane.scrollTop - pane.clientHeight <= 24
    }}>
      <div className="chat-turns" ref={content}>
        {turns?.map((turn, index) => <ChatTurn key={index} turn={turn} chatID={id} index={index} root={root}
          running={Running && index === turns.length - 1} last={index === turns.length - 1}
          onRetry={over || sending ? undefined : prompt => void retry(prompt)} onAccounts={onAccounts} />)}
      </div>
    </div>

    <div className="chat-dock">
      <FailoverNotice chat={chat} disabled={Running || sending} onConfirm={() => void act(() => ChatService.ConfirmFailover(id))} />
      <ChatError error={error} onAccounts={onAccounts} />
      <Composer value={draft} onChange={setDraft} onSubmit={() => void submit()} running={Running} disabled={over || sending}
        onStop={() => void act(() => ChatService.Stop(id))}
        placeholder={Running ? 'Steer the running turn…' : 'Reply… (Enter to send)'}
        root={root} attachments={attachments} onAttachments={setAttachments}
        chips={<>
          <span className="composer-chip" title="Token budget">
            <span className={`chat-budget-dot chat-${budgetTone(BudgetState)}`} aria-hidden="true" />
            {compact(Used)} / {compact(chat.budget)}
          </span>
          {state.Score.Fill > 0 && <ContextMeter fill={state.Score.Fill} />}
        </>}
        inputReplacement={over ? <form className="chat-raise-budget" onSubmit={event => {
          event.preventDefault()
          void act(() => ChatService.SetBudget(id, Number(budget)))
        }}>
          <span>Token budget used up.</span>
          <input type="number" aria-label="New token budget" min={Used + 1} required value={budget} onChange={event => setBudget(event.target.value)} />
          <button type="submit">Raise budget</button>
        </form> : undefined} />
    </div>
  </section>
}

function FailoverNotice({ chat, disabled, onConfirm }: { chat: Pick<Chat, 'handoffs'>; disabled: boolean; onConfirm: () => void }) {
  const notice = failoverNotice(chat)
  if (!notice) return null
  return <p className={`chat-failover${notice.pending ? ' chat-failover-pending' : ''}`} role="status">
    {notice.text}
    {notice.pending && <button type="button" disabled={disabled} onClick={onConfirm}>Let it take over</button>}
  </p>
}

function RunningPill({ started }: { started: string }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])
  const since = Date.parse(started)
  return <span className="chat-running-pill" role="status">
    <span className="status-dot" data-live="true" aria-hidden="true" />
    Running{Number.isFinite(since) && since > 0 && ` · ${elapsed(now - since)}`}
  </span>
}
