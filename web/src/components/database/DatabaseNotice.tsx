import type { DatabaseInfo } from '../../api/types'
import { bytes } from '../../lib/format'
import { clockShort } from '../../lib/time'
import { Button } from '../../ui/Button/Button'
import { Notice } from '../../ui/Feedback/Feedback'
import { CeilingNote } from '../settings/CeilingNote'
import { useResume } from './resume'
import { hasDatabaseNotice } from './state'

/**
 * The banner over the Overview and Database tabs when the database is not
 * simply fine: a notice or a cooldown (amber), a suspension or a full,
 * read-only database (red). Nothing when everything is ok.
 *
 * A cooldown and a suspension are both lifted from here: workspace admins get
 * "Resume now", which may be used once a day.
 */
export function DatabaseNotice({
  database: db,
  to,
  canResume,
  onResume,
  reliableStorageGb,
  settingsTo,
}: {
  database: DatabaseInfo | null | undefined
  to?: string
  /** The viewer is a workspace admin, so they may lift a cooldown or a suspension. */
  canResume?: boolean
  onResume?: () => Promise<void>
  /** What Reliable allows, when the app is on Standard and could have more room. */
  reliableStorageGb?: number
  /** Where the tier control lives, for the line about Reliable. */
  settingsTo?: string
}) {
  const { busy, refused, run } = useResume(onResume)
  if (!hasDatabaseNotice(db) || !db) return null
  const limit = `${db.limits.storageGb} GB`
  const link = to ? (
    <Button to={to} size="sm" variant="ghost">
      Database
    </Button>
  ) : undefined
  const stopped = db.state === 'cooldown' || db.state === 'suspended'
  const resumable = stopped && !!canResume && !!onResume
  const actions = (
    <>
      {resumable && (
        <Button size="sm" variant="primary" loading={busy} onClick={() => void run()}>
          Resume now
        </Button>
      )}
      {link}
    </>
  )
  const aside = resumable && (refused ? <span className="small"> {refused}</span> : <span className="small"> Fix what caused it, then resume the database yourself.</span>)
  return (
    <div className="stack stack--sm">
      {db.readOnly && (
        <Notice tone="error" actions={link}>
          <strong>
            Read-only: {bytes(db.sizeBytes)} of {limit}.
          </strong>{' '}
          Writes fail until the database is under {limit}. Delete rows you no longer need, or give the app more room by moving it to Reliable.
          {reliableStorageGb !== undefined && <CeilingNote to={settingsTo}>{reliableStorageGb} GB</CeilingNote>}
        </Notice>
      )}
      {db.state === 'notice' && (
        <Notice tone="warn" actions={link}>
          <strong>Database notice.</strong> {db.reason}
        </Notice>
      )}
      {db.state === 'cooldown' && (
        <Notice tone="warn" actions={actions}>
          <strong>Database cooling down{db.until ? ` until ${clockShort(db.until)}` : ''}.</strong> {db.reason}
          {aside}
        </Notice>
      )}
      {db.state === 'suspended' && (
        <Notice tone="error" actions={actions}>
          <strong>Database suspended.</strong> {db.reason}
          {aside}
        </Notice>
      )}
    </div>
  )
}
