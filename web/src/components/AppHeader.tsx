import { Link } from 'react-router-dom'
import type { App, CronJobInput, CronRun } from '../api/types'
import { clockShort, relativeTime } from '../lib/time'
import { CopyButton } from '../ui/Actions/CopyButton'
import { Button } from '../ui/Button/Button'
import { Chip } from '../ui/Chip/Chip'
import { BranchLink, CommitLink, RepoLink } from '../ui/GitHubLink/GitHubLink'
import { DeployStepper } from '../ui/DeployStepper/DeployStepper'
import { Notice } from '../ui/Feedback/Feedback'
import { FrameworkGlyph } from '../ui/Identity/Identity'
import { appStatus, isInProgress, Status } from '../ui/Status/Status'
import { runLabel, runTone } from './RunsTable'
import { ScheduleEditor } from './ScheduleEditor'
import './AppHeader.css'

/**
 * The white band at the top of an app page: name, address, status, and the
 * labeled stepper while a deployment is in flight or has just failed. A web
 * app set to 0 instances reads "Paused" with a pointer to Settings → Size;
 * one whose database is cooling down or suspended says so, pointing at the
 * Database tab. A job app has no address: the schedule sits where the address would, and is
 * editable in place, next to the last run and a Run now button.
 */
export function AppHeader({
  app,
  onDeploy,
  deploying,
  lastRun,
  onRunNow,
  running,
  onSaveSchedule,
}: {
  app: App
  onDeploy?: () => void
  deploying?: boolean
  /** Job apps: the most recent run, for the header chip. */
  lastRun?: CronRun | null
  onRunNow?: () => void
  running?: boolean
  onSaveSchedule?: (patch: CronJobInput) => Promise<void>
}) {
  const d = app.latestDeployment
  const host = app.url.replace(/^https?:\/\//, '')
  const showStepper = d && (isInProgress(d) || d.status === 'failed')
  const isJob = app.kind === 'job'
  const status = appStatus(app)
  return (
    <div className="apphead">
      <div className="apphead__inner">
        <div className="apphead__row">
          <div className="apphead__id">
            <FrameworkGlyph framework={app.framework} label={app.name} iconUrl={app.hasIcon ? `/api/v1/apps/${app.name}/icon?v=${encodeURIComponent(app.updatedAt)}` : undefined} />
            <div className="apphead__text">
              <h1 className="apphead__name">
                {app.name}
                <span className="apphead__kind">
                  {isJob ? (
                    <Chip tone="accent">Scheduled job</Chip>
                  ) : (
                    <Chip tone="accent" title={app.runtimeReason || undefined}>
                      {app.runtimeLabel}
                    </Chip>
                  )}
                </span>
              </h1>
              <div className="apphead__source">
                <RepoLink repo={app.repoFullName} />
                <span className="dim">·</span>
                <BranchLink repo={app.repoFullName} branch={app.defaultBranch} />
                {app.rootDir && (
                  <>
                    <span className="dim">·</span>
                    <span className="mono">/{app.rootDir}</span>
                  </>
                )}
              </div>
            </div>
          </div>
          <div className="apphead__actions">
            {isJob ? (
              <>
                {onSaveSchedule ? <ScheduleEditor app={app} onSave={onSaveSchedule} disabled={app.status === 'deleting'} /> : <span className="apphead__sched">{app.job ? `runs ${app.job.scheduleText}` : ''}</span>}
                {onRunNow && (
                  <Button onClick={onRunNow} loading={running} disabled={app.status === 'deleting' || !d || d.status !== 'live'}>
                    Run now
                  </Button>
                )}
              </>
            ) : (
              <>
                <span className="apphead__url">
                  <a href={app.url} target="_blank" rel="noreferrer" className="truncate">
                    {host}
                  </a>
                  <CopyButton text={app.url} />
                </span>
                <Button href={app.url} target="_blank" rel="noreferrer">
                  Open ↗
                </Button>
              </>
            )}
            {onDeploy && (
              <Button variant="primary" onClick={onDeploy} loading={deploying} disabled={app.status === 'deleting'}>
                Deploy now
              </Button>
            )}
          </div>
        </div>

        <div className="apphead__status">
          <Status status={status} />
          {d && (
            <span className="small dim">
              #{d.number} · <CommitLink repo={app.repoFullName} sha={d.commitSha} /> · {relativeTime(d.finishedAt ?? d.startedAt)}
              {status === 'paused' && (
                <>
                  {' '}· 0 instances · <Link to={`/apps/${app.name}/settings#size`}>Resume in Settings</Link>
                </>
              )}
              {status === 'throttled' && (
                <>
                  {' '}· <Link to={`/apps/${app.name}/database`}>database cooling down{app.database?.until ? ` until ${clockShort(app.database.until)}` : ''}</Link>
                </>
              )}
              {status === 'suspended' && (
                <>
                  {' '}· <Link to={`/apps/${app.name}/database`}>database suspended</Link>
                </>
              )}
            </span>
          )}
          {isJob && lastRun !== undefined && (
            <span className="row small" style={{ gap: 6 }}>
              <span className="dim">·</span>
              {lastRun ? (
                <>
                  <span className="dim">last run</span>
                  <Chip tone={runTone[lastRun.status]}>{runLabel[lastRun.status]}</Chip>
                  <span className="dim">{relativeTime(lastRun.startedAt)}</span>
                </>
              ) : (
                <span className="dim">not run yet</span>
              )}
            </span>
          )}
          {showStepper && (
            <div className="apphead__stepper">
              <DeployStepper deployment={d} runtime={app.runtime} />
            </div>
          )}
        </div>

        {app.status === 'deleting' && <Notice tone="warn">This app is being deleted. {isJob ? 'It will not run again.' : 'Its address will stop working shortly.'}</Notice>}
      </div>
    </div>
  )
}
