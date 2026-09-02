import { useState } from 'react'
import { api, ApiError } from '../../api/client'
import type { Deployment } from '../../api/types'
import { ConfirmButton } from '../../components/Confirm'
import { LogBox } from '../../components/LogBox'
import { ErrorNote, Loading } from '../../components/Notice'
import { isInProgress, StatusBadge } from '../../components/StatusBadge'
import { useToast } from '../../components/Toast'
import { shortSha } from '../../lib/slug'
import { dateTime, duration, relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { useApp } from '../AppDetail'

const triggerLabel: Record<Deployment['trigger'], string> = {
  push: 'push to',
  manual: 'deployed by',
  rollback: 'rolled back by',
}

export function Deployments() {
  const { app, reloadApp } = useApp()
  const toast = useToast()
  const [open, setOpen] = useState<number | null>(null)
  const [deploying, setDeploying] = useState(false)

  const anyBusy = isInProgress(app.latestDeployment)
  const { data, error, loading, reload } = usePoll(() => api.deployments(app.name), {
    intervalMs: 5_000,
    active: anyBusy,
    deps: [app.name, anyBusy],
  })

  async function deployNow() {
    setDeploying(true)
    try {
      const d = await api.deploy(app.name)
      toast.notify(`Deployment #${d.number} started.`)
      setOpen(d.number)
      await Promise.all([reload(), reloadApp()])
    } catch (e) {
      toast.fail(e instanceof ApiError ? e.message : 'Could not start a deployment.')
    } finally {
      setDeploying(false)
    }
  }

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
    <div className="stack" style={{ gap: 16 }}>
      <div className="row row--between row--wrap">
        <p className="muted small">
          Every push to <span className="mono">{app.defaultBranch}</span> lands here. You can also deploy the current
          head by hand.
        </p>
        <button className="btn btn--primary" onClick={() => void deployNow()} disabled={deploying || app.status === 'deleting'}>
          {deploying ? 'Starting…' : 'Deploy now'}
        </button>
      </div>

      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !data && <Loading>Loading deployments</Loading>}
      {data && data.length === 0 && (
        <div className="card empty">
          <h2>Nothing deployed yet</h2>
          <p>Push to {app.defaultBranch} or press “Deploy now”.</p>
        </div>
      )}

      {data && data.length > 0 && (
        <div className="deploy-list">
          {data.map((d) => {
            const isOpen = open === d.number
            const canRollback = !!d.imageUri && d.number !== liveNumber && !isInProgress(app.latestDeployment)
            return (
              <div key={d.id}>
                <button
                  type="button"
                  className={`deploy${isOpen ? ' is-open' : ''}`}
                  onClick={() => setOpen(isOpen ? null : d.number)}
                  aria-expanded={isOpen}
                >
                  <span className="deploy__n">#{d.number}</span>
                  <span className="grow">
                    <span className="deploy__msg">{d.commitMessage || 'No commit message'}</span>
                    <span className="deploy__meta">
                      <span className="mono">{shortSha(d.commitSha)}</span>
                      <span>
                        {triggerLabel[d.trigger]} {d.trigger === 'push' ? app.defaultBranch : d.triggeredBy}
                      </span>
                      <span title={dateTime(d.startedAt)}>{relativeTime(d.startedAt)}</span>
                      <span>{duration(d.startedAt, d.finishedAt)}</span>
                      {d.scanPassed === false && <span style={{ color: 'var(--fail)' }}>security scan failed</span>}
                    </span>
                  </span>
                  <span className="deploy__side">
                    <StatusBadge status={d.status} />
                  </span>
                </button>
                {isOpen && (
                  <div className="deploy__detail stack">
                    <div className="row row--between row--wrap">
                      <span className="small muted">
                        Build: <b>{d.buildStatus}</b> · Rollout: <b>{d.rolloutStatus}</b>
                        {d.stackEvent ? <> · {d.stackEvent}</> : null}
                      </span>
                      {canRollback && (
                        <ConfirmButton
                          label="Roll back to this"
                          question={`Put #${d.number} back live?`}
                          onConfirm={() => rollback(d.number)}
                        />
                      )}
                    </div>
                    <BuildLogs appName={app.name} deployment={d} />
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

function BuildLogs({ appName, deployment }: { appName: string; deployment: Deployment }) {
  const building = deployment.buildStatus === 'pending' || deployment.buildStatus === 'running'
  const { data, error, loading } = usePoll(() => api.buildLogs(appName, deployment.number), {
    intervalMs: 3_000,
    active: building,
    deps: [appName, deployment.number, building],
  })
  return (
    <div className="stack" style={{ gap: 8 }}>
      <span className="eyebrow">Build log</span>
      {error && <ErrorNote>{error}</ErrorNote>}
      {loading && !data ? (
        <Loading>Fetching build log</Loading>
      ) : (
        <LogBox lines={data?.lines ?? []} empty={building ? 'Waiting for the build to start…' : 'No build output was recorded.'} />
      )}
    </div>
  )
}
