import type { UpdateRelease } from '../bindings/openrouting/desktop/models'

export type UpdatePrefs = { auto: boolean; skipped: string; seen: string }

export const updatePrefsKey = 'openroute.updates'
const defaults: UpdatePrefs = { auto: true, skipped: '', seen: '' }

export function loadUpdatePrefs(storage: Pick<Storage, 'getItem'>): UpdatePrefs {
  try {
    const raw = storage.getItem(updatePrefsKey)
    const value: unknown = raw === null ? null : JSON.parse(raw)
    if (!value || typeof value !== 'object') return { ...defaults }
    const { auto, skipped, seen } = value as Partial<UpdatePrefs>
    return {
      auto: typeof auto === 'boolean' ? auto : defaults.auto,
      skipped: typeof skipped === 'string' ? skipped : defaults.skipped,
      seen: typeof seen === 'string' ? seen : defaults.seen,
    }
  } catch {
    return { ...defaults }
  }
}

export function saveUpdatePrefs(storage: Pick<Storage, 'setItem'>, prefs: UpdatePrefs): void {
  storage.setItem(updatePrefsKey, JSON.stringify(prefs))
}

export function compareVersions(a: string, b: string): number {
  const x = /^(\d+)\.(\d+)\.(\d+)$/.exec(a)
  const y = /^(\d+)\.(\d+)\.(\d+)$/.exec(b)
  if (!x || !y) return Number(!!x) - Number(!!y)
  for (let i = 1; i <= 3; i++) {
    const left = BigInt(x[i]), right = BigInt(y[i])
    if (left !== right) return left < right ? -1 : 1
  }
  return 0
}

export function offered(releases: UpdateRelease[] | null, skipped: string): UpdateRelease | null {
  const newest = releases?.[0]
  return newest && compareVersions(newest.Version, skipped) > 0 ? newest : null
}

export function whatsNew(changelog: UpdateRelease[] | null, seen: string, current: string, existingUser: boolean): UpdateRelease[] {
  if (!seen) return existingUser ? (changelog ?? []).filter(entry => entry.Version === current).slice(0, 1) : []
  if (compareVersions(seen, current) >= 0) return []
  return (changelog ?? []).filter(entry => compareVersions(entry.Version, seen) > 0 && compareVersions(entry.Version, current) <= 0)
}
