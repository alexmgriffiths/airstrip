import { Link } from 'react-router-dom'
import type { AuditEvent } from '../api/types'
import { dateTime, relativeTime } from '../lib/time'
import type { StatusTone } from '../ui/Status/Status'
import { Timeline, TimelineNode } from '../ui/Timeline/Timeline'

function toneFor(action: string): StatusTone {
  if (action.endsWith('.live') || action.endsWith('.created') || action.endsWith('.provisioned')) return 'ok'
  if (action.endsWith('.failed')) return 'bad'
  if (action.endsWith('.deleted') || action.endsWith('.removed')) return 'warn'
  if (action.endsWith('.started')) return 'info'
  return 'neutral'
}

/** "deployment.live" reads better as "deployment went live". */
export function describe(action: string): string {
  const [noun, verb] = action.split('.')
  if (!verb) return action
  const verbs: Record<string, string> = {
    live: 'went live',
    started: 'started',
    failed: 'failed',
    created: 'created',
    updated: 'updated',
    deleted: 'deleted',
    set: 'set',
    removed: 'removed',
    provisioned: 'provisioned',
    added: 'added',
    enabled: 'enabled',
    disabled: 'disabled',
    rollback: 'rolled back',
  }
  return `${noun.replace(/_/g, ' ')} ${verbs[verb] ?? verb}`
}

export function summarize(detail: Record<string, unknown>): string {
  return Object.entries(detail)
    .filter(([, v]) => v !== null && v !== undefined && v !== '')
    .map(([k, v]) => `${k}: ${Array.isArray(v) ? v.join(', ') : typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' · ')
}

/** Audit events on a rail. Links the app name unless `withinApp` is set. */
export function AuditList({ events, withinApp }: { events: AuditEvent[]; withinApp?: boolean }) {
  return (
    <Timeline ariaLabel="Activity">
      {events.map((e) => {
        const summary = summarize(e.detail)
        return (
          <TimelineNode
            key={e.id}
            tone={toneFor(e.action)}
            title={
              <>
                <span className="mono">{describe(e.action)}</span>
                {e.appName && !withinApp && (
                  <>
                    {' '}
                    <span className="dim">on</span>{' '}
                    <Link to={`/apps/${e.appName}`} className="link mono">
                      {e.appName}
                    </Link>
                  </>
                )}
              </>
            }
            meta={
              <>
                <span>{e.actorEmail}</span>
                <span title={dateTime(e.at)}>{relativeTime(e.at)}</span>
                {summary && <span>{summary}</span>}
              </>
            }
          />
        )
      })}
    </Timeline>
  )
}
