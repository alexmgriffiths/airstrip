import { Link } from 'react-router-dom'
import type { AuditEvent } from '../api/types'
import { useProduct } from '../lib/product'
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

const named: Record<string, string> = {
  'db.query': 'ran a query',
  'db.write': 'ran a write query',
  'storage.upload': 'uploaded a file',
  'storage.download': 'downloaded a file',
  'storage.delete': 'deleted files',
  'storage.folder': 'created a folder',
  'storage.enable': 'added storage',
  'storage.disable': 'removed storage',
  'storage.retention': 'changed storage retention',
  'cache.enable': 'added Redis',
  'cache.disable': 'removed Redis',
  'cache.flush': 'flushed Redis',
  'database.provision': 'added Postgres',
  'notifications.slack': 'changed the Slack channel',
  'notifications.app': 'changed deploy notifications',
  'app.public': 'made the app public (no sign-in)',
  'deploy.blocked': 'had a deployment blocked',
  'deploy.cancel': 'cancelled a deployment',
  'deploy.superseded': 'replaced a build with a newer push',
  'deploy.push_queued': 'queued a push behind the current rollout',
  'deploy.stalled': 'had a stalled stack creation cancelled',
  'storage.orphan_removed': 'removed a leftover storage bucket',
  'user.operator': 'changed operator access',
  'workspace.create': 'created the workspace',
  'workspace.rename': 'renamed the workspace',
  'workspace.role': 'changed a role',
  'workspace.remove': 'removed a member',
  'workspace.invite': 'invited someone',
  'workspace.uninvite': 'revoked an invite',
  'workspace.join': 'joined the workspace',
  'app.create': 'created the app',
  'app.update': 'changed settings',
  'app.delete': 'deleted the app',
  'env.set': 'set variables',
  'env.delete': 'removed a variable',
  'deployment.trigger': 'started a deployment',
  'deployment.rollback': 'rolled back',
  'job.create': 'added a scheduled job',
  'job.update': 'changed a scheduled job',
  'job.delete': 'removed a scheduled job',
  'job.run': 'ran a job by hand',
}

/** Action names read as sentences: "db.write" becomes "ran a write query". `configFile` names the repo's config file ("airstrip.json"). */
export function describe(action: string, configFile = 'the config file'): string {
  if (action === 'config.apply') return `applied ${configFile}`
  if (named[action]) return named[action]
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
    // The statement hash is for matching, not reading.
    .filter(([k, v]) => k !== 'sqlSha256' && v !== null && v !== undefined && v !== '')
    .map(([k, v]) => `${k}: ${Array.isArray(v) ? v.join(', ') : typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' · ')
}

/** Audit events on a rail. Links the app name unless `withinApp` is set. */
export function AuditList({ events, withinApp }: { events: AuditEvent[]; withinApp?: boolean }) {
  const product = useProduct()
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
                <span>{describe(e.action, `${product.slug}.json`)}</span>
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
