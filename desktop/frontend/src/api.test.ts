import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { curlExample, loadApiPrefs, parsePort, pythonExample, saveApiPrefs } from './api'

describe('API preferences', () => {
  beforeEach(() => {
    const storage = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
    })
  })

  afterEach(() => vi.unstubAllGlobals())

  it('defaults when preferences are missing or malformed', () => {
    expect(loadApiPrefs()).toEqual({ port: 8787, autostart: false })
    localStorage.setItem('openroute.api', '{bad JSON')
    expect(loadApiPrefs()).toEqual({ port: 8787, autostart: false })
  })

  it('defaults invalid stored values', () => {
    localStorage.setItem('openroute.api', '{"port":80,"autostart":"true"}')
    expect(loadApiPrefs()).toEqual({ port: 8787, autostart: false })
  })

  it('round-trips preferences under the API storage key', () => {
    const prefs = { port: 9000, autostart: true }
    saveApiPrefs(prefs)
    expect(localStorage.getItem('openroute.api')).toBe(JSON.stringify(prefs))
    expect(loadApiPrefs()).toEqual(prefs)
  })
})

describe('parsePort', () => {
  it('accepts decimal ports including both bounds', () => {
    expect(parsePort('1024')).toBe(1024)
    expect(parsePort(' 8787 ')).toBe(8787)
    expect(parsePort('65535')).toBe(65535)
  })

  it.each(['', '1023', '65536', '8787.5', '0x2253', '1e4', 'abc'])('rejects %j', (value) => {
    expect(parsePort(value)).toBeNull()
  })
})

const url = 'http://127.0.0.1:8787/v1'

it('builds a curl request with an expandable environment key and JSON body', () => {
  const example = curlExample(`${url}/`, 'account/model')
  expect(example).toContain(`curl '${url}/chat/completions'`)
  expect(example).toContain('-H "Authorization: Bearer $OPENROUTE_API_KEY"')
  expect(example).toContain('"model":"account/model"')
})

it('quotes a supplied curl key and model as shell literals', () => {
  const example = curlExample(url, "account/o'neil", "key'$VALUE")
  expect(example).toContain(`-H 'Authorization: Bearer key'"'"'$VALUE'`)
  expect(example).toContain(`"model":"account/o'"'"'neil"`)
})

it('builds an OpenAI SDK example with a quoted model and environment key', () => {
  const example = pythonExample(url, 'account/"model"')
  expect(example).toContain('from openai import OpenAI')
  expect(example).toContain(`base_url="${url}"`)
  expect(example).toContain('api_key=os.environ["OPENROUTE_API_KEY"]')
  expect(example).toContain('client.chat.completions.create(')
  expect(example).toContain('model="account/\\"model\\""')
})
