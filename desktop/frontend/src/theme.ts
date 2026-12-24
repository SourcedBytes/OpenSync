import { useEffect, useState } from 'react'

export type Theme = 'eucalyptus' | 'claude' | 'breeze'
export type Mode = 'system' | 'light' | 'dark'
export type Appearance = { theme: Theme; mode: Mode; wide: boolean }

export const defaultAppearance: Appearance = { theme: 'eucalyptus', mode: 'system', wide: false }

const storageKey = 'openroute.appearance'

export function loadAppearance(storage: Pick<Storage, 'getItem'>): Appearance {
  try {
    const raw = storage.getItem(storageKey)
    if (raw === null) return { ...defaultAppearance }

    const value: unknown = JSON.parse(raw)
    if (value === null || typeof value !== 'object') return { ...defaultAppearance }

    const { theme, mode, wide } = value as Record<string, unknown>
    return {
      theme: theme === 'eucalyptus' || theme === 'claude' || theme === 'breeze' ? theme : defaultAppearance.theme,
      mode: mode === 'system' || mode === 'light' || mode === 'dark' ? mode : defaultAppearance.mode,
      wide: typeof wide === 'boolean' ? wide : defaultAppearance.wide,
    }
  } catch {
    return { ...defaultAppearance }
  }
}

export function saveAppearance(storage: Pick<Storage, 'setItem'>, a: Appearance): void {
  storage.setItem(storageKey, JSON.stringify(a))
}

export function resolveScheme(mode: Mode, prefersDark: boolean): 'light' | 'dark' {
  return mode === 'system' ? (prefersDark ? 'dark' : 'light') : mode
}

export function applyAppearance(el: HTMLElement, a: Appearance, prefersDark: boolean): void {
  const scheme = resolveScheme(a.mode, prefersDark)
  el.dataset.theme = a.theme
  el.dataset.scheme = scheme
  el.dataset.wide = String(a.wide)
  el.style.colorScheme = scheme
}

export function useAppearance(): [Appearance, (next: Appearance) => void] {
  const [appearance, setAppearance] = useState(() => loadAppearance(localStorage))

  useEffect(() => {
    const media = matchMedia('(prefers-color-scheme: dark)')
    const apply = () => applyAppearance(document.documentElement, appearance, media.matches)

    apply()
    if (appearance.mode !== 'system') return

    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [appearance])

  useEffect(() => {
    void import('../bindings/openrouting/desktop')
      .then(({ AppearanceService }) => AppearanceService.SetMode(appearance.mode))
      .catch(() => {})
  }, [appearance.mode])

  return [appearance, next => {
    saveAppearance(localStorage, next)
    setAppearance(next)
  }]
}
