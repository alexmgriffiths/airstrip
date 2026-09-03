import { useEffect, useState } from 'react'
import { api, ApiError } from '../../api/client'
import type { Deployment, ScanFinding } from '../../api/types'
import { BuildLog } from '../../components/BuildLog'
import { useSession } from '../../components/Session'
import { Button } from '../../ui/Button/Button'
import { DeploymentTimeline } from '../../components/DeploymentTimeline'
import { usePoll } from '../../lib/usePoll'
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
      toast.fail(e instanceof ApiError ? e.message : 'Could not cancel that deployment.')
    }
  }

  async function allowFinding(d: Deployment, f: ScanFinding, note: string) {
    try {
      await api.addScanAllow(f.id, note, { appName: app.name, deployment: d.number })
      toast.notify(`${f.id} is allowed on every app from the next build. Press "Build again" to rebuild #${d.number}.`)
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not allow that finding.')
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
      const d = await api.rollback(app.name, n)
      toast.notify(`Rolling back to #${n} as deployment #${d.number}.`)
      setOpen(d.number)
      await Promise.all([reload(), reloadApp()])
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Rollback failed to start.')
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
          onAllowFinding={me.role === 'admin' ? allowFinding : undefined}
          onRetry={!anyBusy && app.status !== 'deleting' ? () => deployNow() : undefined}
          onCancel={cancel}
        />
      )}
    </div>
  )
}
