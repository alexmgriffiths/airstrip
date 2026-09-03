import type { ReactNode } from 'react'
import './ScheduleBuilder.css'

/**
 * A schedule as a sentence with blanks: "Every [weekday] at [06:30] UTC".
 * The value is the plain form the control plane accepts ("every 15
 * minutes", or a five-field cron line); the blanks are derived from it on
 * every render, so the component is fully controlled and can edit an
 * existing schedule as easily as it builds a new one.
 */

export type Shape = 'day' | 'weekday' | 'weekend' | 'mon' | 'tue' | 'wed' | 'thu' | 'fri' | 'sat' | 'sun' | 'monthly' | 'hour' | 'm5' | 'm10' | 'm15' | 'm30' | 'custom'

const DAYS: { key: Shape; n: number; label: string }[] = [
  { key: 'sun', n: 0, label: 'Sunday' },
  { key: 'mon', n: 1, label: 'Monday' },
  { key: 'tue', n: 2, label: 'Tuesday' },
  { key: 'wed', n: 3, label: 'Wednesday' },
  { key: 'thu', n: 4, label: 'Thursday' },
  { key: 'fri', n: 5, label: 'Friday' },
  { key: 'sat', n: 6, label: 'Saturday' },
]

const SHAPES: { value: Shape; label: string }[] = [
  { value: 'day', label: 'day' },
  { value: 'weekday', label: 'weekday' },
  { value: 'weekend', label: 'weekend day' },
  ...DAYS.map((d) => ({ value: d.key, label: d.label })),
  { value: 'monthly', label: '1st of the month' },
  { value: 'hour', label: 'hour' },
  { value: 'm5', label: '5 minutes' },
  { value: 'm10', label: '10 minutes' },
  { value: 'm15', label: '15 minutes' },
  { value: 'm30', label: '30 minutes' },
  { value: 'custom', label: 'custom cron…' },
]

export type Parsed = { shape: Shape; time: string; raw: string }

const pad = (n: number) => String(n).padStart(2, '0')

/** Reads a schedule string back into blanks. Anything unrecognised is "custom". */
export function parseSchedule(value: string): Parsed {
  const s = value.trim().toLowerCase()
  const every = /^every (\d+) minutes$/.exec(s)
  if (every) {
    const n = Number(every[1])
    const shape = ([5, 10, 15, 30] as const).includes(n as 5 | 10 | 15 | 30) ? (`m${n}` as Shape) : 'custom'
    return { shape, time: '09:00', raw: value }
  }
  const f = s.split(/\s+/)
  if (f.length === 5) {
    const [mi, h, dom, mon, dow] = f
    const m = Number(mi)
    const hh = Number(h)
    if (Number.isInteger(m) && m >= 0 && m < 60 && mon === '*') {
      if (h === '*' && dom === '*' && dow === '*') return { shape: 'hour', time: `00:${pad(m)}`, raw: value }
      if (Number.isInteger(hh) && hh >= 0 && hh < 24) {
        const time = `${pad(hh)}:${pad(m)}`
        if (dom === '1' && dow === '*') return { shape: 'monthly', time, raw: value }
        if (dom === '*') {
          if (dow === '*') return { shape: 'day', time, raw: value }
          if (dow === '1-5') return { shape: 'weekday', time, raw: value }
          if (dow === '0,6' || dow === '6,0') return { shape: 'weekend', time, raw: value }
          const d = DAYS.find((x) => String(x.n) === dow)
          if (d) return { shape: d.key, time, raw: value }
        }
      }
    }
  }
  return { shape: 'custom', time: '09:00', raw: value }
}

/** Builds the schedule string for a shape and time. */
export function buildSchedule(shape: Shape, time: string, raw = ''): string {
  const [h, m] = time.split(':').map((v) => Number(v) || 0)
  switch (shape) {
    case 'day':
      return `${m} ${h} * * *`
    case 'weekday':
      return `${m} ${h} * * 1-5`
    case 'weekend':
      return `${m} ${h} * * 0,6`
    case 'monthly':
      return `${m} ${h} 1 * *`
    case 'hour':
      return `${m} * * * *`
    case 'm5':
    case 'm10':
    case 'm15':
    case 'm30':
      return `every ${shape.slice(1)} minutes`
    case 'custom':
      return raw
    default: {
      const d = DAYS.find((x) => x.key === shape)
      return d ? `${m} ${h} * * ${d.n}` : raw
    }
  }
}

/** A sentence for what a schedule string means, for previews before the server has read it back. */
export function describeSchedule(value: string): string {
  const p = parseSchedule(value)
  const at = `at ${p.time} UTC`
  switch (p.shape) {
    case 'day':
      return `every day ${at}`
    case 'weekday':
      return `every weekday ${at}`
    case 'weekend':
      return `every weekend day ${at}`
    case 'monthly':
      return `on the 1st of every month ${at}`
    case 'hour':
      return `every hour at :${p.time.split(':')[1]}`
    case 'm5':
    case 'm10':
    case 'm15':
    case 'm30':
      return `every ${p.shape.slice(1)} minutes`
    case 'custom':
      return value.trim() || ''
    default: {
      const d = DAYS.find((x) => x.key === p.shape)
      return d ? `every ${d.label} ${at}` : value
    }
  }
}

export function ScheduleBuilder({ value, onChange, id = 'schedule', disabled }: { value: string; onChange: (v: string) => void; id?: string; disabled?: boolean }) {
  const p = parseSchedule(value)
  const timed = !['hour', 'm5', 'm10', 'm15', 'm30', 'custom'].includes(p.shape)
  const setShape = (shape: Shape) => onChange(buildSchedule(shape, p.time, shape === 'custom' ? '' : p.raw))
  return (
    <div className="sb" aria-label="Schedule">
      <span className="sb__word">Every</span>
      <Pill>
        <select id={id} className="sb__select" value={p.shape} disabled={disabled} onChange={(e) => setShape(e.target.value as Shape)} aria-label="How often">
          {SHAPES.map((s) => (
            <option key={s.value} value={s.value}>
              {s.label}
            </option>
          ))}
        </select>
      </Pill>
      {timed && (
        <>
          <span className="sb__word">at</span>
          <Pill>
            <input className="sb__time" type="time" value={p.time} disabled={disabled} onChange={(e) => onChange(buildSchedule(p.shape, e.target.value || '09:00'))} aria-label="Time of day, UTC" />
          </Pill>
          <span className="sb__word dim">UTC</span>
        </>
      )}
      {p.shape === 'hour' && (
        <>
          <span className="sb__word">at minute</span>
          <Pill>
            <input
              className="sb__minute"
              type="number"
              min={0}
              max={59}
              value={Number(p.time.split(':')[1]) || 0}
              disabled={disabled}
              onChange={(e) => onChange(buildSchedule('hour', `00:${pad(Math.min(59, Math.max(0, Number(e.target.value) || 0)))}`))}
              aria-label="Minute of the hour"
            />
          </Pill>
        </>
      )}
      {p.shape === 'custom' && (
        <>
          <input className="sb__cron mono" value={p.raw} disabled={disabled} placeholder="30 6 * * 1-5" spellCheck={false} onChange={(e) => onChange(e.target.value)} aria-label="Cron line" />
          <span className="sb__word dim small">five fields, UTC</span>
        </>
      )}
    </div>
  )
}

function Pill({ children }: { children: ReactNode }) {
  return <span className="sb__pill">{children}</span>
}
