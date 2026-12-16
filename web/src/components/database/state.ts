import type { DatabaseInfo } from '../../api/types'
import { bytes } from '../../lib/format'
import { clockShort } from '../../lib/time'

/** Whether there is anything to say: a state other than ok, or a full database. */
export function hasDatabaseNotice(db: DatabaseInfo | null | undefined): boolean {
  return !!db && (db.state !== 'ok' || db.readOnly)
}

export type LimitsChipTone = 'neutral' | 'warn' | 'bad'

/** What the limits chip says at a glance, and in what color. */
export function limitsChipLabel(db: DatabaseInfo): { text: string; tone: LimitsChipTone } {
  const limit = `${db.limits.storageGb} GB`
  if (db.readOnly) return { text: `Read-only · ${bytes(db.sizeBytes)} of ${limit}`, tone: 'bad' }
  if (db.state === 'suspended') return { text: 'Suspended', tone: 'bad' }
  if (db.state === 'cooldown') return { text: `Cooling down${db.until ? ` · until ${clockShort(db.until)}` : ''}`, tone: 'warn' }
  return { text: `Postgres · ${db.limits.connections} connections · ${limit}`, tone: db.state === 'notice' ? 'warn' : 'neutral' }
}
