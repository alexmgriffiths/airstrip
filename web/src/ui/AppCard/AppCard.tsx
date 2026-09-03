import { Link } from 'react-router-dom'
import type { App } from '../../api/types'
import { relativeTime } from '../../lib/time'
import { Chip } from '../Chip/Chip'
import { FrameworkGlyph } from '../Identity/Identity'
import { Status } from '../Status/Status'
import './AppCard.css'

/**
 * One app on the board: glyph, name, address, last commit, status and
 * recency. The whole card is the link; the address is a second link that
 * opens the app itself.
 */
export function AppCard({ app, showOwner }: { app: App; showOwner?: boolean }) {
  const d = app.latestDeployment
  const host = app.url.replace(/^https?:\/\//, '')
  return (
    <Link to={`/apps/${app.name}`} className="appcard" aria-label={`${app.name}, ${d ? d.status : 'not deployed'}`}>
      <div className="appcard__top">
        <FrameworkGlyph framework={app.framework} />
        <div className="appcard__id">
          <span className="appcard__name">{app.name}</span>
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
        </div>
        <div className="appcard__flags">
          {app.requireAuth && <Chip tone="accent">Sign-in</Chip>}
        </div>
      </div>
      <div className="appcard__commit">
        {d ? (
          <>
            <span className="appcard__msg">{d.commitMessage || 'No commit message'}</span>
            <span className="appcard__sha mono">{d.commitSha.slice(0, 7)}</span>
          </>
        ) : (
          <span className="dim">Waiting for the first deployment.</span>
        )}
      </div>
      <div className="appcard__bottom">
        <Status status={d?.status} size="sm" />
        <span className="appcard__when">
          {showOwner && <span>{app.ownerEmail} · </span>}
          {relativeTime(d?.finishedAt ?? d?.startedAt ?? app.updatedAt)}
        </span>
      </div>
    </Link>
  )
}
