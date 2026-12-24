type ApiPrefs = { port: number; autostart: boolean }

const prefsKey = 'openroute.api'
const defaults: ApiPrefs = { port: 8787, autostart: false }

export function loadApiPrefs(): ApiPrefs {
  try {
    const saved = JSON.parse(localStorage.getItem(prefsKey) ?? 'null')
    return {
      port: typeof saved?.port === 'number' ? parsePort(String(saved.port)) ?? defaults.port : defaults.port,
      autostart: saved?.autostart === true,
    }
  } catch {
    return { ...defaults }
  }
}

export function saveApiPrefs(p: ApiPrefs) {
  localStorage.setItem(prefsKey, JSON.stringify(p))
}

export function parsePort(text: string): number | null {
  const value = text.trim()
  if (!/^\d+$/.test(value)) return null
  const port = Number(value)
  return port >= 1024 && port <= 65535 ? port : null
}

function shellQuote(text: string): string {
  return `'${text.replace(/'/g, `'"'"'`)}'`
}

export function curlExample(url: string, model: string, key = '$OPENROUTE_API_KEY'): string {
  const auth = key === '$OPENROUTE_API_KEY' ? `"Authorization: Bearer ${key}"` : shellQuote(`Authorization: Bearer ${key}`)
  const body = JSON.stringify({ model, messages: [{ role: 'user', content: 'Hello!' }] })
  return [
    `curl ${shellQuote(`${url.replace(/\/+$/, '')}/chat/completions`)}`,
    `  -H ${auth}`,
    "  -H 'Content-Type: application/json'",
    `  -d ${shellQuote(body)}`,
  ].join(' \\\n')
}

export function pythonExample(url: string, model: string): string {
  return `import os
from openai import OpenAI

client = OpenAI(
    base_url=${JSON.stringify(url)},
    api_key=os.environ["OPENROUTE_API_KEY"],
)
response = client.chat.completions.create(
    model=${JSON.stringify(model)},
    messages=[{"role": "user", "content": "Hello!"}],
)
print(response.choices[0].message.content)`
}
