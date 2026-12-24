import { useEffect, useState } from 'react'
import { APIService } from '../../bindings/openrouting/desktop'
import type { APIKeyInfo, APIStatus } from '../../bindings/openrouting/desktop/models'
import { curlExample, loadApiPrefs, parsePort, pythonExample, saveApiPrefs } from '../api'
import { errorText, formatCount, timeAgo } from '../format'

export default function ApiPage() {
  const [prefs, setPrefs] = useState(loadApiPrefs)
  const [port, setPort] = useState(String(prefs.port))
  const [status, setStatus] = useState<APIStatus | null>(null)
  const [statusError, setStatusError] = useState('')
  const [keys, setKeys] = useState<APIKeyInfo[] | null>(null)
  const [keysError, setKeysError] = useState('')
  const [models, setModels] = useState<string[] | null>(null)
  const [modelsError, setModelsError] = useState('')
  const [serverBusy, setServerBusy] = useState(false)
  const [keysBusy, setKeysBusy] = useState(false)
  const [error, setError] = useState('')
  const [name, setName] = useState('')
  const [confirm, setConfirm] = useState<string | null>(null)
  const [token, setToken] = useState('')
  const [copiedModel, setCopiedModel] = useState<{ id: string } | null>(null)

  useEffect(() => {
    if (!copiedModel) return
    const timer = window.setTimeout(() => setCopiedModel(null), 1500)
    return () => window.clearTimeout(timer)
  }, [copiedModel])

  useEffect(() => {
    if (serverBusy) return
    let active = true
    let pending = false
    async function poll() {
      if (pending) return
      pending = true
      try {
        const next = await APIService.Status()
        if (active) {
          setStatus(next)
          setStatusError('')
        }
      } catch (cause) {
        if (active) setStatusError(`Could not load API status: ${errorText(cause)}`)
      } finally {
        pending = false
      }
    }
    void poll()
    const timer = window.setInterval(poll, 2000)
    return () => { active = false; window.clearInterval(timer) }
  }, [serverBusy])

  useEffect(() => {
    let active = true
    APIService.Keys().then(
      (list) => { if (active) setKeys(list ?? []) },
      (cause) => { if (active) setKeysError(`Could not load API keys: ${errorText(cause)}`) },
    )
    APIService.Models().then(
      (list) => { if (active) setModels(list ?? []) },
      (cause) => { if (active) setModelsError(`Could not load models: ${errorText(cause)}`) },
    )
    return () => { active = false }
  }, [])

  const requests = status?.Requests ?? 0
  useEffect(() => {
    if (!requests) return
    let active = true
    APIService.Keys().then((list) => { if (active) setKeys(list ?? []) }, () => {})
    return () => { active = false }
  }, [requests])

  const running = status?.Running ?? false
  const parsedPort = parsePort(port)
  const url = (running && status?.URL) || `http://127.0.0.1:${parsedPort ?? prefs.port}/v1`
  const model = models?.[0]

  function updatePrefs(next: typeof prefs) {
    saveApiPrefs(next)
    setPrefs(next)
  }

  async function changeServer() {
    if (!running && parsedPort === null) return
    setServerBusy(true)
    setError('')
    try {
      if (running) setStatus(await APIService.Stop())
      else if (parsedPort !== null) {
        updatePrefs({ ...prefs, port: parsedPort })
        setStatus(await APIService.Start(parsedPort))
      }
    } catch (cause) {
      setError(errorText(cause))
    } finally {
      setServerBusy(false)
    }
  }

  async function changeKeys(change: () => Promise<void>) {
    setKeysBusy(true)
    setKeysError('')
    try {
      await change()
      setKeys(await APIService.Keys() ?? [])
    } catch (cause) {
      setKeysError(errorText(cause))
    } finally {
      setKeysBusy(false)
    }
  }

  async function copy(text: string, isModel = false) {
    setError('')
    try {
      await navigator.clipboard.writeText(text)
      if (isModel) setCopiedModel({ id: text })
    } catch (cause) {
      setError(`Could not copy: ${errorText(cause)}`)
    }
  }

  return (
    <div className="page api-page">
      <p className="history-muted">Use your signed-in accounts from scripts and tools that take an OpenAI base URL. The API runs while openroute is open and only accepts connections from this computer.</p>
      {error && <p className="routes-error" role="alert">{error}</p>}

      <section className="card" aria-labelledby="api-status">
        <h2 id="api-status">Status</h2>
        <p>{status ? <span className="accounts-status">
          <span className={running ? 'run-dot run-good' : 'run-dot'} aria-hidden="true" />{running ? 'Running' : 'Stopped'}
        </span> : <strong>{statusError ? 'Unavailable' : 'Checking status\u2026'}</strong>}
          {status && <span className="history-muted"> {'\u00b7'} {formatCount(status.Requests)} {status.Requests === 1 ? 'request' : 'requests'} {'\u00b7'} {formatCount(status.Active)} running</span>}
        </p>
        <div className="api-row"><code>{url}</code><button type="button" onClick={() => void copy(url)} aria-label="Copy API URL">Copy</button></div>
        <form className="api-row" onSubmit={event => { event.preventDefault(); void changeServer() }}>
          <label className="run-field">Port <input value={running ? status?.Port ?? port : port} onChange={event => setPort(event.target.value)}
            inputMode="numeric" disabled={running || serverBusy} aria-invalid={!running && parsedPort === null} /></label>
          <button type="submit" className={running ? undefined : 'accounts-primary'} disabled={serverBusy || (!status && !statusError) || (!running && parsedPort === null)}>{running ? 'Stop' : 'Start'}</button>
        </form>
        {!running && parsedPort === null && <p className="routes-error" role="alert">Enter a port from 1024 to 65535.</p>}
        <label className="api-row"><input type="checkbox" checked={prefs.autostart} onChange={event => {
          setError('')
          try {
            updatePrefs({ ...prefs, autostart: event.target.checked })
          } catch (cause) {
            setError(errorText(cause))
          }
        }} /> Start the API when openroute opens</label>
        {statusError && <p className="routes-error" role="alert">{statusError}</p>}
        {status?.Error && status.Error !== error && <p className="routes-error" role="alert">{status.Error}</p>}
      </section>

      <section className="card" aria-labelledby="api-keys">
        <h2 id="api-keys">Keys</h2>
        {keysError && <p className="routes-error" role="alert">{keysError}</p>}
        {keys?.length ? <div className="history-scroll"><table className="history-table accounts-table">
          <thead><tr><th>Name</th><th>Key</th><th>Created</th><th>Last used</th><th>Actions</th></tr></thead>
          <tbody>{keys.map(key => <tr key={key.Name}>
            <td>{key.Name}</td><td><code>{key.Prefix}{'\u2026'}</code></td>
            <td>{timeAgo(new Date(key.Created * 1000).toISOString())}</td>
            <td>{key.LastUsed ? timeAgo(new Date(key.LastUsed * 1000).toISOString()) : 'never'}</td>
            <td>{confirm === key.Name ? <div className="accounts-confirm-box" role="group" aria-label={`Revoke ${key.Name}?`}>
              <span>Revoke key?</span>
              <button type="button" className="accounts-danger" disabled={keysBusy} onClick={() => void changeKeys(async () => {
                await APIService.RevokeKey(key.Name)
                setConfirm(null)
              })}>Yes</button>
              <button type="button" disabled={keysBusy} onClick={() => setConfirm(null)}>No</button>
            </div> : <button type="button" disabled={keysBusy} onClick={() => setConfirm(key.Name)} aria-label={`Revoke ${key.Name}`}>Revoke</button>}</td>
          </tr>)}</tbody>
        </table></div> : !keysError && <p className="history-muted">{keys ? 'No API keys yet.' : 'Loading keys\u2026'}</p>}
        <form className="api-row" onSubmit={event => {
          event.preventDefault()
          if (!name.trim() || keysBusy || token) return
          void changeKeys(async () => {
            setToken(await APIService.CreateKey(name.trim()))
            setName('')
          })
        }}>
          <label className="run-field">Name <input value={name} onChange={event => setName(event.target.value)} /></label>
          <button type="submit" className="accounts-primary" disabled={!name.trim() || keysBusy || !!token || (keys === null && !keysError)}>Create key</button>
        </form>
        {token && <div className="api-token">
          <p role="status">Save this key now: it is not shown again.</p>
          <code>{token}</code>
          <div className="api-row">
            <button type="button" onClick={() => void copy(token)} aria-label="Copy new API key">Copy</button>
            <button type="button" onClick={() => setToken('')}>Done</button>
          </div>
        </div>}
      </section>

      <section className="card" aria-labelledby="api-models">
        <h2 id="api-models">Models</h2>
        <p className="history-muted">account = its default model; account/model picks one.</p>
        {modelsError && <p className="routes-error" role="alert">{modelsError}</p>}
        {models?.length ? <div className="api-row api-models">{models.map(id => (
          <button key={id} type="button" onClick={() => void copy(id, true)} aria-label={`Copy model ID ${id}`}>
            <code>{id}</code>{copiedModel?.id === id && <span role="status">{' \u00b7 '}Copied</span>}
          </button>
        ))}</div> : !modelsError && <p className="history-muted">{models ? 'No models available.' : 'Loading models\u2026'}</p>}
      </section>

      <section className="card" aria-labelledby="api-examples">
        <h2 id="api-examples">Examples</h2>
        {model ? [['curl', curlExample(url, model)], ['Python', pythonExample(url, model)]].map(([label, example]) => (
          <div key={label}>
            <div className="api-row"><h3>{label}</h3><button type="button" onClick={() => void copy(example)} aria-label={`Copy ${label} example`}>Copy</button></div>
            <pre><code>{example}</code></pre>
          </div>
        )) : <p className="history-muted">Examples are shown when a model is available.</p>}
      </section>
    </div>
  )
}
