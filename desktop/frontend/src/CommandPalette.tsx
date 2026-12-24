import { useEffect, useMemo, useRef, useState } from 'react'
import { ChatService, ProjectsService } from '../bindings/openrouting/desktop'
import type { ChatSummary, ProjectInfo } from '../bindings/openrouting/desktop/models'
import type { Page } from './App'
import { chatTitle } from './chat'
import { projectName } from './cockpit'
import { timeAgo } from './format'
import { Icon } from './Icon'
import type { IconName } from './Icon'
import { matchItems, shortcutLabel } from './palette'
import type { PaletteItem } from './palette'
import { projectColor } from './platform'

type Item = PaletteItem & { icon?: IconName; color?: string; run: () => void }

const pages: [Page, string][] = [
  ['sessions', 'Sessions'], ['usage', 'Usage'], ['history', 'History'],
  ['run', 'Run brief'], ['accounts', 'Accounts'], ['routes', 'Routes'], ['api', 'API'],
]

// CommandPalette jumps to a page, project or chat with the keyboard. It only
// calls the same handlers the sidebar and status bar already use.
export default function CommandPalette({ onPage, onProject, onNewChat, onOpenChat }: {
  onPage: (page: Page) => void
  onProject: (id: string) => void
  onNewChat: () => void
  onOpenChat: (root: string, chatID: string) => Promise<boolean>
}) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const [projects, setProjects] = useState<ProjectInfo[]>([])
  const [chats, setChats] = useState<ChatSummary[]>([])
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const shortcut = shortcutLabel(document.documentElement.dataset.os)

  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setOpen(value => !value)
      }
    }
    function onRequest() { setOpen(true) }
    window.addEventListener('keydown', onKey)
    window.addEventListener('openroute:palette', onRequest)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('openroute:palette', onRequest)
    }
  }, [])

  useEffect(() => {
    if (!open) return
    setQuery('')
    setActive(0)
    input.current?.focus()
    let live = true
    ProjectsService.List().then(list => { if (live) setProjects(list ?? []) }).catch(() => {})
    ChatService.List('').then(list => { if (live) setChats(list ?? []) }).catch(() => {})
    return () => { live = false }
  }, [open])

  const items = useMemo<Item[]>(() => {
    const all: Item[] = [
      { id: 'new', group: 'Actions', label: 'New chat', icon: 'plus', keywords: 'start', run: onNewChat },
      ...pages.map(([page, label]): Item => ({ id: `page-${page}`, group: 'Go to', label, icon: page, run: () => onPage(page) })),
      ...projects.map((project): Item => ({
        id: `project-${project.ID}`, group: 'Projects', label: project.Name, detail: project.Root,
        color: projectColor(project.Name), run: () => onProject(project.ID),
      })),
      ...[...chats].sort((a, b) => b.Updated.localeCompare(a.Updated)).slice(0, 40).map((chat): Item => ({
        id: `chat-${chat.ID}`, group: 'Chats', label: chatTitle({ title: chat.Title }),
        detail: `${projectName(chat.Project)} · ${timeAgo(chat.Updated)}`, icon: 'chat',
        run: () => { void onOpenChat(chat.Project, chat.ID) },
      })),
    ]
    return matchItems(all, query)
  }, [projects, chats, query, onPage, onProject, onNewChat, onOpenChat])

  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [active, items])

  if (!open) return null

  function choose(item: Item | undefined) {
    if (!item) return
    setOpen(false)
    item.run()
  }

  return <div className="palette-scrim" onMouseDown={event => { if (event.target === event.currentTarget) setOpen(false) }}>
    <div className="palette glass" role="dialog" aria-modal="true" aria-label="Command palette">
      <label className="palette-search">
        <Icon name="search" />
        <input ref={input} value={query} placeholder="Jump to a page, project or chat…" aria-label="Search"
          role="combobox" aria-expanded="true" aria-controls="palette-list"
          aria-activedescendant={items[active] ? `palette-${items[active].id}` : undefined}
          onChange={event => { setQuery(event.target.value); setActive(0) }}
          onKeyDown={event => {
            if (event.key === 'ArrowDown') { event.preventDefault(); setActive(index => Math.min(index + 1, items.length - 1)) }
            else if (event.key === 'ArrowUp') { event.preventDefault(); setActive(index => Math.max(index - 1, 0)) }
            else if (event.key === 'Enter') { event.preventDefault(); choose(items[active]) }
            else if (event.key === 'Escape') { event.preventDefault(); setOpen(false) }
          }} />
        <kbd>esc</kbd>
      </label>
      <div className="palette-list" id="palette-list" role="listbox" ref={list}>
        {items.length === 0 && <p className="palette-empty">No matches</p>}
        {items.map((item, index) => <div key={item.id}>
          {(index === 0 || items[index - 1].group !== item.group) && <div className="palette-group">{item.group}</div>}
          <div id={`palette-${item.id}`} role="option" aria-selected={index === active} className="palette-item"
            onMouseMove={() => { if (index !== active) setActive(index) }} onClick={() => choose(item)}>
            {item.color ? <span className="project-dot" style={{ background: item.color }}>{item.label.slice(0, 1)}</span>
              : item.icon && <Icon name={item.icon} />}
            <span className="palette-label">{item.label}</span>
            {item.detail && <span className="palette-detail">{item.detail}</span>}
          </div>
        </div>)}
      </div>
      <footer className="palette-footer">
        <span><kbd>↑</kbd><kbd>↓</kbd> move</span>
        <span><kbd>↵</kbd> open</span>
        <span className="palette-shortcut"><kbd>{shortcut}</kbd> toggle</span>
      </footer>
    </div>
  </div>
}
