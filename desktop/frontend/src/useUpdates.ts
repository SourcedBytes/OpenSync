import { useCallback, useEffect, useRef, useState } from 'react'
import { UpdateService } from '../bindings/openrouting/desktop'
import type { FailedUpdate, UpdateRelease, UpdateStatus } from '../bindings/openrouting/desktop/models'
import { errorText } from './format'
import { loadUpdatePrefs, saveUpdatePrefs, whatsNew } from './updates'

const checkInterval = 6 * 60 * 60 * 1000

export function useUpdates(existingUser: boolean) {
  const [prefs, setPrefs] = useState(() => loadUpdatePrefs(localStorage))
  const [status, setStatus] = useState<UpdateStatus | null>(null)
  const [manualStatus, setManualStatus] = useState<UpdateStatus | null>(null)
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [lastChecked, setLastChecked] = useState<Date | null>(null)
  const [releaseNotes, setReleaseNotes] = useState<{ current: UpdateRelease; unseen: UpdateRelease[] } | null>(null)
  const [failed, setFailed] = useState<FailedUpdate | null>(null)
  const initialSeen = useRef(prefs.seen)
  const changelog = useRef<Promise<UpdateRelease[] | null> | null>(null)
  const failedUpdate = useRef<Promise<FailedUpdate | null> | null>(null)
  const pendingCheck = useRef<Promise<UpdateStatus> | null>(null)

  useEffect(() => { saveUpdatePrefs(localStorage, prefs) }, [prefs])

  useEffect(() => {
    let active = true
    failedUpdate.current ??= UpdateService.FailedUpdate()
    failedUpdate.current.then(result => {
      if (active) setFailed(result)
    }).catch(() => { /* Rollback information is unavailable. */ })
    return () => { active = false }
  }, [])

  useEffect(() => {
    let active = true
    changelog.current ??= UpdateService.Changelog()
    changelog.current.then(entries => {
      if (!active) return
      // The embedded changelog's first release matches the app version.
      const current = entries?.[0]
      if (!current) return
      setReleaseNotes({ current, unseen: whatsNew(entries, initialSeen.current, current.Version, existingUser) })
      setPrefs(value => ({ ...value, seen: current.Version }))
    }).catch(() => { /* Embedded notes are unavailable. */ })
    return () => { active = false }
  }, [existingUser])

  const runCheck = useCallback(() => {
    if (pendingCheck.current) return pendingCheck.current
    setChecking(true)
    pendingCheck.current = UpdateService.Check().then(result => {
      setStatus(result)
      setLastChecked(new Date())
      return result
    }).finally(() => {
      pendingCheck.current = null
      setChecking(false)
    })
    return pendingCheck.current
  }, [])

  useEffect(() => {
    if (!prefs.auto) return
    let interval: number | undefined
    const autoCheck = () => { runCheck().catch(() => { /* Background checks are advisory. */ }) }
    const timer = window.setTimeout(() => {
      autoCheck()
      interval = window.setInterval(autoCheck, checkInterval)
    }, 3000)
    return () => {
      window.clearTimeout(timer)
      window.clearInterval(interval)
    }
  }, [prefs.auto, runCheck])

  async function check() {
    setError(null)
    setManualStatus(null)
    try {
      const result = await runCheck()
      setManualStatus(result)
      return result
    } catch (err) {
      setError(errorText(err))
      return null
    }
  }

  return {
    status, manualStatus, checking, error, lastChecked, prefs, releaseNotes, failed, check,
    dismissFailed: () => setFailed(null),
    setAuto: (auto: boolean) => setPrefs(value => ({ ...value, auto })),
    setSkipped: (skipped: string) => setPrefs(value => ({ ...value, skipped })),
  }
}
