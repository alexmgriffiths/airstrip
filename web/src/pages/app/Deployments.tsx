import { useEffect, useState } from 'react'
import { api, failure } from '../../api/client'
import type { Deployment } from '../../api/types'
import { BuildLog } from '../../components/BuildLog'
import { useSession } from '../../components/Session'
import { Button } from '../../ui/Button/Button'
import { DeploymentTimeline } from '../../components/DeploymentTimeline'
import { usePoll } from '../../lib/usePoll'
import { withSpan } from '../../lib/telemetry'
import { EmptyState, ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { isInProgress } from '../../ui/Status/Status'
import { useToast } from '../../ui/Toast/Toast'
import { useApp } from '../AppDetail'

export function Deployments() {
  const { app, reloadApp, lastStarted, deployNow, deploying } = useApp()
  const { me } = useSession()
  const toast = useToast()
  const [open, setOpen] = useState<number | null>(null)

  async function cancel(d: Deployment) {
    try {
      await api.cancelDeployment(app.name, d.number)
      toast.notify(`Deployment #${d.number} cancelled.`)
      await Promise.all([reload(), reloadApp()])
    } catch (e) {
      toast.fail(failure(e, 'Could not cancel that deployment.'))
    }
  }

  async function override(d: Deployment) {
    try {
      const nd = await withSpan('deploy.override', { 'app.name': app.name, 'deployment.number': d.number }, () => api.overrideDeployment(app.name, d.number))
      toast.notify(`Deploying #${d.number}'s build anyway as deployment #${nd.number}.`)
      setOpen(nd.number)
      await Promise.all([reload(), reloadApp()])
    } catch (e) {
      toast.fail(failure(e, 'Could not deploy that build.'))
    }
  }

  const anyBusy = isInProgress(app.latestDeployment)
  const { data, error, loading, reload } = usePoll(() => api.deployments(app.name), {
    intervalMs: 5_000,
    active: anyBusy,
    deps: [app.name, anyBusy],
  })

  // Open the node for a deployment just started from the header, or the one in flight.
  useEffect(() => {
    if (lastStarted !== null) setOpen(lastStarted)
    else if (app.latestDeployment && isInProgress(app.latestDeployment)) setOpen(app.latestDeployment.number)
  }, [lastStarted, app.latestDeployment])

  async function rollback(n: number) {
    try {
      const d = await withSpan('rollback', { 'app.name': app.name, 'deployment.number': n }, () => api.rollback(app.name, n))
      toast.notify(`Rolling back to #${n} as deployment #${d.number}.`)
      setOpen(d.number)
      await Promise.all([reload(), reloadApp()])
    } catch (e) {
      toast.fail(failure(e, 'Rollback failed to start.'))
    }
  }

  const liveNumber = data?.find((d) => d.status === 'live')?.number

  return (
    <div className="stack stack--lg">
      <p className="muted small">
        Every push to <span className="mono">{app.defaultBranch}</span> lands here. Open a deployment for its build log; older
        ones can be put back live.
      </p>

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !data && <SkeletonTable rows={5} cols={4} />}
      {data && data.length === 0 && (
        <EmptyState
          compact
          title="Nothing deployed yet"
          body={`Push to ${app.defaultBranch}, or deploy its current head right now.`}
          action={
            <Button variant="primary" onClick={deployNow} loading={deploying} disabled={app.status === 'deleting'}>
              Deploy now
            </Button>
          }
        />
      )}

      {data && data.length > 0 && (
        <DeploymentTimeline
          deployments={data}
          repo={app.repoFullName}
          branch={app.defaultBranch}
          open={open}
          onToggle={(n) => setOpen(open === n ? null : n)}
          canRollback={(d) => !!d.imageUri && d.number !== liveNumber && !anyBusy && app.status !== 'deleting'}
          onRollback={rollback}
          renderLog={(d) => <BuildLog appName={app.name} deployment={d} />}
          onRetry={!anyBusy && app.status !== 'deleting' ? () => deployNow() : undefined}
          onOverride={me.workspace.role !== 'member' && !anyBusy && app.status !== 'deleting' ? override : undefined}
          onCancel={cancel}
        />
      )}
    </div>
  )
}
