import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, ApiError } from '../../api/client'
import type { Builder, Cpu, Replicas, UpdateApp } from '../../api/types'
import { Field, Switch } from '../../components/Field'
import { ErrorNote } from '../../components/Notice'
import { useToast } from '../../components/Toast'
import { useApp } from '../AppDetail'

export function Settings() {
  const { app, reloadApp } = useApp()
  const toast = useToast()
  const navigate = useNavigate()

  const [form, setForm] = useState<Required<UpdateApp>>(pick(app))
  const [saving, setSaving] = useState(false)
  const [confirmName, setConfirmName] = useState('')
  const [deleting, setDeleting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => setForm(pick(app)), [app])

  const dirty = JSON.stringify(form) !== JSON.stringify(pick(app))
  // Only a sign-in change redeploys by itself; everything else waits for the next deployment.
  const willRedeploy = form.requireAuth !== app.requireAuth && app.latestDeployment !== null && app.status === 'active'
  const set = <K extends keyof UpdateApp>(k: K, v: Required<UpdateApp>[K]) => setForm((f) => ({ ...f, [k]: v }))

  async function save(e: React.FormEvent) {
    e.preventDefault()
    setSaving(true)
    setError(null)
    try {
      const patch: UpdateApp = {}
      const base = pick(app)
      for (const k of Object.keys(form) as (keyof UpdateApp)[]) {
        if (form[k] !== base[k]) (patch as Record<string, unknown>)[k] = form[k]
      }
      const before = app.latestDeployment?.number ?? 0
      const updated = await api.updateApp(app.name, patch)
      await reloadApp()
      if ((updated.latestDeployment?.number ?? 0) > before) {
        toast.notify(`Settings saved. Redeploying ${app.name} now so sign-in is ${updated.requireAuth ? 'required' : 'no longer required'}.`)
        navigate(`/apps/${app.name}`)
      } else {
        toast.notify('Settings saved. They apply on the next deployment.')
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not save settings.')
    } finally {
      setSaving(false)
    }
  }

  async function remove() {
    setDeleting(true)
    try {
      await api.deleteApp(app.name)
      toast.notify(`Deleting ${app.name}. Its address stops working in a minute or two.`)
      navigate('/')
    } catch (err) {
      toast.fail(err instanceof ApiError ? err.message : 'Could not delete the app.')
      setDeleting(false)
    }
  }

  return (
    <div className="stack" style={{ gap: 20 }}>
      <form className="card" onSubmit={save}>
        <div className="card__head">
          <h3>Build and run</h3>
          <span className="small dim">Changes apply on the next deployment.</span>
        </div>
        <div className="card__body stack" style={{ gap: 18 }}>
          <div className="grid-2">
            <Field label="Builder" htmlFor="builder">
              <select id="builder" className="select" value={form.builder} onChange={(e) => set('builder', e.target.value as Builder)}>
                <option value="buildpacks">Auto-detect (buildpacks)</option>
                <option value="static">Static site</option>
                <option value="dockerfile">Dockerfile</option>
              </select>
            </Field>
            <Field label="Root folder" htmlFor="rootDir" hint="Empty means the repo root.">
              <input id="rootDir" className="input input--mono" value={form.rootDir} onChange={(e) => set('rootDir', e.target.value.replace(/^\/+/, ''))} />
            </Field>
          </div>
          {form.builder !== 'dockerfile' && (
            <div className="grid-2">
              <Field label="Build command" htmlFor="build">
                <input id="build" className="input input--mono" value={form.buildCommand} onChange={(e) => set('buildCommand', e.target.value)} />
              </Field>
              {form.builder === 'static' ? (
                <Field label="Output folder" htmlFor="out">
                  <input id="out" className="input input--mono" value={form.outputDir} onChange={(e) => set('outputDir', e.target.value)} />
                </Field>
              ) : (
                <Field label="Start command" htmlFor="start">
                  <input id="start" className="input input--mono" value={form.startCommand} onChange={(e) => set('startCommand', e.target.value)} />
                </Field>
              )}
            </div>
          )}
          <div className="grid-2">
            <Field label="Port" htmlFor="port" hint={form.builder === 'dockerfile' ? 'What the container listens on.' : 'Always 8080 for buildpacks.'}>
              <input
                id="port"
                className="input input--mono"
                type="number"
                min={1024}
                max={65535}
                value={form.port}
                disabled={form.builder !== 'dockerfile'}
                onChange={(e) => set('port', Number(e.target.value))}
              />
            </Field>
            <Field label="Health check path" htmlFor="health">
              <input id="health" className="input input--mono" value={form.healthPath} onChange={(e) => set('healthPath', e.target.value)} />
            </Field>
          </div>
          <Switch
            checked={form.requireAuth}
            onChange={(v) => set('requireAuth', v)}
            label="Require sign-in"
            hint="Visitors must sign in with a company Google account before the app answers. Saving this redeploys the app."
          />
          <div className="grid-3">
            <Field label="CPU" htmlFor="cpu">
              <select id="cpu" className="select" value={form.cpu} onChange={(e) => set('cpu', Number(e.target.value) as Cpu)}>
                <option value={256}>¼ vCPU</option>
                <option value={512}>½ vCPU</option>
                <option value={1024}>1 vCPU</option>
              </select>
            </Field>
            <Field label="Memory" htmlFor="mem">
              <select id="mem" className="select" value={form.memoryMb} onChange={(e) => set('memoryMb', Number(e.target.value))}>
                <option value={512}>512 MB</option>
                <option value={1024}>1 GB</option>
                <option value={2048}>2 GB</option>
              </select>
            </Field>
            <Field label="Instances" htmlFor="rep" hint="0 pauses the app without deleting it.">
              <select id="rep" className="select" value={form.replicas} onChange={(e) => set('replicas', Number(e.target.value) as Replicas)}>
                <option value={0}>0 (paused)</option>
                <option value={1}>1</option>
                <option value={2}>2</option>
              </select>
            </Field>
          </div>
          {error && <ErrorNote>{error}</ErrorNote>}
          {willRedeploy && (
            <div className="notice notice--info" role="status">
              Saving redeploys <strong>{app.name}</strong> right away so the sign-in change takes effect. It stays reachable
              during the rollout. The other settings here still apply on the next deployment.
              {form.requireAuth && ' The very first sign-in can take a minute to start working while the change propagates.'}
            </div>
          )}
          <div className="row">
            <button className="btn btn--primary" disabled={!dirty || saving}>
              {saving ? 'Saving…' : willRedeploy ? 'Save and redeploy' : 'Save changes'}
            </button>
            {dirty && (
              <button type="button" className="btn btn--ghost" onClick={() => setForm(pick(app))}>
                Discard
              </button>
            )}
          </div>
        </div>
      </form>

      <div className="card">
        <div className="card__head">
          <h3>About this app</h3>
        </div>
        <div className="card__body">
          <table className="kv">
            <tbody>
              <tr>
                <td className="kv__key">Repository</td>
                <td>{app.repoFullName}</td>
              </tr>
              <tr>
                <td className="kv__key">Branch</td>
                <td className="mono">{app.defaultBranch}</td>
              </tr>
              <tr>
                <td className="kv__key">Owner</td>
                <td>{app.ownerEmail}</td>
              </tr>
              <tr>
                <td className="kv__key">Created</td>
                <td>{new Date(app.createdAt).toLocaleString()}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div className="card card--danger">
        <div className="card__head">
          <h3>Delete this app</h3>
        </div>
        <div className="card__body stack">
          <p className="muted small">
            Removes the running app, its address, its variables, and its database if it has one. This can't be undone.
            The repository on GitHub is not touched.
          </p>
          <Field label={`Type ${app.name} to confirm`} htmlFor="confirm">
            <input id="confirm" className="input input--mono" value={confirmName} onChange={(e) => setConfirmName(e.target.value)} autoComplete="off" />
          </Field>
          <div>
            <button
              type="button"
              className="btn btn--danger"
              disabled={confirmName !== app.name || deleting || app.status === 'deleting'}
              onClick={() => void remove()}
            >
              {deleting ? 'Deleting…' : 'Delete app'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )
}

function pick(app: ReturnType<typeof useApp>['app']): Required<UpdateApp> {
  return {
    rootDir: app.rootDir,
    builder: app.builder,
    buildCommand: app.buildCommand,
    startCommand: app.startCommand,
    outputDir: app.outputDir,
    port: app.port,
    healthPath: app.healthPath,
    cpu: app.cpu,
    memoryMb: app.memoryMb,
    replicas: app.replicas,
    requireAuth: app.requireAuth,
  }
}
