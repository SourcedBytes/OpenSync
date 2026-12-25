import { useEffect, useId, useRef, useState } from 'react'
import { Browser, Events } from '@wailsio/runtime'
import { UpdateService } from '../bindings/openrouting/desktop'
import type { FailedUpdate, UpdateRelease, UpdateStatus } from '../bindings/openrouting/desktop/models'
import { errorText } from './format'
import MarkdownText from './Markdown'

export type UpdateDialogContent =
  | { mode: 'available'; status: UpdateStatus; newest: UpdateRelease }
  | { mode: 'whatsNew'; current: string; entries: UpdateRelease[] }
  | { mode: 'failed'; failed: FailedUpdate }

type Progress = { phase: 'Downloading…' | 'Checking the download…' | 'Installing…'; percent?: number }

export default function UpdateDialog({ content, onClose, onSkip }: {
  content: UpdateDialogContent
  onClose: () => void
  onSkip: (version: string) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const title = useId()
  const [progress, setProgress] = useState<Progress | null>(null)
  const [error, setError] = useState<string | null>(null)
  const available = content.mode === 'available' ? content : null
  const failed = content.mode === 'failed' ? content.failed : null
  const entries = content.mode === 'available' ? content.status.Releases : content.mode === 'whatsNew' ? content.entries : null
  const installing = progress !== null

  useEffect(() => {
    const el = dialog.current
    el?.showModal()
    return () => el?.close()
  }, [])

  async function install(version: string) {
    setError(null)
    setProgress({ phase: 'Downloading…' })
    const offDownload = Events.On('wails:updater:download-progress', ({ data }) => {
      const { written, total } = data as { written: number; total: number }
      const percent = total > 0 ? Math.round(Math.min(100, Math.max(0, written / total * 100))) : undefined
      setProgress(current => current?.phase === 'Downloading…' ? { ...current, percent } : current)
    })
    const offVerify = Events.On('wails:updater:verifying', () => {
      setProgress(current => current && { ...current, phase: 'Checking the download…' })
    })
    const offInstall = Events.On('wails:updater:installing', () => {
      setProgress(current => current && { ...current, phase: 'Installing…' })
    })
    try {
      await UpdateService.Install(version)
    } catch (err) {
      setError(errorText(err))
      setProgress(null)
    } finally {
      offDownload()
      offVerify()
      offInstall()
    }
  }

  return <dialog ref={dialog} className="login-dialog update-dialog" aria-labelledby={title} onCancel={event => {
    event.preventDefault()
    if (!installing) onClose()
  }}>
    <h2 id={title}>{content.mode === 'available' ? `openroute ${content.newest.Version} is available`
      : content.mode === 'failed' ? `openroute ${content.failed.Version} wasn't installed`
      : `What's new in openroute ${content.current}`}</h2>
    {available && <p>You have {available.status.Current}.</p>}
    {failed ? <p>The update couldn't be finished, so you still have openroute {failed.Current}. You can download {failed.Version} and install it yourself.</p>
    : <div className="update-notes" role="region" aria-label="Release notes" tabIndex={0} {...(installing ? { inert: '' } : {})}>
      {entries?.map(entry => <section key={entry.Version} className="update-release">
        <h3>{entry.Version} <time>{entry.Date}</time></h3>
        <MarkdownText text={entry.Notes} />
      </section>)}
    </div>}
    {available && !available.status.CanInstall && <p>{available.status.Blocked}</p>}
    {error !== null && <p role="alert">{error}</p>}
    {progress && <div className="update-progress">
      <p role="status">{progress.phase} {progress.percent === undefined ? '' : `${progress.percent}%`}</p>
      <progress aria-label="Update progress" max={100} value={progress.percent} />
    </div>}
    <div className="login-actions update-actions">
      {available ? <>
        {available.status.CanInstall && <button type="button" className="accounts-primary" disabled={installing}
          onClick={() => { void install(available.newest.Version) }}>Update and restart</button>}
        {(!available.status.CanInstall || error !== null) && <button type="button" disabled={installing}
          className={available.status.CanInstall ? undefined : 'accounts-primary'}
          onClick={() => Browser.OpenURL(available.newest.URL)}>Open download page</button>}
        <button type="button" disabled={installing} onClick={() => onSkip(available.newest.Version)}>Skip this version</button>
        <button type="button" disabled={installing} onClick={onClose}>Later</button>
      </> : <>
        {failed && <button type="button" className="accounts-primary"
          onClick={() => Browser.OpenURL(failed.URL)}>Open download page</button>}
        <button type="button" onClick={onClose}>Close</button>
      </>}
    </div>
  </dialog>
}
