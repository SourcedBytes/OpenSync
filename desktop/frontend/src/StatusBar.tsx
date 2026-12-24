import { useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import * as $events from '../bindings/events'
import { APIService, ChatService, RunService } from '../bindings/openrouting/desktop'
import type { APIStatus, ChatSummary, RunSnapshot } from '../bindings/openrouting/desktop/models'
import type { Page } from './App'
import { chatTitle, compact } from './chat'
import { projectName } from './cockpit'
import { errorText, timeAgo } from './format'

// StatusBar shows what is running across every project: the same chats and
// run the Sessions page's Live tab lists, read from the same services.
export default function StatusBar({ onOpenChat, onPage, updateVersion, onUpdate }: {
  onOpenChat: (root: string, chatID: string) => Promise<boolean>
  onPage: (page: Page) => void
  updateVersion?: string
  onUpdate: () => void
}) {
  const [chats, setChats] = useState<ChatSummary[]>([])
  const [run, setRun] = useState<RunSnapshot | null>(null)
  const [api, setApi] = useState<APIStatus | null>(null)
  const [open, setOpen] = useState(false)
  const [error, setError] = useState('')
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    let active = true
    let pending = false
    async function poll() {
      if (pending) return
      pending = true
      try {
        const status = await APIService.Status()
        if (active) setApi(status)
      } catch { /* The API page reports status errors. */ }
      finally { pending = false }
    }
    void poll()
    const timer = window.setInterval(poll, 5000)
    return () => { active = false; window.clearInterval(timer) }
  }, [])

  useEffect(() => {
    let active = true
    let loading = false
    let queued = false
    let timer = 0
    let runRequest = 0

    async function refreshChats() {
      if (loading) { queued = true; return }
      loading = true
      try {
        const list = await ChatService.List('')
        if (active) setChats((list ?? []).filter(chat => chat.Running))
      } catch { /* The bar is advisory; the Sessions page reports errors. */ }
      finally {
        loading = false
        if (active && queued) { queued = false; void refreshChats() }
      }
    }
    // Chat state events arrive with every streamed token; refresh at most once a second.
    function scheduleChats() {
      if (timer) return
      timer = window.setTimeout(() => { timer = 0; void refreshChats() }, 1000)
    }
    async function refreshRun() {
      const request = ++runRequest
      try {
        const latest = await RunService.Latest()
        if (active && request === runRequest) setRun(latest && latest.Done === null ? latest : null)
      } catch { /* Same as above. */ }
    }

    const offChat = Events.On($events.ChatState, scheduleChats)
    const offRun = Events.On($events.RunDone, refreshRun)
    let seenRun = 0
    const offOutput = Events.On($events.RunOutput, ({ data }) => {
      if (data.ID !== seenRun) { seenRun = data.ID; void refreshRun() }
    })
    void refreshChats()
    void refreshRun()
    return () => { active = false; window.clearTimeout(timer); offChat(); offRun(); offOutput() }
  }, [])

  const count = chats.length + Number(run !== null)
  useEffect(() => { if (!count) setOpen(false) }, [count])

  useEffect(() => {
    if (!open) return
    function outside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false)
    }
    function escape(event: KeyboardEvent) {
      if (event.key === 'Escape') { setOpen(false); trigger.current?.focus() }
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open])

  async function act(action: () => Promise<unknown>) {
    setError('')
    try { await action() } catch (cause) { setError(errorText(cause)) }
  }

  const tokens = chats.reduce((total, chat) => total + chat.Used, 0)

  return <footer className="status-bar num" ref={root}>
    <button type="button" ref={trigger} className="status-item" aria-haspopup="dialog" aria-expanded={open}
      disabled={!count} onClick={() => setOpen(current => !current)}>
      <span className="status-dot" data-live={count > 0} aria-hidden="true" />
      {count ? <strong>{count} running</strong> : 'Nothing running'}
    </button>
    {run && <button type="button" className="status-item" onClick={() => onPage('run')}>
      openroute run · {run.Kind} · {projectName(run.Root)} · {timeAgo(run.Started)}
    </button>}
    {chats.slice(0, 3).map(chat => <button type="button" key={chat.ID} className="status-item"
      onClick={() => void act(() => onOpenChat(chat.Project, chat.ID))}>
      {chatTitle({ title: chat.Title })} · {chat.Account}
    </button>)}
    {chats.length > 3 && <span className="status-item">+{chats.length - 3} more</span>}
    <span className="status-spacer" />
    {error && <span className="status-item status-error" role="status">{error}</span>}
    {chats.length > 0 && <span className="status-item">{compact(tokens)} tokens in running chats</span>}
    {api?.Running && <button type="button" className="status-item" onClick={() => onPage('api')}>
      <span className="status-dot" data-live="true" aria-hidden="true" />API :{api.Port}{api.Active > 0 ? ` · ${api.Active} running` : ''}
    </button>}
    {updateVersion && <button type="button" className="status-item status-update" aria-haspopup="dialog"
      onClick={onUpdate}>Update to {updateVersion}</button>}
    <button type="button" className="status-item" onClick={() => onPage('sessions')}>Sessions</button>

    {open && count > 0 && <div className="status-popover" role="dialog" aria-label="Running now">
      {run && <section className="status-entry">
        <div className="status-entry-head"><span className="status-dot" data-live="true" aria-hidden="true" />
          <strong>openroute run · {run.Kind}</strong><span>{projectName(run.Root)}</span></div>
        <p>Started {timeAgo(run.Started)} ago</p>
        <div className="status-entry-actions">
          <button type="button" onClick={() => { setOpen(false); onPage('run') }}>Open</button>
          <button type="button" className="status-danger" onClick={() => void act(() => RunService.Cancel(run.ID))}>Cancel</button>
        </div>
      </section>}
      {chats.map(chat => <section className="status-entry" key={chat.ID}>
        <div className="status-entry-head"><span className="status-dot" data-live="true" aria-hidden="true" />
          <strong>{chatTitle({ title: chat.Title })}</strong><span>{projectName(chat.Project)}</span></div>
        <p>{chat.Account} · {chat.Model || 'default model'} · {compact(chat.Used)} / {compact(chat.Budget)} tokens · score {chat.Score}</p>
        <div className="status-entry-actions">
          <button type="button" onClick={() => { setOpen(false); void act(() => onOpenChat(chat.Project, chat.ID)) }}>Open</button>
          <button type="button" className="status-danger" onClick={() => void act(() => ChatService.Stop(chat.ID))}>Stop</button>
        </div>
      </section>)}
    </div>}
  </footer>
}
