import './Meter.css'

export type MeterTone = 'accent' | 'ok' | 'warn' | 'bad'

/** Warn from 70% full, bad from 90%. */
function meterTone(ratio: number | null | undefined): MeterTone {
  if (ratio === null || ratio === undefined || !Number.isFinite(ratio)) return 'accent'
  if (ratio >= 0.9) return 'bad'
  if (ratio >= 0.7) return 'warn'
  return 'accent'
}

/**
 * A label, a value and a thin bar: how full something is. The tone follows
 * the ratio unless one is given. Without a ratio there is no bar, only the
 * numbers (a total nobody set a limit on).
 */
export function Meter({
  label,
  value,
  ratio,
  tone,
  size = 'md',
}: {
  label?: string
  value: string
  /** 0–1; null hides the bar. */
  ratio: number | null | undefined
  tone?: MeterTone
  size?: 'sm' | 'md'
}) {
  const t = tone ?? meterTone(ratio)
  const has = ratio !== null && ratio !== undefined && Number.isFinite(ratio)
  const width = has ? Math.max(0, Math.min(1, ratio)) * 100 : 0
  return (
    <div className={`meter meter--${size} meter--${t}`} role={has ? 'meter' : undefined} aria-valuemin={has ? 0 : undefined} aria-valuemax={has ? 100 : undefined} aria-valuenow={has ? Math.round(width) : undefined} aria-label={label}>
      <div className="meter__row">
        {label && <span className="meter__label">{label}</span>}
        <span className="meter__value">{value}</span>
      </div>
      {has && (
        <div className="meter__track">
          <div className="meter__fill" style={{ width: `${width}%` }} />
        </div>
      )}
    </div>
  )
}
