import { Link } from 'react-router-dom'
import { api } from '../../api/client'
import type { App, AuditEvent, CronRun, MetricsResult } from '../../api/types'
import { AuditList } from '../../components/AuditList'
import { DatabaseNotice } from '../../components/database/DatabaseNotice'
import { useDatabaseControls } from '../../components/database/controls'
import { hasDatabaseNotice } from '../../components/database/state'
import { MetricTiles } from '../../components/MetricTiles'
import { RunsTable } from '../../components/RunsTable'
import { useFlag } from '../../lib/features'
import { dateTime, duration, relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { DeployStepper } from '../../ui/DeployStepper/DeployStepper'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { BranchLink, CommitLink, RepoLink } from '../../ui/GitHubLink/GitHubLink'
import { isInProgress, Status } from '../../ui/Status/Status'
import { KeyValue } from '../../ui/Table/Table'
import { couldRunCheaper, hasServer, runtimeLabel } from '../../lib/runtime'
import { useApp } from '../AppDetail'
import './Overview.css'

export function Overview() {
  const { app, runs } = useApp()
  const isJob = app.kind === 'job'
  const audit = usePoll(() => api.appAudit(app.name), { deps: [app.name, app.updatedAt] })
  // Metrics come from the ALB and the service; a job app has neither.
  const metrics = usePoll<MetricsResult | null>(() => (isJob ? Promise.resolve(null) : api.metrics(app.name, '1h')), { intervalMs: 60_000, active: !isJob, deps: [app.name, isJob] })
  return <OverviewBody app={app} audit={audit.data} auditError={audit.error} auditLoading={audit.loading} metrics={metrics.data} runs={runs} />
}

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }
const memLabel = (mb: number) => (mb >= 1024 ? `${mb / 1024} GB` : `${mb} MB`)

