import { useState } from 'react'
import { Outlet, useNavigate, useOutletContext, useParams } from 'react-router-dom'
import { api, failure } from '../api/client'
import type { App, CronJobInput, CronRun } from '../api/types'
import { AppHeader } from '../components/AppHeader'
import { useSession } from '../components/Session'
import { useFlag } from '../lib/features'
import { usePoll } from '../lib/usePoll'
import { withSpan } from '../lib/telemetry'
import { EmptyState, ErrorNote } from '../ui/Feedback/Feedback'
import { SkeletonAppHeader, SkeletonTable } from '../ui/Skeleton/Skeleton'
import { isInProgress } from '../ui/Status/Status'
import { Tabs } from '../ui/Tabs/Tabs'
import { RuntimeNotice } from '../components/RuntimeNotice'
import { useToast } from '../ui/Toast/Toast'

export type AppContext = {
  app: App
  reloadApp: () => Promise<void>
  /** Number of the deployment most recently started from this page, so the timeline can open it. */
  lastStarted: number | null
  deployNow: () => void
  deploying: boolean
  /** Job apps: recent runs, polled here so the header and Overview share them. */
  runs: CronRun[] | null
  reloadRuns: () => Promise<void>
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
  const jobsFlag = useFlag('scheduled-jobs')
  const { data, error, reload: reloadApp } = usePoll(() => api.app(name), {
    intervalMs: 5_000,
    active: busy,
    deps: [name],
  })
  const isJob = app?.kind === 'job'
  const [runningNow, setRunningNow] = useState(false)
  const runsPoll = usePoll<CronRun[] | null>(() => (isJob ? api.jobRuns(name, 10) : Promise.resolve(null)), {
    intervalMs: 10_000,
    active: isJob,
    deps: [name, isJob],
  })
  if (data !== app) setApp(data)

  async function deployNow() {
    if (!app) return
    setDeploying(true)
    try {
      const d = await withSpan('deploy now', { 'app.name': app.name }, () => api.deploy(app.name))
      toast.notify(`Deployment #${d.number} started.`)
      setLastStarted(d.number)
      await reloadApp()
      navigate(`/apps/${app.name}/deployments`)
    } catch (e) {
      toast.fail(failure(e, 'Could not start a deployment.'))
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
      <AppHeader
        app={app}
        onDeploy={() => void deployNow()}
        deploying={deploying}
        lastRun={isJob ? (runsPoll.data?.[0] ?? null) : undefined}
        running={runningNow}
        onRunNow={
          isJob
            ? async () => {
                setRunningNow(true)
                try {
                  await api.runJob(app.name, 'run')
                  toast.notify('Started a run. Its output shows up under Runs in a few seconds.')
                  await runsPoll.reload()
                } catch (e) {
                  toast.fail(failure(e, 'Could not start a run.'))
                } finally {
                  setRunningNow(false)
                }
              }
            : undefined
        }
        onSaveSchedule={
          isJob
            ? async (patch: CronJobInput) => {
                await api.updateJob(app.name, 'run', patch)
                toast.notify(patch.enabled === false ? 'Paused. Redeploying so the schedule stops.' : 'Saved. Redeploying so the schedule takes effect.')
                await reloadApp()
              }
            : undefined
        }
      />
      {app.runtimeNotice && (
        <RuntimeNotice
          app={app}
          onDismiss={async () => {
            try {
              await api.dismissRuntimeNotice(app.name)
              await reloadApp()
            } catch (e) {
              toast.fail(failure(e, 'Could not dismiss the notice.'))
            }
          }}
        />
      )}
      <Tabs
        bleed
        ariaLabel="App sections"
        items={[
          { to: base, label: 'Overview', end: true },
          { to: `${base}/deployments`, label: 'Deployments' },
          { to: `${base}/logs`, label: 'Logs' },
          // A job app is the job: its runs get a tab, and Metrics (built on the ALB) does not apply.
          ...(isJob ? [{ to: `${base}/runs`, label: 'Runs' }] : [...(jobsFlag ? [{ to: `${base}/jobs`, label: 'Jobs' }] : []), { to: `${base}/metrics`, label: 'Metrics' }]),
          // Egress is moderation evidence for the platform team; owners never see it.
          ...(me.operator ? [{ to: `${base}/egress`, label: 'Egress' }] : []),
          // Database and Storage exist only while the add-on is attached.
          ...(app.hasDatabase ? [{ to: `${base}/database`, label: 'Database' }] : []),
          ...(app.hasStorage ? [{ to: `${base}/storage`, label: 'Storage' }] : []),
          { to: `${base}/settings`, label: 'Settings' },
        ]}
      />
      <div className="page">
        <Outlet context={{ app, reloadApp, lastStarted, deployNow: () => void deployNow(), deploying, runs: runsPoll.data ?? null, reloadRuns: runsPoll.reload } satisfies AppContext} />
      </div>
    </>
  )
}
