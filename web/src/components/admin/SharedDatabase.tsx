import { Link } from 'react-router-dom'
import { api, failure } from '../../api/client'
import type { OperatorDatabase, OperatorDatabaseAction, OperatorDatabaseApp, DatabaseState } from '../../api/types'
import { bytes, pct } from '../../lib/format'
import { clockShort, dateTime, relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { withSpan } from '../../lib/telemetry'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { Chip, type ChipTone } from '../../ui/Chip/Chip'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Meter } from '../../ui/Meter/Meter'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import { useToast } from '../../ui/Toast/Toast'
import './SharedDatabase.css'

const stateChip: Record<DatabaseState, { label: string; tone: ChipTone }> = {
  ok: { label: 'Fine', tone: 'ok' },
  notice: { label: 'Notice', tone: 'info' },
  cooldown: { label: 'Cooling down', tone: 'warn' },
  suspended: { label: 'Suspended', tone: 'bad' },
}

const done: Record<OperatorDatabaseAction, (name: string) => string> = {
  lift: (n) => `Lifted the limits on ${n}.`,
  cooldown: (n) => `${n} is cooling down for an hour.`,
  suspend: (n) => `${n}'s database is suspended.`,
}

/**
 * The operator card for the one Postgres server: how much of it is in use,
 * and every app on it (any workspace) with the levers to cool one down,
 * suspend it, or lift either. Actions are keyed by slug, which is unique
 * across workspaces. Polls every 15 s while mounted.
 */
export function SharedDatabase() {
  const toast = useToast()
  const db = usePoll(api.operatorDatabase, { intervalMs: 15_000, active: true })
  async function act(app: OperatorDatabaseApp, action: OperatorDatabaseAction) {
    try {
      await withSpan(`database ${action}`, { 'app.slug': app.slug }, () => api.operatorDatabaseAction(app.slug, action))
      toast.notify(done[action](app.name))
      await db.reload()
    } catch (e) {
      toast.fail(failure(e, 'That did not work.'))
    }
  }
  return <SharedDatabaseCard data={db.data} error={db.error} loading={db.loading && !db.data} onAction={act} />
}

/** The card itself, with data handed in so a story can show every state. */
export function SharedDatabaseCard({
  data,
  error,
  loading,
  onAction,
  busy,
}: {
  data: OperatorDatabase | null
  error?: string | null
  loading?: boolean
  onAction: (app: OperatorDatabaseApp, action: OperatorDatabaseAction) => void | Promise<void>
  /** Slug of the app an action is in flight for, to disable its buttons. */
  busy?: string | null
}) {
  const inst = data?.instance
  return (
    <Card>
      <CardHeader
        title="Shared database"
        description="Every app's Postgres lives on one server; this is how much of it is in use and who is using it."
        actions={inst?.sampledAt ? <span className="small dim" title={dateTime(inst.sampledAt)}>sampled {relativeTime(inst.sampledAt)}</span> : undefined}
      />
      {error && (
        <CardBody>
          <ErrorNote>{error}</ErrorNote>
        </CardBody>
      )}
      {loading && !data && (
        <CardBody>
          <SkeletonTable rows={3} cols={6} />
        </CardBody>
      )}
      {data && !data.enabled && (
        <CardBody>
          <p className="dim small">No database server is configured.</p>
        </CardBody>
      )}
      {data && data.enabled && inst && (
        <>
          <CardBody>
            <div className="shdb__meters">
              <Meter label="Connections" value={`${inst.connections} / ${inst.maxConnections}`} ratio={inst.maxConnections > 0 ? inst.connections / inst.maxConnections : null} />
              {inst.cpuPercent !== null && <Meter label="CPU" value={`${pct(inst.cpuPercent)}%`} ratio={inst.cpuPercent / 100} />}
              <Meter
                label="Storage"
                value={inst.allocatedBytes ? `${bytes(inst.storageBytes)} of ${bytes(inst.allocatedBytes)}` : bytes(inst.storageBytes)}
                ratio={inst.allocatedBytes ? inst.storageBytes / inst.allocatedBytes : null}
              />
            </div>
          </CardBody>
          {data.apps.length === 0 ? (
            <CardBody>
              <p className="dim small">No app has a database yet.</p>
            </CardBody>
          ) : (
            <Table>
              <thead>
                <tr>
                  <th>App</th>
                  <th>Owner</th>
                  <th>Backends</th>
                  <th>CPU share</th>
                  <th>Size</th>
                  <th>State</th>
                  <th>Incidents (24 h)</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {data.apps.map((a) => (
                  <AppRow key={a.slug} app={a} onAction={onAction} busy={busy === a.slug} />
                ))}
              </tbody>
            </Table>
          )}
        </>
      )}
    </Card>
  )
}

function AppRow({ app: a, onAction, busy }: { app: OperatorDatabaseApp; onAction: (app: OperatorDatabaseApp, action: OperatorDatabaseAction) => void | Promise<void>; busy: boolean }) {
  const s = stateChip[a.state]
  const overLimit = a.limit > 0 && a.backends >= a.limit
  return (
    <tr>
      <td className="is-key">
        <Link to={`/apps/${a.name}/database`} className="link mono" title={a.slug}>
          {a.name}
        </Link>
      </td>
      <td className="small muted">{a.ownerEmail}</td>
      <td className={`shdb__num${overLimit ? ' shdb__num--hot' : ''}`}>
        {a.backends} / {a.limit}
      </td>
      <td className="shdb__num">{pct(a.activeShare * 100)}%</td>
      <td className="shdb__num">{bytes(a.sizeBytes)}</td>
      <td>
        <span className="row" style={{ gap: 6 }}>
          <Chip tone={s.tone} title={a.state === 'cooldown' && a.until ? `Until ${clockShort(a.until)}` : undefined}>
            {s.label}
            {a.state === 'cooldown' && a.until ? ` · ${clockShort(a.until)}` : ''}
          </Chip>
          {a.readOnly && <Chip tone="bad">Read-only</Chip>}
        </span>
      </td>
      <td className="shdb__num">{a.incidents24h}</td>
      <td>
        <span className="shdb__actions">
          {(a.state === 'cooldown' || a.state === 'suspended') && (
            <Button size="sm" disabled={busy} onClick={() => void onAction(a, 'lift')}>
              Lift
            </Button>
          )}
          {(a.state === 'ok' || a.state === 'notice') && (
            <ConfirmButton label="Cool down" question={`Cool ${a.name} down for an hour?`} disabled={busy} onConfirm={() => onAction(a, 'cooldown')} />
          )}
          {a.state !== 'suspended' && (
            <ConfirmButton label="Suspend" variant="danger" question={`Suspend ${a.name}'s database?`} disabled={busy} onConfirm={() => onAction(a, 'suspend')} />
          )}
        </span>
      </td>
    </tr>
  )
}