/** The landing tab: what is live, where it is, what is attached, what happened. */
export function OverviewBody({
  app,
  audit,
  auditError,
  auditLoading,
  metrics = null,
  runs = null,
}: {
  app: App
  audit: AuditEvent[] | null
  auditError?: string | null
  auditLoading?: boolean
  metrics?: MetricsResult | null
  /** Job apps: recent runs for the card that replaces the metric tiles. */
  runs?: CronRun[] | null
}) {
  const d = app.latestDeployment
  const base = `/apps/${app.name}`
  const db = useDatabaseControls(app)
  const isJob = app.kind === 'job'
  const host = app.url.replace(/^https?:\/\//, '')
  const signInFlag = useFlag('app-sign-in-gating')
  const showSignIn = signInFlag && app.requireAuth
  // The header already shows the stepper while a deployment is in flight or failed; show it here only at rest.
  const showStepper = !d || !(isInProgress(d) || d.status === 'failed')
  return (
    <div className="overview">
      {hasDatabaseNotice(app.database) && (
        <div className="overview__deploy">
          <DatabaseNotice
            database={app.database}
            to={`${base}/database`}
            canResume={db.canResume}
            onResume={db.onResume}
            reliableStorageGb={db.reliable?.storageGb}
            settingsTo={db.settingsTo}
          />
        </div>
      )}
      {isJob ? (
        <Card className="overview__deploy">
          <CardHeader
            title="Recent runs"
            description={app.job ? (app.job.enabled ? `Runs ${app.job.scheduleText}.` : `Paused. Would run ${app.job.scheduleText}.`) : undefined}
            actions={
              <Button to={`${base}/runs`} size="sm">
                All runs
              </Button>
            }
          />
          {runs && runs.length > 0 ? (
            <RunsTable appName={app.name} runs={runs.slice(0, 5)} showJob={false} />
          ) : (
            <CardBody>
              <p className="dim small">{runs ? 'Not run yet. The first run happens on the schedule, or press Run now above.' : 'Loading runs…'}</p>
            </CardBody>
          )}
        </Card>
      ) : (
        <div className="overview__deploy">
          <MetricTiles app={app} metrics={metrics} to={`${base}/metrics`} />
        </div>
      )}
      <Card className="overview__deploy">
        <CardHeader
          title="Latest deployment"
          description={d ? `Every push to ${app.defaultBranch} lands here.` : `Push to ${app.defaultBranch} or press Deploy now.`}
          actions={
            <Button to={`${base}/deployments`} size="sm">
              All deployments
            </Button>
          }
        />
        <CardBody className="stack stack--lg">
          {showStepper && <DeployStepper deployment={d} runtime={app.runtime} />}
          {d && (
            <div className="overview__commit">
              <div className="grow stack stack--sm">
                <span className="strong">{d.commitMessage || 'No commit message'}</span>
                <span className="small dim row row--wrap" style={{ gap: '2px 10px' }}>
                  <span>#{d.number}</span>
                  <CommitLink repo={app.repoFullName} sha={d.commitSha} />
                  <span>{d.trigger === 'push' ? `pushed to ${app.defaultBranch}` : `${d.trigger} by ${d.triggeredBy}`}</span>
                  <span title={dateTime(d.startedAt)}>{relativeTime(d.startedAt)}</span>
                  <span>{duration(d.startedAt, d.finishedAt)}</span>
                </span>
              </div>
              <Status status={d.status} />
            </div>
          )}
        </CardBody>
      </Card>

      <Card>
        <CardHeader title={isJob ? 'Source' : 'Address and source'} />
        <CardBody flush>
          <div className="overview__kv">
            <KeyValue
              items={[
                ...(isJob
                  ? [{ key: 'Runs', value: app.job ? `${app.job.scheduleText} · limit ${app.job.timeoutMinutes} min` : '' }, { key: 'Command', value: <span className="mono">{app.startCommand || 'image default'}</span> }]
                  : [
                      {
                        key: 'Address',
                        value: (
                          <a href={app.url} target="_blank" rel="noreferrer" className="link mono">
                            {host}
                          </a>
                        ),
                      },
                    ]),
                { key: 'Repository', value: <RepoLink repo={app.repoFullName} /> },
                { key: 'Branch', value: <BranchLink repo={app.repoFullName} branch={app.defaultBranch} /> },
                ...(app.rootDir ? [{ key: 'Root folder', value: <span className="mono">/{app.rootDir}</span> }] : []),
                { key: 'Framework', value: `${app.framework} · ${app.runtimeLabel.toLowerCase()}` },
                { key: 'Owner', value: app.ownerEmail },
              ]}
            />
          </div>
        </CardBody>
      </Card>

      <Card>
        <CardHeader
          title="Attached"
          actions={
            <Button to={`${base}/settings#addons`} size="sm" variant="ghost">
              Manage
            </Button>
          }
        />
        <CardBody className="stack">
          <div className="row row--wrap" style={{ gap: 8 }}>
            {app.hasDatabase && <Chip tone="ok">Postgres</Chip>}
            {app.hasCache && <Chip tone="ok">Redis</Chip>}
            {app.hasStorage && <Chip tone="ok">Storage</Chip>}
            {showSignIn && <Chip tone="accent">Sign-in required</Chip>}
            {!app.hasDatabase && !app.hasCache && !app.hasStorage && !showSignIn && (
              <span className="dim small">
                {!hasServer(app.runtime)
                  ? 'Nothing runs for a static site, so there is nothing to attach.'
                  : isJob || !signInFlag
                    ? 'Nothing yet. Add Postgres, Redis or storage from Settings.'
                    : 'Nothing yet. Add Postgres, Redis, storage, or sign-in from Settings.'}
              </span>
            )}
          </div>
          <KeyValue
            items={[
              {
                key: 'Runs as',
                value: (() => {
                  const cheaper = couldRunCheaper(app)
                  return (
                    <span>
                      {app.runtimeLabel}
                      {cheaper && (
                        <>
                          {' '}· <Link to={`${base}/settings#build`} className="link">could run {runtimeLabel[cheaper].toLowerCase()}</Link>
                        </>
                      )}
                    </span>
                  )
                })(),
              },
              ...(app.runtime === 'container' ? [{ key: 'Size', value: `${cpuLabel[app.cpu] ?? app.cpu} · ${memLabel(app.memoryMb)}` }] : []),
              ...(isJob
                ? []
                : [
                    {
                      key: 'Instances',
                      value: app.replicas === 0 ? <span className="row" style={{ gap: 6 }}>0 <Chip tone="warn">paused</Chip></span> : String(app.replicas),
                    },
                  ]),
              { key: 'Created', value: <span title={dateTime(app.createdAt)}>{relativeTime(app.createdAt)}</span> },
            ]}
          />
        </CardBody>
      </Card>

      <Card className="overview__activity">
        <CardHeader title="Recent activity" description="What happened to this app, newest first." />
        <CardBody>
          {auditError && <ErrorNote>{auditError}</ErrorNote>}
          {auditLoading && !audit && <SkeletonTable rows={4} cols={2} />}
          {audit && audit.length === 0 && <p className="dim small">Nothing yet.</p>}
          {audit && audit.length > 0 && <AuditList events={audit.slice(0, 8)} withinApp />}
          {audit && audit.length > 8 && (
            <p className="small dim" style={{ marginTop: 8 }}>
              Showing the latest 8. Admins can see everything under <Link to="/admin" className="link">Admin</Link>.
            </p>
          )}
        </CardBody>
      </Card>
    </div>
  )
}
