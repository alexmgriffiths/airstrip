import { useState } from 'react'
import { api, ApiError } from '../../api/client'
import { ConfirmButton } from '../../components/Confirm'
import { useToast } from '../../components/Toast'
import { useApp } from '../AppDetail'

export function Database() {
  return (
    <div className="stack" style={{ gap: 16 }}>
      <Postgres />
      <Storage />
      <Cache />
    </div>
  )
}

function Postgres() {
  const { app, reloadApp } = useApp()
  const toast = useToast()
  const [busy, setBusy] = useState(false)

  async function provision() {
    setBusy(true)
    try {
      await api.provisionDatabase(app.name)
      toast.notify('Database ready. DATABASE_URL is set; redeploying to pick it up.')
      await reloadApp()
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not create the database.')
    } finally {
      setBusy(false)
    }
  }

  if (app.hasDatabase) {
    return (
      <div className="card">
        <div className="card__body stack">
          <div className="row">
            <span className="badge badge--live">Attached</span>
            <h2>Postgres</h2>
          </div>
          <p className="muted">
            This app has its own private Postgres database. The connection string is available inside the app as{' '}
            <code>DATABASE_URL</code>; nothing else can reach it. It lives on the sandbox database server and follows the
            same rule as everything here: no production data.
          </p>
          <p className="small dim">
            Need to look inside? Ask an admin for a tunnel through the bastion. There's no public endpoint.
          </p>
        </div>
      </div>
    )
  }

  return (
    <div className="card">
      <div className="card__body stack">
        <h2>Add a Postgres database</h2>
        <p className="muted">
          One click creates a private database and role for this app and sets <code>DATABASE_URL</code>. Most frameworks
          pick that variable up with no extra configuration.
        </p>
        <div>
          <button className="btn btn--primary" onClick={() => void provision()} disabled={busy || app.status === 'deleting'}>
            {busy ? 'Creating…' : 'Create database'}
          </button>
        </div>
      </div>
    </div>
  )
}

function Cache() {
  const { app, reloadApp } = useApp()
  const toast = useToast()
  const [busy, setBusy] = useState(false)

  async function toggle(enable: boolean) {
    setBusy(true)
    try {
      if (enable) await api.enableCache(app.name)
      else await api.disableCache(app.name)
      toast.notify(enable ? 'Redis added. Redeploying with REDIS_URL set.' : 'Redis removed. Redeploying.')
      await reloadApp()
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not change the cache.')
    } finally {
      setBusy(false)
    }
  }

  if (app.hasCache) {
    return (
      <div className="card">
        <div className="card__body stack">
          <div className="row">
            <span className="badge badge--live">Attached</span>
            <h2>Redis</h2>
          </div>
          <p className="muted">
            A Redis container runs next to this app inside its own task. It is reachable only from the app, as{' '}
            <code>REDIS_URL</code> (<code>redis://localhost:6379</code>), holds up to 200 MB, and keeps nothing across
            redeploys.
          </p>
          <div>
            <ConfirmButton
              label="Remove Redis"
              question="Remove Redis and redeploy?"
              onConfirm={() => toggle(false)}
              disabled={busy || app.status === 'deleting'}
            />
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="card">
      <div className="card__body stack">
        <h2>Add Redis</h2>
        <p className="muted">
          Adds a private Redis cache to this app and sets <code>REDIS_URL</code>. Good for sessions, queues and caching.
          It's a cache, not storage: contents disappear on every redeploy.
        </p>
        <div>
          <button className="btn btn--primary" onClick={() => void toggle(true)} disabled={busy || app.status === 'deleting'}>
            {busy ? 'Adding…' : 'Add Redis'}
          </button>
        </div>
      </div>
    </div>
  )
}

const RETENTION: { days: number; label: string }[] = [
  { days: 30, label: '30 days' },
  { days: 90, label: '90 days' },
  { days: 365, label: '1 year' },
  { days: 0, label: 'Keep forever' },
]

function Storage() {
  const { app, reloadApp } = useApp()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  const [days, setDays] = useState<number>(app.hasStorage ? app.storageRetentionDays : 90)

  async function apply(enable: boolean) {
    setBusy(true)
    try {
      if (enable) await api.enableStorage(app.name, days)
      else await api.disableStorage(app.name)
      toast.notify(enable ? 'Storage ready. Redeploying with S3_BUCKET set.' : 'Storage removed. Redeploying.')
      await reloadApp()
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not change storage.')
    } finally {
      setBusy(false)
    }
  }

  const retentionSelect = (
    <select className="select" style={{ width: 180 }} value={days} onChange={(e) => setDays(Number(e.target.value))} disabled={busy}>
      {RETENTION.map((r) => (
        <option key={r.days} value={r.days}>
          {r.label}
        </option>
      ))}
    </select>
  )

  if (app.hasStorage) {
    const changed = days !== app.storageRetentionDays
    return (
      <div className="card">
        <div className="card__body stack">
          <div className="row">
            <span className="badge badge--live">Attached</span>
            <h2>Storage</h2>
          </div>
          <p className="muted">
            A private S3 bucket, <code>{app.storageBucket}</code>, available inside the app as <code>S3_BUCKET</code>{' '}
            (and <code>S3_REGION</code>). No keys to manage: the AWS SDK picks up the app's own role, which can reach this
            bucket and nothing else. Public access is blocked.
          </p>
          <div className="row row--wrap" style={{ gap: 8 }}>
            <span className="small">Objects expire after</span>
            {retentionSelect}
            {changed && (
              <button className="btn btn--primary btn--sm" onClick={() => void apply(true)} disabled={busy}>
                Save
              </button>
            )}
          </div>
          {app.storageRetentionDays === 0 && (
            <p className="small dim">Set to keep forever. If the app is deleted, the bucket is kept too.</p>
          )}
          <div>
            <ConfirmButton
              label="Remove storage"
              question={app.storageRetentionDays === 0 ? 'Remove storage? The bucket is kept.' : 'Remove storage and delete everything in it?'}
              onConfirm={() => apply(false)}
              disabled={busy || app.status === 'deleting'}
            />
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="card">
      <div className="card__body stack">
        <h2>Add storage</h2>
        <p className="muted">
          A private S3 bucket for uploads and files, handed to the app as <code>S3_BUCKET</code>. Pick how long objects
          should live; choose "keep forever" for a long-lived internal tool.
        </p>
        <div className="row row--wrap" style={{ gap: 8 }}>
          {retentionSelect}
          <button className="btn btn--primary" onClick={() => void apply(true)} disabled={busy || app.status === 'deleting'}>
            {busy ? 'Adding…' : 'Add storage'}
          </button>
        </div>
      </div>
    </div>
  )
}
