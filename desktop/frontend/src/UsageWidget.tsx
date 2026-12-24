import { useEffect, useId, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import * as $events from '../bindings/events'
import { ChatService } from '../bindings/openrouting/desktop'
import type { UpdateStatus } from '../bindings/openrouting/desktop/models'
import type { ChatState } from '../bindings/openrouting/internal/chat/models'
import type { Page } from './App'
import { budgetTone, compact, fillTone, percent, scoreTone } from './chat'
import { Icon } from './Icon'
import { useAppearance } from './theme'
import type { useUpdates } from './useUpdates'

const modes = [
  ['system', 'monitor', 'System'],
  ['light', 'sun', 'Light'],
  ['dark', 'moon', 'Dark'],
] as const
const themes = [
  ['eucalyptus', 'Eucalyptus', '#4f8a6e'],
  ['claude', 'Claude', '#c96442'],
  ['breeze', 'Breeze', '#2f7ec8'],
] as const

export type UpdateSettingsProps = {
  updates: ReturnType<typeof useUpdates>
  onViewUpdate: (status: UpdateStatus) => void
  onWhatsNew: () => void
}

export default function UsageWidget({ chatID, onPage, updates, onViewUpdate, onWhatsNew }: UpdateSettingsProps & {
  chatID: string; onPage: (page: Page) => void
}) {
  const [state, setState] = useState<ChatState | null>(null)
  const [open, setOpen] = useState(false)
  const [appearance, setAppearance] = useAppearance()
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const dialog = useRef<HTMLDivElement>(null)
  const dialogID = useId()

  useEffect(() => {
    setState(null)
    if (!chatID) return
    let active = true
    const off = Events.On($events.ChatState, ({ data }) => {
      if (data.Chat?.id === chatID) setState(data)
    })
    ChatService.State(chatID).then(snapshot => {
      if (active) setState(current => current ?? snapshot)
    }).catch(() => { /* A live update can still supply the state. */ })
    return () => {
      active = false
      off()
    }
  }, [chatID])

  useEffect(() => {
    if (!open) return
    dialog.current?.focus()
    function outside(event: PointerEvent) {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false)
    }
    function escape(event: KeyboardEvent) {
      if (event.key === 'Escape') {
        setOpen(false)
        trigger.current?.focus()
      }
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open])

  const current = chatID && state?.Chat?.id === chatID ? state : null
  const chat = current?.Chat
  const fill = current?.Score.Fill ?? 0
  const context = percent(fill, 1)
  const { manualStatus, error, checking, releaseNotes } = updates
  const version = releaseNotes?.current.Version ?? updates.status?.Current
  const manualRelease = manualStatus?.Releases?.[0]

  return <div ref={root}>
    <button ref={trigger} type="button" className="sidebar-row usage-trigger" aria-haspopup="dialog"
      aria-expanded={open} aria-controls={open ? dialogID : undefined} onClick={() => setOpen(!open)}>
      <svg width="16" height="16" viewBox="0 0 16 16" fill="none" strokeWidth="2" aria-hidden="true">
        <circle cx="8" cy="8" r="6" stroke="var(--border-strong)" />
        {context > 0 && <circle cx="8" cy="8" r="6" pathLength="100" stroke={`var(--${fillTone(fill)})`}
          strokeDasharray={`${context} 100`} transform="rotate(-90 8 8)" />}
      </svg>
      <span>{chat ? `${compact(Math.round(fill * chat.context_window))} / ${compact(chat.context_window)}` :
        chatID ? 'Context usage unavailable' : 'No chat open'}</span>
      {chat && <span className="usage-percent">{context}%</span>}
      <Icon name="settings" size={14} />
    </button>
    {open && <div ref={dialog} id={dialogID} className="usage-popover" role="dialog" tabIndex={-1}
      aria-label="Usage and settings">
      {current && chat && <section className="usage-section">
        <h2>Context usage</h2>
        <Meter label="Confidence" value={`${current.Score.Value} / 100`}
          width={percent(current.Score.Value, 100)} tone={scoreTone(current.Score.Value)} />
        <Meter label="Context" value={`${context}% full`} width={context} tone={fillTone(fill)} />
        <Meter label="Budget" value={`${compact(current.Used)} / ${compact(chat.budget)}`}
          width={percent(current.Used, chat.budget)} tone={budgetTone(current.BudgetState)} />
        <p>Higher models unlock at higher confidence.</p>
      </section>}
      <section className="usage-section">
        <h2>Appearance</h2>
        <div className="usage-modes" role="group" aria-label="Color mode">
          {modes.map(([mode, icon, label]) => <button key={mode} type="button" aria-pressed={appearance.mode === mode}
            onClick={() => setAppearance({ ...appearance, mode })}><Icon name={icon} size={12} /> {label}</button>)}
        </div>
        <div className="usage-themes" role="group" aria-label="Theme">
          {themes.map(([theme, label, color]) => <button key={theme} type="button" aria-label={label}
            aria-pressed={appearance.theme === theme} style={{ backgroundColor: color }}
            onClick={() => setAppearance({ ...appearance, theme })} />)}
        </div>
      </section>
      <button type="button" className="sidebar-row usage-wide" role="switch" aria-checked={appearance.wide}
        onClick={() => setAppearance({ ...appearance, wide: !appearance.wide })}>
        Wide mode <span className="usage-switch" aria-hidden="true" />
      </button>
      <section className="usage-section">
        <h2>Updates</h2>
        <p>{version ? `openroute ${version}` : 'openroute'}</p>
        <div className="usage-update-actions">
          <button type="button" disabled={checking} onClick={() => { void updates.check() }}>Check for updates</button>
          <button type="button" disabled={!releaseNotes} aria-haspopup="dialog"
            onClick={() => { setOpen(false); onWhatsNew() }}>What's new</button>
        </div>
        <div className="usage-update-result">
          <p role="status">{error ?? (manualRelease ? `${manualRelease.Version} is available` : manualStatus ? 'You have the latest version.' : '')}</p>
          {manualStatus && manualRelease && <button type="button" aria-haspopup="dialog"
            onClick={() => { setOpen(false); onViewUpdate(manualStatus) }}>View</button>}
        </div>
        <button type="button" className="sidebar-row usage-wide" role="switch" aria-checked={updates.prefs.auto}
          onClick={() => updates.setAuto(!updates.prefs.auto)}>
          Check automatically <span className="usage-switch" aria-hidden="true" />
        </button>
        <p>Asks GitHub for new versions. No account or usage data is sent.</p>
      </section>
      <div className="usage-links">
        {(['accounts', 'routes'] as const).map(page => <button key={page} type="button" className="sidebar-row"
          onClick={() => { setOpen(false); onPage(page) }}>
          <Icon name={page} /> {page === 'accounts' ? 'Accounts' : 'Routes'}
        </button>)}
      </div>
    </div>}
  </div>
}

function Meter({ label, value, width, tone }: { label: string; value: string; width: number; tone: ReturnType<typeof scoreTone> }) {
  return <div className="usage-meter">
    <div><span>{label}</span><span>{value}</span></div>
    <div className="usage-bar" aria-hidden="true"><span style={{ width: `${width}%`, background: `var(--${tone})` }} /></div>
  </div>
}
