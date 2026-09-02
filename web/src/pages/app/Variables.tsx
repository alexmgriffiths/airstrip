import { useState } from 'react'
import { api, ApiError } from '../../api/client'
import { ConfirmButton } from '../../components/Confirm'
import { Field } from '../../components/Field'
import { ErrorNote, Loading } from '../../components/Notice'
import { useToast } from '../../components/Toast'
import { relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { useApp } from '../AppDetail'

const KEY_RE = /^[A-Z][A-Z0-9_]{0,63}$/

export function Variables() {
  const { app } = useApp()
  const toast = useToast()
  const { data, error, loading, reload, setData } = usePoll(() => api.env(app.name), { deps: [app.name] })
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [bulk, setBulk] = useState('')
  const [mode, setMode] = useState<'one' | 'bulk'>('one')
  const [saving, setSaving] = useState(false)

  const keyErr = key && !KEY_RE.test(key) ? 'Uppercase letters, numbers and underscores; start with a letter.' : null

  async function save(vars: Record<string, string>) {
    setSaving(true)
    try {
      const next = await api.setEnv(app.name, vars)
      setData(next)
      const n = Object.keys(vars).length
      toast.notify(n === 1 ? `Saved ${Object.keys(vars)[0]}. Redeploy to apply it.` : `Saved ${n} variables. Redeploy to apply them.`)
      setKey('')
      setValue('')
      setBulk('')
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not save.')
    } finally {
      setSaving(false)
    }
  }

  function parseBulk(text: string): Record<string, string> | string {
    const out: Record<string, string> = {}
    for (const raw of text.split('\n')) {
      const line = raw.trim()
      if (!line || line.startsWith('#')) continue
      const i = line.indexOf('=')
      if (i <= 0) return `Can't read “${line}”. Use KEY=value, one per line.`
      const k = line.slice(0, i).trim()
      let v = line.slice(i + 1).trim()
      if ((v.startsWith('"') && v.endsWith('"')) || (v.startsWith("'") && v.endsWith("'"))) v = v.slice(1, -1)
      if (!KEY_RE.test(k)) return `“${k}” isn't a valid name. Uppercase letters, numbers and underscores.`
      out[k] = v
    }
    if (Object.keys(out).length === 0) return 'Nothing to save.'
    return out
  }

  return (
    <div className="stack" style={{ gap: 16 }}>
      <div className="notice notice--info small">
        Values are encrypted the moment you save them and handed to the app as environment variables. Runway never shows
        a value again, so keep your own copy if you'll need it. Changes apply on the next deployment.
      </div>

      <div className="card">
        <div className="card__head">
          <h3>{mode === 'one' ? 'Add or update a variable' : 'Paste several at once'}</h3>
          <button type="button" className="btn btn--ghost btn--sm" onClick={() => setMode(mode === 'one' ? 'bulk' : 'one')}>
            {mode === 'one' ? 'Paste a .env instead' : 'Add one at a time'}
          </button>
        </div>
        <div className="card__body">
          {mode === 'one' ? (
            <form
              className="stack"
              onSubmit={(e) => {
                e.preventDefault()
                if (!key || keyErr) return
                void save({ [key]: value })
              }}
            >
              <div className="grid-2">
                <Field label="Name" htmlFor="k" error={keyErr}>
                  <input
                    id="k"
                    className={`input input--mono${keyErr ? ' input--invalid' : ''}`}
                    value={key}
                    onChange={(e) => setKey(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_'))}
                    placeholder="API_KEY"
                    autoComplete="off"
                    spellCheck={false}
                  />
                </Field>
                <Field label="Value" htmlFor="v">
                  <input id="v" className="input input--mono" type="password" value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" />
                </Field>
              </div>
              <div>
                <button className="btn btn--primary" disabled={!key || !!keyErr || saving}>
                  {saving ? 'Saving…' : 'Save variable'}
                </button>
              </div>
            </form>
          ) : (
            <form
              className="stack"
              onSubmit={(e) => {
                e.preventDefault()
                const parsed = parseBulk(bulk)
                if (typeof parsed === 'string') {
                  toast.fail(parsed)
                  return
                }
                void save(parsed)
              }}
            >
              <Field label="KEY=value, one per line" htmlFor="bulk" hint="Lines starting with # are ignored. Quotes around values are removed.">
                <textarea id="bulk" className="textarea input--mono" value={bulk} onChange={(e) => setBulk(e.target.value)} spellCheck={false} rows={6} />
              </Field>
              <div>
                <button className="btn btn--primary" disabled={!bulk.trim() || saving}>
                  {saving ? 'Saving…' : 'Save all'}
                </button>
              </div>
            </form>
          )}
        </div>
      </div>

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !data && <Loading>Loading variables</Loading>}
      {data && data.length === 0 && <p className="dim small">No variables yet.</p>}
      {data && data.length > 0 && (
        <div className="card">
          <table className="kv">
            <thead>
              <tr>
                <th>Name</th>
                <th>Last changed</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data.map((v) => (
                <tr key={v.key}>
                  <td className="kv__key">{v.key}</td>
                  <td className="small muted">
                    {relativeTime(v.updatedAt)} by {v.updatedBy}
                  </td>
                  <td style={{ textAlign: 'right' }}>
                    <ConfirmButton
                      label="Remove"
                      question={`Remove ${v.key}?`}
                      className="btn btn--sm btn--ghost btn--danger"
                      onConfirm={async () => {
                        try {
                          await api.deleteEnv(app.name, v.key)
                          toast.notify(`Removed ${v.key}. Redeploy to apply.`)
                          await reload()
                        } catch (e) {
                          toast.fail(e instanceof ApiError ? e.message : 'Could not remove it.')
                        }
                      }}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
