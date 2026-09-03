import type { Deployment, DeploymentStatus } from '../../api/types'
import './Status.css'

export type StatusTone = 'neutral' | 'ok' | 'warn' | 'bad' | 'info'

export const statusLabel: Record<DeploymentStatus, string> = {
  queued: 'Queued',
  building: 'Building',
  deploying: 'Deploying',
  live: 'Live',
  failed: 'Failed',
  superseded: 'Superseded',
}

export function statusTone(status: DeploymentStatus | null | undefined): StatusTone {
  switch (status) {
    case 'live':
      return 'ok'
    case 'failed':
      return 'bad'
    case 'queued':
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
 * deployed, queued, building, deploying, live, failed, superseded.
 */
export function Status({ status, size = 'md' }: { status: DeploymentStatus | null | undefined; size?: 'sm' | 'md' | 'lg' }) {
  const tone = statusTone(status)
  const inFlight = status === 'queued' || status === 'building' || status === 'deploying'
  return (
    <span className={`status status--${tone} status--${size}`}>
      <StatusDot tone={tone} pulse={inFlight} />
      {status ? statusLabel[status] : 'Not deployed'}
    </span>
  )
}
