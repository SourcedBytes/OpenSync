import { describe, expect, it } from 'vitest'
import { compareVersions, loadUpdatePrefs, offered, saveUpdatePrefs, whatsNew } from './updates'

const defaults = { auto: true, skipped: '', seen: '' }
const releases = ['2.0.0', '1.10.0', '1.9.2', '1.9.1'].map(Version => ({ Version, Date: '', Notes: '', URL: '' }))

describe('update prefs', () => {
  it.each([null, '{', 'null', 'true', '[]', '{"auto":1,"skipped":false,"seen":null}'])('defaults for %s', raw => {
    expect(loadUpdatePrefs({ getItem: () => raw })).toEqual(defaults)
  })

  it('preserves valid fields beside invalid or missing fields', () => {
    expect(loadUpdatePrefs({ getItem: () => '{"auto":false,"seen":"1.0.0","skipped":5}' }))
      .toEqual({ auto: false, skipped: '', seen: '1.0.0' })
  })

  it('saves and loads all fields under openroute.updates', () => {
    const data = new Map<string, string>()
    const prefs = { auto: false, skipped: '2.0.0', seen: '1.10.0' }
    saveUpdatePrefs({ setItem: (key, value) => { data.set(key, value) } }, prefs)
    expect(data.get('openroute.updates')).toBe(JSON.stringify(prefs))
    expect(loadUpdatePrefs({ getItem: key => data.get(key) ?? null })).toEqual(prefs)
  })
})

describe('compareVersions', () => {
  it.each([
    ['10.0.0', '2.99.99'], ['1.10.0', '1.9.99'], ['1.0.10', '1.0.2'],
    ['1.0.9007199254740993', '1.0.9007199254740992'],
  ])('orders %s above %s numerically', (a, b) => {
    expect(compareVersions(a, b)).toBeGreaterThan(0)
    expect(compareVersions(b, a)).toBeLessThan(0)
  })

  it('treats equal versions as equal', () => {
    expect(compareVersions('1.0.0', '1.0.0')).toBe(0)
  })

  it.each(['', '1.0', '1.0.0.0', 'v1.0.0', '1.0.0-beta', '1.-1.0', ' 1.0.0'])('sorts invalid version %j lowest', version => {
    expect(compareVersions(version, '0.0.0')).toBeLessThan(0)
    expect(compareVersions('0.0.0', version)).toBeGreaterThan(0)
    expect(compareVersions(version, 'invalid')).toBe(0)
  })
})

describe('offered', () => {
  it('offers nothing when releases are missing or empty', () => {
    expect(offered(null, '')).toBeNull()
    expect(offered([], '')).toBeNull()
  })

  it('offers only the newest release and only if newer than skipped', () => {
    expect(offered(releases, '')).toBe(releases[0])
    expect(offered(releases, '1.10.0')).toBe(releases[0])
    expect(offered(releases, '2.0.0')).toBeNull()
    expect(offered(releases, '3.0.0')).toBeNull()
  })
})

describe('whatsNew', () => {
  it('shows entries newer than seen and up to current, newest first', () => {
    expect(whatsNew(releases, '1.9.1', '1.10.0', true)).toEqual(releases.slice(1, 3))
    expect(whatsNew(releases, '1.9.1', '1.10.0', false)).toEqual(releases.slice(1, 3))
  })

  it('shows only the current entry on first use for an existing user, and nothing on a fresh install', () => {
    expect(whatsNew(releases, '', '1.10.0', true)).toEqual([releases[1]])
    expect(whatsNew(releases, '', '1.10.0', false)).toEqual([])
    expect(whatsNew(releases, '', '1.10.1', true)).toEqual([])
  })

  it('shows nothing when current is already seen, older, or notes are missing', () => {
    expect(whatsNew(releases, '1.10.0', '1.10.0', true)).toEqual([])
    expect(whatsNew(releases, '2.0.0', '1.10.0', true)).toEqual([])
    expect(whatsNew(null, '1.9.1', '1.10.0', true)).toEqual([])
  })
})
