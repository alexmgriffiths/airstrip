import { Link, useNavigate } from 'react-router-dom'
import type { App } from '../../api/types'
import { useFlag } from '../../lib/features'
import { relativeTime } from '../../lib/time'
import { Chip } from '../Chip/Chip'
import { CommitLink } from '../GitHubLink/GitHubLink'
import { FrameworkGlyph } from '../Identity/Identity'
import { appStatus, Status, statusLabel } from '../Status/Status'
import './AppCard.css'

/**
 * One app on the board: glyph, name, address, last commit, status and
 * recency. The name is the real link and is stretched over the whole card;
 * the address and the commit are separate links that open GitHub or the app.
 */
export function AppCard({ app, showOwner }: { app: App; showOwner?: boolean }) {
  const d = app.latestDeployment
  const host = app.url.replace(/^https?:\/\//, '')
  const navigate = useNavigate()
  const status = appStatus(app)
  const signInFlag = useFlag('app-sign-in-gating')
  return (
    <div className="appcard" onClick={() => navigate(`/apps/${app.name}`)}>
      <div className="appcard__top">
        <FrameworkGlyph framework={app.framework} label={app.name} iconUrl={app.hasIcon ? `/api/v1/apps/${app.name}/icon?v=${encodeURIComponent(app.updatedAt)}` : undefined} />
        <div className="appcard__id">
          <Link to={`/apps/${app.name}`} className="appcard__name appcard__stretch" aria-label={`${app.name}, ${status ? statusLabel[status].toLowerCase() : 'not deployed'}`} onClick={(e) => e.stopPropagation()}>
            {app.name}
          </Link>
          {app.kind === 'job' ? (
            <span className="appcard__host" title="Runs on a schedule; no address">
              {app.job ? (app.job.enabled ? `runs ${app.job.scheduleText}` : `paused · ${app.job.scheduleText}`) : 'scheduled job'}
            </span>
          ) : (
            <a
              className="appcard__host"
              href={app.url}
              target="_blank"
              rel="noreferrer"
              onClick={(e) => e.stopPropagation()}
              title={`Open ${host} in a new tab`}
            >
              {host}
            </a>
          )}
        </div>
        <div className="appcard__flags">
          {app.kind === 'job' ? <Chip tone="accent">Job</Chip> : <Chip tone="accent">{app.runtimeLabel}</Chip>}
          {signInFlag && app.requireAuth && <Chip tone="accent">Sign-in</Chip>}
        </div>
      </div>
      <div className="appcard__commit">
        {d ? (
          <>
            <span className="appcard__msg">{d.commitMessage || 'No commit message'}</span>
            <span className="appcard__sha">
              <CommitLink repo={app.repoFullName} sha={d.commitSha} />
            </span>
          </>
        ) : (
          <span className="dim">Waiting for the first deployment.</span>
        )}
      </div>
      <div className="appcard__bottom">
        <Status status={status} size="sm" />
        <span className="appcard__when">
          {showOwner && <span>{app.ownerEmail} · </span>}
          {relativeTime(d?.finishedAt ?? d?.startedAt ?? app.updatedAt)}
        </span>
      </div>
    </div>
  )
}
