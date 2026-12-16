import type { App, Deployment, DeploymentStatus } from '../../api/types'
import './Status.css'

export type StatusTone = 'neutral' | 'ok' | 'warn' | 'bad' | 'info'

/** What an app reads as: its latest deployment's status, paused, or what its database is doing to it. */
export type AppStatus = DeploymentStatus | 'paused' | 'throttled' | 'suspended'

export const statusLabel: Record<AppStatus, string> = {
  queued: 'Queued',
  building: 'Building',
  deploying: 'Deploying',
  live: 'Live',
  failed: 'Failed',
  superseded: 'Superseded',
  paused: 'Paused',
  throttled: 'Throttled',
  suspended: 'Suspended',
}

/**
 * The word for an app as a whole. While a deployment is in flight or has
 * failed, that status wins. Then the database: a suspended database reads
 * "Suspended", one cooling down reads "Throttled". A web app whose
 * instances are set to 0 has stopped serving even though its last
 * deployment succeeded, so it reads "Paused" rather than "Live".
 */
export function appStatus(app: Pick<App, 'kind' | 'replicas' | 'latestDeployment' | 'database'>): AppStatus | null | undefined {
  const d = app.latestDeployment
  if (isInProgress(d) || d?.status === 'failed') return d?.status
  if (app.database?.state === 'suspended') return 'suspended'
  if (app.database?.state === 'cooldown') return 'throttled'
  if (app.kind === 'web' && app.replicas === 0 && d?.status === 'live') return 'paused'
  return d?.status
}

export function statusTone(status: AppStatus | null | undefined): StatusTone {
  switch (status) {
    case 'live':
      return 'ok'
    case 'failed':
    case 'suspended':
      return 'bad'
    case 'queued':
    case 'throttled':
      return 'warn'
    case 'building':
    case 'deploying':
      return 'info'
    default:
      return 'neutral'
  }
}

export function isInProgress(d: Deployment | null | undefined): boolean {
  return !!d && (d.status === 'queued' || d.status === 'building' || d.status === 'deploying')
}

/** A 7px dot. Pulses while something is in flight. */
export function StatusDot({ tone = 'neutral', pulse }: { tone?: StatusTone; pulse?: boolean }) {
  return <span className={`sdot sdot--${tone}${pulse ? ' sdot--pulse' : ''}`} aria-hidden="true" />
}

/**
 * A dot and one word. The whole status vocabulary of the platform: not
 * deployed, queued, building, deploying, live, failed, superseded, paused
 * (which swaps the dot for a two-bar pause mark), throttled and suspended.
 */
export function Status({ status, size = 'md' }: { status: AppStatus | null | undefined; size?: 'sm' | 'md' | 'lg' }) {
  const tone = statusTone(status)
  const inFlight = status === 'queued' || status === 'building' || status === 'deploying'
  return (
    <span className={`status status--${tone} status--${size}`}>
      {status === 'paused' ? <span className="sglyph sglyph--pause" aria-hidden="true" /> : <StatusDot tone={tone} pulse={inFlight} />}
      {status ? statusLabel[status] : 'Not deployed'}
    </span>
  )
}
