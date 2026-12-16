import type { ReactNode } from 'react'
import type { Deployment } from '../api/types'
import { ScanReport } from './ScanReport'
import { dateTime, duration, relativeTime } from '../lib/time'
import { ConfirmButton } from '../ui/Actions/ConfirmButton'
import { Chip } from '../ui/Chip/Chip'
import { CommitLink } from '../ui/GitHubLink/GitHubLink'
import { DeployStepper } from '../ui/DeployStepper/DeployStepper'
import { KeyValue } from '../ui/Table/Table'
import { isInProgress, statusLabel, statusTone } from '../ui/Status/Status'
import { Timeline, TimelineNode } from '../ui/Timeline/Timeline'

const triggerLabel: Record<Deployment['trigger'], string> = {
  push: 'pushed to',
  manual: 'deployed by',
  rollback: 'rolled back by',
}

const phaseTone = (p: Deployment['buildStatus']) =>
  p === 'succeeded' ? 'ok' : p === 'failed' ? 'bad' : p === 'running' ? 'info' : 'neutral'

/** Live, and the scan reported something: worth a quiet chip, not a failure. */
const warned = (d: Deployment) => d.status === 'live' && d.scanBlocked === '' && (d.scanFindings ?? []).length > 0

const scanChip = (d: Deployment) => ((d.scanFindings ?? []).length === 0 ? 'passed' : 'passed · findings reported')

/**
 * The deployment history as a rail of numbered nodes. Pure: the page owns
 * the data, which node is open, and what rollback does. `renderLog` lets the
 * page mount a live build log inside the open node.
 */
export function DeploymentTimeline({
  deployments,
  repo,
  branch,
  open,
  onToggle,
  canRollback,
  onRollback,
  renderLog,
  onRetry,
  onOverride,
  onCancel,
}: {
  deployments: Deployment[]
  /** "acme/echo", for commit links. */
  repo: string
  branch: string
  open: number | null
  onToggle: (n: number) => void
  canRollback: (d: Deployment) => boolean
  onRollback: (n: number) => void | Promise<void>
  renderLog: (d: Deployment) => ReactNode
  /** Rebuild the same commit after a blocked scan. */
  onRetry?: (d: Deployment) => void
  /** Workspace owners and admins only: deploy a scan-blocked build anyway. */
  onOverride?: (d: Deployment) => Promise<void>
  /** Stop a deployment that is building or rolling out. */
  onCancel?: (d: Deployment) => void | Promise<void>
}) {
  return (
    <Timeline ariaLabel="Deployments">
      {deployments.map((d) => (
        <TimelineNode
          key={d.id}
          number={`#${d.number}`}
          tone={statusTone(d.status)}
          pulse={isInProgress(d)}
          title={d.commitMessage || 'No commit message'}
          meta={
            <>
              <CommitLink repo={repo} sha={d.commitSha} />
              <span>
                {triggerLabel[d.trigger]} {d.trigger === 'push' ? branch : d.triggeredBy}
              </span>
              <span title={dateTime(d.startedAt)}>{relativeTime(d.startedAt)}</span>
              <span>{duration(d.startedAt, d.finishedAt)}</span>
              {d.buildStatus === 'skipped' && <span>reused image, no build</span>}
              {d.scanPassed === false && (
                <span style={{ color: 'var(--bad)' }}>
                  {d.scanBlocked === 'secrets' ? 'blocked: a secret in the repository' : 'blocked by the security scan'}
                </span>
              )}
              {d.scanPassed !== false && d.scanFindings?.length > 0 && <span>scan findings reported</span>}
            </>
          }
          aside={
            <>
              {warned(d) && <Chip tone="warn">Findings</Chip>}
              <Chip tone={statusTone(d.status)}>{statusLabel[d.status]}</Chip>
            </>
          }
          open={open === d.number}
          onToggle={() => onToggle(d.number)}
        >
          <div className="stack stack--lg">
            <DeployStepper deployment={d} />
            <div className="row row--between row--wrap row--start">
              <div className="grow" style={{ maxWidth: 560 }}>
                <KeyValue
                  items={[
                    { key: 'Build', value: d.buildStatus === 'skipped' ? <Chip>skipped · reused image</Chip> : <Chip tone={phaseTone(d.buildStatus)}>{d.buildStatus}</Chip> },
                    {
                      key: 'Security scan',
                      value:
                        d.buildStatus === 'skipped' ? (
                          <Chip>skipped · image already scanned</Chip>
                        ) : d.scanPassed === null ? (
                          <Chip>pending</Chip>
                        ) : d.scanPassed ? (
                          <Chip tone={d.scanFindings?.length ? 'warn' : 'ok'}>{scanChip(d)}</Chip>
                        ) : (
                          <Chip tone="bad">{d.scanBlocked === 'secrets' ? 'blocked · secret' : 'blocked'}</Chip>
                        ),
                    },
                    { key: 'Rollout', value: <Chip tone={phaseTone(d.rolloutStatus)}>{d.rolloutStatus}</Chip> },
                    ...(d.stackEvent ? [{ key: 'Last event', value: <span className="small">{d.stackEvent}</span> }] : []),
                    ...(d.imageUri ? [{ key: 'Image', value: <span className="mono small dim">{d.imageUri}</span> }] : []),
                  ]}
                />
              </div>
              {canRollback(d) && (
                <ConfirmButton label="Roll back to this" question={`Put #${d.number} back live?`} onConfirm={() => onRollback(d.number)} />
              )}
              {onCancel && isInProgress(d) && (
                <ConfirmButton
                  label="Cancel"
                  variant="danger"
                  question={d.rolloutStatus === 'running' ? 'Stop this rollout? The previous version keeps serving.' : 'Stop this build?'}
                  onConfirm={() => onCancel(d)}
                />
              )}
            </div>
            {(d.scanFindings?.length > 0 || d.scanSummary) && (
              <ScanReport
                deployment={d}
                onRetry={onRetry ? () => onRetry(d) : undefined}
                onOverride={onOverride && d.scanBlocked !== '' ? () => onOverride(d) : undefined}
              />
            )}
            <div className="stack stack--sm">
              <span className="eyebrow">Build log</span>
              {renderLog(d)}
            </div>
          </div>
        </TimelineNode>
      ))}
    </Timeline>
  )
}
