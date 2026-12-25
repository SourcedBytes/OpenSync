import { useEffect, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import { APIService, ProjectsService } from '../bindings/openrouting/desktop'
import type { UpdateStatus } from '../bindings/openrouting/desktop/models'
import { loadApiPrefs } from './api'
import Sidebar from './Sidebar'
import TopBar from './TopBar'
import { Icon } from './Icon'
import RightPanel, { clampPanelWidth } from './RightPanel'
import UsagePage from './pages/UsagePage'
import HistoryPage from './pages/HistoryPage'
import RunPage from './pages/RunPage'
import AccountsPage from './pages/AccountsPage'
import RoutesPage from './pages/RoutesPage'
import ApiPage from './pages/ApiPage'
import ChatPage from './pages/ChatPage'
import SessionsPage from './pages/SessionsPage'
import StatusBar from './StatusBar'
import CommandPalette from './CommandPalette'
import { shortcutLabel } from './palette'
import UpdateDialog, { type UpdateDialogContent } from './UpdateDialog'
import { offered, updatePrefsKey } from './updates'
import { useUpdates } from './useUpdates'

export type Page = 'chat' | 'run' | 'usage' | 'history' | 'accounts' | 'routes' | 'sessions' | 'api'

const titles: Record<Page, string> = { chat: 'Chat', run: 'Run brief', usage: 'Usage', history: 'History', accounts: 'Accounts', routes: 'Routes', sessions: 'Sessions', api: 'API' }

export default function App() {
  const [existingUser] = useState(() => {
    for (let i = 0; i < localStorage.length; i++) {
      const key = localStorage.key(i)
      if (key?.startsWith('openroute.') && key !== updatePrefsKey) return true
    }
    return false
  })
  const updates = useUpdates(existingUser)
  const [updateDialog, setUpdateDialog] = useState<UpdateDialogContent | null>(null)
  const [dismissedUnseen, setDismissedUnseen] = useState(false)
  const [page, setPage] = useState<Page>(() => {
    const saved = localStorage.getItem('openroute.page')
    return saved && saved in titles ? saved as Page : 'usage'
  })
  const [projectID, setProjectID] = useState(() => localStorage.getItem('openroute.project') ?? '')
  const [chatID, setChatID] = useState(() => localStorage.getItem(`openroute.chat.${projectID}`) ?? '')
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem('openroute.sidebar') === 'true')
  const [panel, setPanel] = useState(() => localStorage.getItem('openroute.panel') === 'true')
  const [panelWidth, setPanelWidth] = useState(() => {
    const saved = Number(localStorage.getItem('openroute.panelWidth') || '380')
    return Number.isFinite(saved) ? clampPanelWidth(saved) : 380
  })
  const apiAutostartChecked = useRef(false)

  useEffect(() => {
    if (apiAutostartChecked.current) return
    apiAutostartChecked.current = true
    const p = loadApiPrefs()
    if (p.autostart) APIService.Start(p.port).catch(() => {})
  }, [])

  useEffect(() => {
    localStorage.setItem('openroute.page', page)
  }, [page])

  useEffect(() => {
    localStorage.setItem('openroute.project', projectID)
  }, [projectID])

  useEffect(() => {
    if (projectID) localStorage.setItem(`openroute.chat.${projectID}`, chatID)
  }, [projectID, chatID])

  useEffect(() => {
    localStorage.setItem('openroute.sidebar', String(collapsed))
  }, [collapsed])

  useEffect(() => {
    localStorage.setItem('openroute.panel', String(panel))
  }, [panel])

  useEffect(() => {
    localStorage.setItem('openroute.panelWidth', String(panelWidth))
  }, [panelWidth])

  function selectProject(id: string) {
    if (id === projectID) return
    setProjectID(id)
    setChatID(localStorage.getItem(`openroute.chat.${id}`) ?? '')
  }

  async function openChat(root: string, chatID: string) {
    const projects = await ProjectsService.List()
    const project = projects?.find(project => project.Root === root)
    if (!project) return false
    selectProject(project.ID)
    setChatID(chatID)
    setPage('chat')
    return true
  }

  const update = offered(updates.status?.Releases ?? null, updates.prefs.skipped)
  const notes = updates.releaseNotes
  const dialog: UpdateDialogContent | null = updateDialog
    ?? (updates.failed && { mode: 'failed', failed: updates.failed })
    ?? (!dismissedUnseen && notes?.unseen.length
      ? { mode: 'whatsNew', current: notes.current.Version, entries: notes.unseen }
      : null)

  function viewUpdate(status: UpdateStatus) {
    const newest = status.Releases?.[0]
    if (newest) setUpdateDialog({ mode: 'available', status, newest })
  }

  function closeUpdate() {
    if (dialog?.mode === 'failed') updates.dismissFailed()
    if (dialog?.mode === 'whatsNew') setDismissedUnseen(true)
    setUpdateDialog(null)
  }

  return (
    <div className="app-frame">
    <div className="shell" data-collapsed={collapsed} data-panel={panel}
      style={{ '--panel-width': `${panelWidth}px` } as CSSProperties}>
      <Sidebar page={page} onPage={setPage} projectID={projectID} onProject={selectProject}
        chatID={chatID} onChat={setChatID} onCollapse={() => setCollapsed(true)} updates={updates}
        onViewUpdate={viewUpdate} onWhatsNew={() => {
          if (notes) setUpdateDialog({ mode: 'whatsNew', current: notes.current.Version, entries: [notes.current] })
        }} />
      <main className="center">
        <TopBar title={titles[page]} onExpand={collapsed ? () => setCollapsed(false) : undefined}
          left={<button type="button" className="shell-icon-button" aria-label="Search and jump"
            title={`Search and jump (${shortcutLabel(document.documentElement.dataset.os)})`}
            onClick={() => window.dispatchEvent(new Event('openroute:palette'))}><Icon name="search" /></button>}
          right={<button type="button" className="shell-icon-button" aria-label={panel ? 'Hide files panel' : 'Show files panel'}
            aria-pressed={panel} onClick={() => setPanel((open) => !open)}><Icon name="panelRight" /></button>} />
        <div className="center-body" data-page={page}>
          {page === 'chat' && <ChatPage key={projectID} projectID={projectID} chatID={chatID} onChat={setChatID}
            onAccounts={() => setPage('accounts')} />}
          {page === 'run' && <RunPage projectID={projectID} />}
          {page === 'usage' && <UsagePage projectID={projectID} />}
          {page === 'history' && <HistoryPage projectID={projectID} />}
          {page === 'accounts' && <AccountsPage projectID={projectID} />}
          {page === 'routes' && <RoutesPage projectID={projectID} />}
          {page === 'api' && <ApiPage />}
          {page === 'sessions' && <SessionsPage onOpenChat={openChat} />}
        </div>
      </main>
      {panel && <RightPanel key={projectID} projectID={projectID} width={panelWidth} onWidth={setPanelWidth} onClose={() => setPanel(false)} />}
    </div>
    <StatusBar onOpenChat={openChat} onPage={setPage} updateVersion={update?.Version}
      onUpdate={() => { if (updates.status) viewUpdate(updates.status) }} />
    {dialog && <UpdateDialog key={dialog.mode} content={dialog} onClose={closeUpdate}
      onSkip={version => { updates.setSkipped(version); closeUpdate() }} />}
    <CommandPalette onPage={setPage} onProject={selectProject} onOpenChat={openChat}
      onNewChat={() => { setPage('chat'); setChatID('') }} />
    </div>
  )
}
