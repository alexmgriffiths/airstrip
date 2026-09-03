import type { App } from '../api/types'
import { relativeTime } from '../lib/time'
import { CopyButton } from '../ui/Actions/CopyButton'
import { Button } from '../ui/Button/Button'
import { BranchLink, CommitLink, RepoLink } from '../ui/GitHubLink/GitHubLink'
import { DeployStepper } from '../ui/DeployStepper/DeployStepper'
import { Notice } from '../ui/Feedback/Feedback'
import { FrameworkGlyph } from '../ui/Identity/Identity'
import { isInProgress, Status } from '../ui/Status/Status'
import './AppHeader.css'

/**
 * The white band at the top of an app page: name, address, status, and the
 * labelled stepper while a deployment is in flight or has just failed.
 */
export function AppHeader({ app, onDeploy, deploying }: { app: App; onDeploy?: () => void; deploying?: boolean }) {
  const d = app.latestDeployment
  const host = app.url.replace(/^https?:\/\//, '')
  const showStepper = d && (isInProgress(d) || d.status === 'failed')
  return (
    <div className="apphead">
      <div className="apphead__inner">
        <div className="apphead__row">
          <div className="apphead__id">
            <FrameworkGlyph framework={app.framework} />
            <div className="apphead__text">
              <h1 className="apphead__name">{app.name}</h1>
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
            <span className="apphead__url">
              <a href={app.url} target="_blank" rel="noreferrer" className="truncate">
                {host}
              </a>
              <CopyButton text={app.url} />
            </span>
            <Button href={app.url} target="_blank" rel="noreferrer">
              Open ↗
            </Button>
            {onDeploy && (
              <Button variant="primary" onClick={onDeploy} loading={deploying} disabled={app.status === 'deleting'}>
                Deploy now
              </Button>
            )}
          </div>
        </div>

        <div className="apphead__status">
          <Status status={d?.status} />
          {d && (
            <span className="small dim">
              #{d.number} · <CommitLink repo={app.repoFullName} sha={d.commitSha} /> · {relativeTime(d.finishedAt ?? d.startedAt)}
            </span>
          )}
          {showStepper && (
            <div className="apphead__stepper">
              <DeployStepper deployment={d} />
            </div>
          )}
        </div>

        {app.status === 'deleting' && <Notice tone="warn">This app is being deleted. Its address will stop working shortly.</Notice>}
      </div>
    </div>
  )
}
