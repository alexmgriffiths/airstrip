import { useState } from 'react'
import { NavLink, Outlet, useOutletContext, useParams } from 'react-router-dom'
import { api } from '../api/client'
import type { App } from '../api/types'
import { CopyButton } from '../components/CopyButton'
import { Empty, ErrorNote, Loading } from '../components/Notice'
import { RunwayStrip } from '../components/RunwayStrip'
import { isInProgress, StatusBadge } from '../components/StatusBadge'
import { relativeTime } from '../lib/time'
import { usePoll } from '../lib/usePoll'

export type AppContext = { app: App; reloadApp: () => Promise<void> }

export function useApp(): AppContext {
  return useOutletContext<AppContext>()
}

export function AppDetail() {
  const { name = '' } = useParams()
  const [app, setApp] = useState<App | null>(null)
  const busy = isInProgress(app?.latestDeployment)
  const { data, error, reload: reloadApp } = usePoll(() => api.app(name), {
    intervalMs: 5_000,
    active: busy,
    deps: [name],
  })
  if (data !== app) setApp(data)

  if (error && !app) {
    return (
      <div className="page page--narrow">
        {error.toLowerCase().includes('not found') ? (
          <Empty title="No app with that name" body="It may have been deleted." action={{ to: '/', label: 'Back to apps' }} />
        ) : (
          <ErrorNote>{error}</ErrorNote>
        )}
      </div>
    )
  }
  if (!app) {
    return (
      <div className="page">
        <Loading>Loading {name}</Loading>
      </div>
    )
  }

  const d = app.latestDeployment
  const failedAt = d?.status === 'failed' ? (d.buildStatus === 'failed' ? 'build' : 'deploy') : undefined

  return (
    <div className="page">
      <div className="app-head">
        <div className="row row--between row--wrap">
          <div>
            <div className="eyebrow">
              {app.repoFullName} · {app.defaultBranch}
              {app.rootDir ? ` · /${app.rootDir}` : ''}
            </div>
            <div className="app-head__name">{app.name}</div>
          </div>
          <div className="row row--wrap">
            <StatusBadge status={d?.status} />
            {d && (
              <span className="small dim">
                #{d.number} · {relativeTime(d.finishedAt ?? d.startedAt)}
              </span>
            )}
          </div>
        </div>
        <div className="row row--wrap">
          <span className="app-url">
            <a href={app.url} target="_blank" rel="noreferrer" className="truncate">
              {app.url}
            </a>
            <CopyButton text={app.url} />
          </span>
          <a className="btn" href={app.url} target="_blank" rel="noreferrer">
            Open ↗
          </a>
        </div>
        <RunwayStrip status={d?.status ?? null} failedAt={failedAt} />
        {app.status === 'deleting' && (
          <div className="notice notice--error">This app is being deleted. Its address will stop working shortly.</div>
        )}
      </div>

      <nav className="tabs" aria-label="App sections">
        <NavLink to="" end>
          Deployments
        </NavLink>
        <NavLink to="logs">Logs</NavLink>
        <NavLink to="variables">Variables</NavLink>
        <NavLink to="database">Database</NavLink>
        <NavLink to="settings">Settings</NavLink>
      </nav>

      <Outlet context={{ app, reloadApp } satisfies AppContext} />
    </div>
  )
}
