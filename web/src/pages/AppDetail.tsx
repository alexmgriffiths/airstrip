import { useState } from 'react'
import { Outlet, useNavigate, useOutletContext, useParams } from 'react-router-dom'
import { api, ApiError } from '../api/client'
import type { App } from '../api/types'
import { AppHeader } from '../components/AppHeader'
import { useSession } from '../components/Session'
import { usePoll } from '../lib/usePoll'
import { EmptyState, ErrorNote } from '../ui/Feedback/Feedback'
import { SkeletonAppHeader, SkeletonTable } from '../ui/Skeleton/Skeleton'
import { isInProgress } from '../ui/Status/Status'
import { Tabs } from '../ui/Tabs/Tabs'
import { useToast } from '../ui/Toast/Toast'

export type AppContext = {
  app: App
  reloadApp: () => Promise<void>
  /** Number of the deployment most recently started from this page, so the timeline can open it. */
  lastStarted: number | null
  deployNow: () => void
  deploying: boolean
}

export function useApp(): AppContext {
  return useOutletContext<AppContext>()
}

export function AppDetail() {
  const { name = '' } = useParams()
  const { me } = useSession()
  const toast = useToast()
  const navigate = useNavigate()
  const [app, setApp] = useState<App | null>(null)
  const [deploying, setDeploying] = useState(false)
  const [lastStarted, setLastStarted] = useState<number | null>(null)
  const busy = isInProgress(app?.latestDeployment)
  const { data, error, reload: reloadApp } = usePoll(() => api.app(name), {
    intervalMs: 5_000,
    active: busy,
    deps: [name],
  })
  if (data !== app) setApp(data)

  async function deployNow() {
    if (!app) return
    setDeploying(true)
    try {
      const d = await api.deploy(app.name)
      toast.notify(`Deployment #${d.number} started.`)
      setLastStarted(d.number)
      await reloadApp()
      navigate(`/apps/${app.name}/deployments`)
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not start a deployment.')
    } finally {
      setDeploying(false)
    }
  }

  if (error && !app) {
    return (
      <div className="page page--narrow">
        {error.toLowerCase().includes('not found') ? (
          <EmptyState title="No app with that name" body="It may have been deleted." action={{ to: '/', label: 'Back to apps' }} />
        ) : (
          <ErrorNote>{error}</ErrorNote>
        )}
      </div>
    )
  }
  if (!app) {
    return (
      <>
        <div className="apphead">
          <SkeletonAppHeader />
        </div>
        <div className="page">
          <SkeletonTable rows={4} />
        </div>
      </>
    )
  }

  const base = `/apps/${app.name}`
  return (
    <>
      <AppHeader app={app} onDeploy={() => void deployNow()} deploying={deploying} />
      <Tabs
        bleed
        ariaLabel="App sections"
        items={[
          { to: base, label: 'Overview', end: true },
          { to: `${base}/deployments`, label: 'Deployments' },
          { to: `${base}/logs`, label: 'Logs' },
          { to: `${base}/metrics`, label: 'Metrics' },
          // Egress is moderation evidence for admins; owners never see it.
          ...(me.role === 'admin' ? [{ to: `${base}/egress`, label: 'Egress' }] : []),
          // Database and Storage exist only while the add-on is attached.
          ...(app.hasDatabase ? [{ to: `${base}/database`, label: 'Database' }] : []),
          ...(app.hasStorage ? [{ to: `${base}/storage`, label: 'Storage' }] : []),
          { to: `${base}/settings`, label: 'Settings' },
        ]}
      />
      <div className="page">
        <Outlet context={{ app, reloadApp, lastStarted, deployNow: () => void deployNow(), deploying } satisfies AppContext} />
      </div>
    </>
  )
}
