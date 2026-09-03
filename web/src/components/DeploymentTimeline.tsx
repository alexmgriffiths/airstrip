import type { ReactNode } from 'react'
import type { Deployment } from '../api/types'
import { shortSha } from '../lib/slug'
import { dateTime, duration, relativeTime } from '../lib/time'
import { ConfirmButton } from '../ui/Actions/ConfirmButton'
import { Chip } from '../ui/Chip/Chip'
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

/**
 * The deployment history as a rail of numbered nodes. Pure: the page owns
 * the data, which node is open, and what rollback does. `renderLog` lets the
 * page mount a live build log inside the open node.
 */
export function DeploymentTimeline({
  deployments,
  branch,
  open,
  onToggle,
  canRollback,
  onRollback,
  renderLog,
}: {
  deployments: Deployment[]
  branch: string
  open: number | null
  onToggle: (n: number) => void
  canRollback: (d: Deployment) => boolean
  onRollback: (n: number) => void | Promise<void>
  renderLog: (d: Deployment) => ReactNode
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
              <span className="mono">{shortSha(d.commitSha)}</span>
              <span>
                {triggerLabel[d.trigger]} {d.trigger === 'push' ? branch : d.triggeredBy}
              </span>
              <span title={dateTime(d.startedAt)}>{relativeTime(d.startedAt)}</span>
              <span>{duration(d.startedAt, d.finishedAt)}</span>
              {d.scanPassed === false && <span style={{ color: 'var(--bad)' }}>security scan failed</span>}
            </>
          }
          aside={<Chip tone={statusTone(d.status)}>{statusLabel[d.status]}</Chip>}
          open={open === d.number}
          onToggle={() => onToggle(d.number)}
        >
          <div className="stack stack--lg">
            <DeployStepper deployment={d} />
            <div className="row row--between row--wrap row--start">
              <div className="grow" style={{ maxWidth: 560 }}>
                <KeyValue
                  items={[
                    { key: 'Build', value: <Chip tone={phaseTone(d.buildStatus)}>{d.buildStatus}</Chip> },
                    {
                      key: 'Security scan',
                      value: d.scanPassed === null ? <Chip>pending</Chip> : d.scanPassed ? <Chip tone="ok">passed</Chip> : <Chip tone="bad">failed</Chip>,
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
            </div>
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
