import { useState } from 'react'
import { Navigate } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import type { Role } from '../api/types'
import { AuditList } from '../components/AuditList'
import { useSession } from '../components/Session'
import { dateTime, relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'
import { ConfirmButton } from '../ui/Actions/ConfirmButton'
import { Button } from '../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../ui/Card/Card'
import { Chip } from '../ui/Chip/Chip'
import { ErrorNote } from '../ui/Feedback/Feedback'
import { SkeletonTable } from '../ui/Skeleton/Skeleton'
import { Field } from '../ui/Form/Field'
import { Input, Select } from '../ui/Form/Input'
import { Table } from '../ui/Table/Table'
import { useToast } from '../ui/Toast/Toast'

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
          <h1>Admin</h1>
          <p className="small">Who can deploy what, and everything that happened.</p>
        </div>
      </div>

      <div className="stack stack--lg">
        <Allowlist />
        <SlackNotifications />

        <Card>
          <CardHeader title="People" description="Anyone with a company Google account can sign in. Admins see every app and can change roles." />
          {users.error && (
            <CardBody>
              <ErrorNote>{users.error}</ErrorNote>
            </CardBody>
          )}
          {users.loading && !users.data && (
            <CardBody>
              <SkeletonTable rows={3} cols={4} />
            </CardBody>
          )}
          {users.data && (
            <Table>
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
                      <Select
                        style={{ height: 30, width: 130 }}
                        value={u.role}
                        disabled={u.id === me.id}
                        title={u.id === me.id ? "You can't change your own role." : undefined}
                        onChange={(e) => void setRole(u.id, e.target.value as Role)}
                      >
                        <option value="member">Member</option>
                        <option value="admin">Admin</option>
                      </Select>
                    </td>
                  </tr>
                ))}
              </tbody>
            </Table>
          )}
        </Card>

        <Card>
          <CardHeader title="Activity" description="Everything anyone did, newest first." />
          <CardBody>
            {audit.error && <ErrorNote>{audit.error}</ErrorNote>}
            {audit.loading && !audit.data && <SkeletonTable rows={6} cols={2} />}
            {audit.data && audit.data.length === 0 && <p className="dim small">Nothing yet.</p>}
            {audit.data && audit.data.length > 0 && <AuditList events={audit.data} />}
          </CardBody>
        </Card>
      </div>
    </div>
  )
}

/** One sandbox-wide Slack incoming webhook. Write-only, like a variable. */
function SlackNotifications() {
  const toast = useToast()
  const status = usePoll(api.adminNotifications)
  const [url, setUrl] = useState('')
  const [busy, setBusy] = useState<'save' | 'test' | 'remove' | null>(null)
  const run = async (what: 'save' | 'test' | 'remove', fn: () => Promise<void>, ok: string) => {
    setBusy(what)
    try {
      await fn()
      toast.notify(ok)
      setUrl('')
      await status.reload()
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'That did not work.')
    } finally {
      setBusy(null)
    }
  }
  const configured = !!status.data?.slackConfigured
  return (
    <Card>
      <CardHeader
        title="Deploy notifications"
        description="Every app's deployments are posted to one Slack channel: started, live, failed and rolled back. Apps can opt out in their Settings."
        actions={configured ? <Chip tone="ok">Slack connected</Chip> : <Chip>Not configured</Chip>}
      />
      <CardBody className="stack">
        <Field label="Slack incoming webhook URL" htmlFor="slack" hint="Create one in Slack under Apps → Incoming Webhooks. Stored encrypted; never shown again.">
          <Input id="slack" mono value={url} onChange={(e) => setUrl(e.target.value)} placeholder={configured ? 'Paste a new URL to replace the current one' : 'https://hooks.slack.com/services/…'} autoComplete="off" spellCheck={false} style={{ maxWidth: 520 }} />
        </Field>
      </CardBody>
      <CardFooter note={configured ? 'Send a test to confirm the channel.' : undefined}>
        {configured && (
          <ConfirmButton label="Remove" variant="ghost" question="Stop posting deployments to Slack?" onConfirm={() => run('remove', () => api.adminSetSlack('').then(() => {}), 'Slack notifications removed.')} />
        )}
        {configured && (
          <Button size="sm" loading={busy === 'test'} onClick={() => void run('test', api.adminTestSlack, 'Test sent. Check the channel.')}>
            Send a test
          </Button>
        )}
        <Button size="sm" variant="primary" disabled={!url.trim()} loading={busy === 'save'} onClick={() => void run('save', () => api.adminSetSlack(url.trim()).then(() => {}), 'Slack connected.')}>
          Save
        </Button>
      </CardFooter>
    </Card>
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

  async function add() {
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
    <Card>
      <CardHeader
        title="Deployable repositories"
        description={
          <>
            Only repositories matching a rule can be deployed. Patterns are globs on the repo name, like <span className="mono">sandbox-*</span>.
            Use <span className="mono">org/name</span> to match a full name.
          </>
        }
      />
      {rules.error && (
        <CardBody>
          <ErrorNote>{rules.error}</ErrorNote>
        </CardBody>
      )}
      {rules.loading && !rules.data && (
        <CardBody>
          <SkeletonTable rows={2} cols={3} />
        </CardBody>
      )}
      {rules.data && rules.data.length === 0 && (
        <CardBody>
          <p className="dim small">No rules yet, so nothing can be deployed. Add a pattern to open the door.</p>
        </CardBody>
      )}
      {rules.data && rules.data.length > 0 && (
        <Table>
          <thead>
            <tr>
              <th>Pattern</th>
              <th>Note</th>
              <th>Added</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {rules.data.map((r) => (
              <tr key={r.pattern}>
                <td className="is-key">
                  {r.pattern} {r.pattern === '*' && <Chip tone="warn">everything</Chip>}
                </td>
                <td>{r.note || <span className="dim">-</span>}</td>
                <td className="small muted" title={dateTime(r.addedAt)}>
                  {relativeTime(r.addedAt)} by {r.addedBy}
                </td>
                <td className="is-right">
                  <ConfirmButton label="Remove" variant="ghost" question="Remove this rule?" onConfirm={() => remove(r.pattern)} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
      <CardFooter
        note={
          <form
            className="row row--wrap"
            style={{ gap: 8, alignItems: 'flex-end' }}
            onSubmit={(e) => {
              e.preventDefault()
              void add()
            }}
          >
            <Field label="Pattern" htmlFor="al-pattern">
              <Input id="al-pattern" mono value={pattern} onChange={(e) => setPattern(e.target.value)} placeholder="sandbox-*" spellCheck={false} required style={{ width: 200 }} />
            </Field>
            <Field label="Note" htmlFor="al-note">
              <Input id="al-note" value={note} onChange={(e) => setNote(e.target.value)} placeholder="Why this is allowed" style={{ width: 260 }} />
            </Field>
            <Button type="submit" variant="primary" disabled={busy || !pattern.trim()} loading={busy}>
              Add rule
            </Button>
          </form>
        }
      />
    </Card>
  )
}
