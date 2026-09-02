import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../api/client'
import type { App } from '../api/types'
import { Empty, ErrorNote, Loading } from '../components/Notice'
import { useSession } from '../components/Session'
import { isInProgress, StatusBadge } from '../components/StatusBadge'
import { relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'

export function Apps() {
  const { me } = useSession()
  // Poll only while a deployment is in flight; otherwise one fetch is enough.
  const [apps, setApps] = useState<App[] | null>(null)
  const busy = !!apps?.some((a) => isInProgress(a.latestDeployment))
  const { data, error, loading } = usePoll(api.apps, { intervalMs: 10_000, active: busy })
  if (data !== apps) setApps(data)

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <div className="eyebrow">Departures</div>
          <h1>Apps</h1>
        </div>
        <Link to="/new" className="btn btn--accent">
          New app
        </Link>
      </div>

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !apps && <Loading>Loading apps</Loading>}

      {apps && apps.length === 0 && (
        <Empty
          title="No apps yet"
          body="Connect a GitHub repository and Runway builds it, hosts it, and gives it an address. No AWS, no tickets."
          action={{ to: '/new', label: 'Create your first app' }}
        />
      )}

      {apps && apps.length > 0 && (
        <div className="board" role="table" aria-label="Apps">
          <div className="board__row board__head" role="row">
            <span className="eyebrow">App</span>
            <span className="eyebrow">Address</span>
            <span className="eyebrow">Source</span>
            <span className="eyebrow">Status</span>
            <span className="eyebrow" style={{ textAlign: 'right' }}>
              Updated
            </span>
          </div>
          {apps.map((a) => {
            const d = a.latestDeployment
            return (
              <Link key={a.id} to={`/apps/${a.name}`} className="board__row board__row--link" role="row">
                <span>
                  <span className="board__name">{a.name}</span>
                  {me.role === 'admin' && a.ownerEmail !== me.email && (
                    <span className="small dim" style={{ display: 'block' }}>
                      {a.ownerEmail}
                    </span>
                  )}
                </span>
                <a
                  className="board__url truncate"
                  href={a.url}
                  target="_blank"
                  rel="noreferrer"
                  onClick={(e) => e.stopPropagation()}
                >
                  {a.url.replace(/^https?:\/\//, '')}
                </a>
                <span className="small muted truncate">
                  {a.repoFullName}
                  <span className="dim"> · {a.framework}</span>
                </span>
                <span>
                  <StatusBadge status={d?.status} />
                </span>
                <span className="board__time">{relativeTime(d?.finishedAt ?? d?.startedAt ?? a.updatedAt)}</span>
              </Link>
            )
          })}
        </div>
      )}
    </div>
  )
}
