import type { Deployment, DeploymentStatus } from '../api/types'

const labels: Record<DeploymentStatus, string> = {
  queued: 'Queued',
  building: 'Building',
  deploying: 'Deploying',
  live: 'Live',
  failed: 'Failed',
  superseded: 'Superseded',
}

export function StatusBadge({ status }: { status: DeploymentStatus | null | undefined }) {
  if (!status) return <span className="badge badge--none">Not deployed</span>
  return <span className={`badge badge--${status}`}>{labels[status]}</span>
}

export function isInProgress(d: Deployment | null | undefined): boolean {
  return !!d && (d.status === 'queued' || d.status === 'building' || d.status === 'deploying')
}
