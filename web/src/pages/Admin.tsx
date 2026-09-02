import { useState } from 'react'
import { Navigate } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import type { AuditEvent, Role } from '../api/types'
import { ConfirmButton } from '../components/Confirm'
import { ErrorNote, Loading } from '../components/Notice'
import { useSession } from '../components/Session'
import { useToast } from '../components/Toast'
import { dateTime, relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'

export function Admin() {
  const { me } = useSession()
  if (me.role !== 'admin') return <Navigate to="/" replace />
  return <AdminInner />
}

function AdminInner() {
  const { me } = useSession()
  const toast = useToast()
  const users = usePoll(api.adminUsers)
  const audit = usePoll(() => api.adminAudit(200), { intervalMs: 15_000, active: true })

  async function setRole(id: string, role: Role) {
    try {
      await api.setRole(id, role)
      toast.notify(`Role updated to ${role}.`)
      await users.reload()
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not change the role.')
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <div className="eyebrow">Tower</div>
          <h1>Admin</h1>
        </div>
      </div>

      <div className="stack" style={{ gap: 24 }}>
        <Allowlist />

        <section className="card">
          <div className="card__head">
            <h3>People</h3>
            <span className="small dim">Anyone with a company Google account can sign in. Admins see every app.</span>
          </div>
          {users.error && (
            <div className="card__body">
              <ErrorNote>{users.error}</ErrorNote>
            </div>
          )}
          {users.loading && !users.data && (
            <div className="card__body">
              <Loading>Loading people</Loading>
            </div>
          )}
          {users.data && (
            <table className="kv">
              <thead>
                <tr>
                  <th>Email</th>
                  <th>Name</th>
                  <th>Last seen</th>
                  <th>Role</th>
                </tr>
              </thead>
              <tbody>
                {users.data.map((u) => (
                  <tr key={u.id}>
                    <td className="mono">{u.email}</td>
                    <td>{u.name || <span className="dim">-</span>}</td>
                    <td className="small muted" title={dateTime(u.lastSeen)}>
                      {relativeTime(u.lastSeen)}
                    </td>
                    <td>
                      <select
                        className="select"
                        style={{ height: 32, width: 130 }}
                        value={u.role}
                        disabled={u.id === me.id}
                        title={u.id === me.id ? "You can't change your own role." : undefined}
                        onChange={(e) => void setRole(u.id, e.target.value as Role)}
                      >
                        <option value="member">Member</option>
                        <option value="admin">Admin</option>
                      </select>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>

        <section className="card">
          <div className="card__head">
            <h3>Activity</h3>
            <span className="small dim">Everything anyone did, newest first.</span>
          </div>
          <div className="card__body">
            {audit.error && <ErrorNote>{audit.error}</ErrorNote>}
            {audit.loading && !audit.data && <Loading>Loading activity</Loading>}
            {audit.data && audit.data.length === 0 && <p className="dim small">Nothing yet.</p>}
            {audit.data && audit.data.length > 0 && <AuditList events={audit.data} />}
          </div>
        </section>
      </div>
    </div>
  )
}

/**
 * The repository allowlist. The GitHub App is installed on the whole org so
 * new repositories appear automatically; this is the platform-side gate on
 * which of them can actually be deployed.
 */
function Allowlist() {
  const toast = useToast()
  const rules = usePoll(api.allowlist)
  const [pattern, setPattern] = useState('')
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)

  async function add(e: React.FormEvent) {
    e.preventDefault()
    const p = pattern.trim()
    if (!p) return
    setBusy(true)
    try {
      await api.addAllow(p, note.trim())
      toast.notify(`Added ${p}.`)
      setPattern('')
      setNote('')
      await rules.reload()
    } catch (err) {
      toast.fail(err instanceof ApiError ? err.message : 'Could not add the rule.')
    } finally {
      setBusy(false)
    }
  }

  async function remove(p: string) {
    try {
      await api.removeAllow(p)
      toast.notify(`Removed ${p}.`)
      await rules.reload()
    } catch (err) {
      toast.fail(err instanceof ApiError ? err.message : 'Could not remove the rule.')
    }
  }

  return (
    <section className="card">
      <div className="card__head">
        <h3>Deployable repositories</h3>
        <span className="small dim">
          Only repositories matching a rule can be deployed. Patterns are globs on the repo name, like{' '}
          <span className="mono">sandbox-*</span>. Use <span className="mono">org/name</span> to match a full name.
        </span>
      </div>
      <div className="card__body stack">
        {rules.error && <ErrorNote>{rules.error}</ErrorNote>}
        {rules.loading && !rules.data && <Loading>Loading rules</Loading>}
        {rules.data && rules.data.length === 0 && (
          <p className="dim small">No rules yet, so nothing can be deployed. Add a pattern to open the door.</p>
        )}
        {rules.data && rules.data.length > 0 && (
          <table className="kv">
            <thead>
              <tr>
                <th>Pattern</th>
                <th>Note</th>
                <th>Added</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {rules.data.map((r) => (
                <tr key={r.pattern}>
                  <td className="mono">
                    {r.pattern}
                    {r.pattern === '*' && <span className="small dim"> (everything)</span>}
                  </td>
                  <td>{r.note || <span className="dim">-</span>}</td>
                  <td className="small muted" title={dateTime(r.addedAt)}>
                    {relativeTime(r.addedAt)} by {r.addedBy}
                  </td>
                  <td style={{ textAlign: 'right' }}>
                    <ConfirmButton label="Remove" question="Remove this rule?" onConfirm={() => remove(r.pattern)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <form onSubmit={(e) => void add(e)} className="row row--wrap" style={{ gap: 8, alignItems: 'flex-end' }}>
          <label className="field grow">
            <span className="field__label">Pattern</span>
            <input
              className="input input--mono"
              value={pattern}
              onChange={(e) => setPattern(e.target.value)}
              placeholder="sandbox-*"
              spellCheck={false}
              required
            />
          </label>
          <label className="field grow">
            <span className="field__label">Note</span>
            <input className="input" value={note} onChange={(e) => setNote(e.target.value)} placeholder="Why this is allowed" />
          </label>
          <button type="submit" className="btn btn--accent" disabled={busy || !pattern.trim()}>
            Add rule
          </button>
        </form>
      </div>
    </section>
  )
}

export function AuditList({ events }: { events: AuditEvent[] }) {
  return (
    <div className="audit">
      {events.map((e) => (
        <div className="audit__item" key={e.id}>
          <span className="audit__when" title={dateTime(e.at)}>
            {relativeTime(e.at)}
          </span>
          <span>
            <span className="audit__action">{e.action}</span>
            {e.appName && (
              <>
                {' '}
                on <span className="mono">{e.appName}</span>
              </>
            )}{' '}
            <span className="dim">by {e.actorEmail}</span>
            {Object.keys(e.detail).length > 0 && (
              <span className="small dim" style={{ display: 'block' }}>
                {summarize(e.detail)}
              </span>
            )}
          </span>
        </div>
      ))}
    </div>
  )
}

function summarize(detail: Record<string, unknown>): string {
  return Object.entries(detail)
    .filter(([, v]) => v !== null && v !== undefined && v !== '')
    .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' · ')
}
