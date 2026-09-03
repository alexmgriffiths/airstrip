import { useState } from 'react'
import type { MetricMarker, MetricPoint } from '../../api/types'
import './BarChart.css'

/**
 * One bar per bucket, hand-drawn SVG. An optional second series (errors)
 * stacks in red inside each bar, and deployments that went live in the
 * window appear as dashed markers with their number. `max` pins the scale
 * (100 for percentages); otherwise it fits the data.
 */
export function BarChart({
  points,
  errors,
  markers = [],
  max,
  unit = '',
  height = 140,
  compact,
  format = (v) => String(Math.round(v)),
}: {
  points: MetricPoint[]
  errors?: MetricPoint[]
  markers?: MetricMarker[]
  max?: number
  unit?: string
  height?: number
  /** Sparkline mode: no axes, no labels, no hover. */
  compact?: boolean
  format?: (v: number) => string
}) {
  const [hover, setHover] = useState<number | null>(null)
  const W = 600
  const H = height
  const padL = compact ? 0 : 34
  const padB = compact ? 0 : 16
  const padT = compact ? 2 : 8
  const n = Math.max(points.length, 1)
  const top = max ?? Math.max(1, ...points.map((p) => p.v)) * 1.1
  const innerW = W - padL
  const innerH = H - padB - padT
  const slot = innerW / n
  const bw = Math.max(1, slot * 0.7)
  const y = (v: number) => padT + innerH - (Math.min(v, top) / top) * innerH
  const t0 = points[0] ? new Date(points[0].t).getTime() : 0
  const t1 = points[n - 1] ? new Date(points[n - 1].t).getTime() : 1
  const x = (iso: string) => padL + ((new Date(iso).getTime() - t0) / Math.max(1, t1 - t0)) * (innerW - slot) + slot / 2
  const errAt = (i: number) => errors?.[i]?.v ?? 0
  const h = hover !== null ? points[hover] : null

  return (
    <div className={`bars${compact ? ' bars--compact' : ''}`} style={{ height }}>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" onMouseLeave={() => setHover(null)} role="img" aria-label={points.length ? `${points.length} buckets, latest ${format(points[n - 1].v)}${unit}` : 'No data'}>
        {!compact && (
          <g className="bars__grid">
            {[0.5, 1].map((f) => (
              <line key={f} x1={padL} x2={W} y1={y(top * f)} y2={y(top * f)} />
            ))}
            <text x={0} y={y(top) + 4} className="bars__ax">
              {format(top)}
              {unit}
            </text>
            <text x={0} y={y(top / 2) + 4} className="bars__ax">
              {format(top / 2)}
              {unit}
            </text>
            <text x={0} y={H - 2} className="bars__ax">
              0
            </text>
          </g>
        )}
        {points.map((p, i) => {
          const bx = padL + i * slot + (slot - bw) / 2
          const yTop = y(p.v)
          const e = errAt(i)
          const yErr = y(e)
          return (
            <g key={p.t} onMouseEnter={() => !compact && setHover(i)}>
              <rect x={bx} y={yTop} width={bw} height={Math.max(0, padT + innerH - yTop)} className={`bars__bar${hover === i ? ' is-hover' : ''}`} />
              {e > 0 && <rect x={bx} y={yErr} width={bw} height={Math.max(1, padT + innerH - yErr)} className="bars__err" />}
              {!compact && <rect x={padL + i * slot} y={0} width={slot} height={H} fill="transparent" />}
            </g>
          )}
        )}
        {!compact &&
          markers.map((m) => {
            const mx = x(m.at)
            if (Number.isNaN(mx) || mx < padL) return null
            return (
              <g key={m.number} className="bars__marker">
                <line x1={mx} x2={mx} y1={padT} y2={padT + innerH} />
                <text x={mx + 4} y={padT + 10}>
                  #{m.number} live
                </text>
              </g>
            )
          })}
      </svg>
      {h && !compact && (
        <div className="bars__tip" style={{ left: `${((padL + (hover ?? 0) * slot + slot / 2) / W) * 100}%` }}>
          <span className="mono">{new Date(h.t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>
          <b>
            {format(h.v)}
            {unit}
          </b>
          {errAt(hover ?? 0) > 0 && <span className="bars__tip-err">{format(errAt(hover ?? 0))} × 5xx</span>}
        </div>
      )}
    </div>
  )
}
