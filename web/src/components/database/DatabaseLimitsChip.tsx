import { useState } from 'react'
import type { DatabaseInfo } from '../../api/types'
import { bytes, setting } from '../../lib/format'
import { Button } from '../../ui/Button/Button'
import { Meter } from '../../ui/Meter/Meter'
import { Popover } from '../../ui/Popover/Popover'
import { KeyValue } from '../../ui/Table/Table'
import { CeilingNote } from '../settings/CeilingNote'
import { useResume } from './resume'
import { limitsChipLabel } from './state'
import './DatabaseLimitsChip.css'

/**
 * The chip in the Database tab bar: "Postgres · 10 connections · 2 GB"
 * when all is well, otherwise the state. Pressing it opens "Your database":
 * every limit the database comes with, how big it is, what Reliable would
 * raise it to, and — after a cooldown or a suspension — Resume now.
 */
export function DatabaseLimitsChip({
  database: db,
  canResume,
  onResume,
  reliable,
  settingsTo,
}: {
  database: DatabaseInfo
  /** The viewer is a workspace admin, so they may lift a cooldown or a suspension. */
  canResume?: boolean
  onResume?: () => Promise<void>
  /** What Reliable allows, when the app is on Standard. */
  reliable?: { connections: number; storageGb: number }
  /** Where the tier control lives, for the line about Reliable. */
  settingsTo?: string
}) {
  const [open, setOpen] = useState(false)
  const { busy, refused, run } = useResume(onResume)
  const { text, tone } = limitsChipLabel(db)
  const l = db.limits
  const capacity = l.storageGb * 1024 ** 3
  const ratio = capacity > 0 ? db.sizeBytes / capacity : null
  return (
    <Popover
      open={open}
      onClose={() => setOpen(false)}
      align="end"
      trigger={
        <button type="button" className={`dbchip dbchip--${tone}`} aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          <span className="dbchip__dot" aria-hidden="true" />
          {text}
          <span className="dbchip__caret" aria-hidden="true">
            ▾
          </span>
        </button>
      }
    >
      <div className="dbchip__panel">
        <h4 className="dbchip__title">Your database</h4>
        <KeyValue
          items={[
            { key: 'Connections', value: String(l.connections) },
            { key: 'Storage', value: `${l.storageGb} GB` },
            { key: 'Statement time', value: setting(l.statementTimeout) },
            { key: 'Idle transaction', value: setting(l.idleTransaction) },
            { key: 'Lock wait', value: setting(l.lockTimeout) },
            { key: 'Sort memory', value: setting(l.workMem) },
            { key: 'Temp disk', value: setting(l.tempDisk) },
          ]}
        />
        <div className="dbchip__size">
          <Meter size="sm" label="Size" value={`${bytes(db.sizeBytes)} of ${l.storageGb} GB`} ratio={ratio} tone={db.readOnly ? 'bad' : undefined} />
        </div>
        {(db.state === 'cooldown' || db.state === 'suspended') && canResume && onResume && (
          <div className="dbchip__resume">
            <Button size="sm" variant="primary" loading={busy} onClick={() => void run()}>
              Resume now
            </Button>
            {refused && <p className="dbchip__foot">{refused}</p>}
          </div>
        )}
        {reliable && (
          <div className="dbchip__foot">
            <CeilingNote to={settingsTo}>
              {reliable.connections} connections and {reliable.storageGb} GB
            </CeilingNote>
          </div>
        )}
      </div>
    </Popover>
  )
}
