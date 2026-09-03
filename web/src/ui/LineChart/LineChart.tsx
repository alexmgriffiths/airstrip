import { useState } from 'react'
import type { MetricMarker, MetricPoint } from '../../api/types'
import '../BarChart/BarChart.css'
import './LineChart.css'

/**
 * A single line with a soft area under it, for continuous measures like
 * CPU and memory. Same markers, scale and hover as the bar chart so the
 * Metrics tab reads as one set.
 */
export function LineChart({
  points,
  markers = [],
  max,
  unit = '',
  height = 140,
  compact,
  format = (v) => String(Math.round(v)),
}: {
  points: MetricPoint[]
  markers?: MetricMarker[]
  max?: number
  unit?: string
  height?: number
  compact?: boolean
  format?: (v: number) => string
}) {
  const [hover, setHover] = useState<number | null>(null)
  const W = 600
  const H = height
  const padL = compact ? 0 : 34
  const padB = compact ? 0 : 16
  const padT = compact ? 2 : 8
  const n = points.length
  const top = max ?? Math.max(1, ...points.map((p) => p.v)) * 1.1
  const innerW = W - padL
  const innerH = H - padB - padT
  const x = (i: number) => padL + (n > 1 ? (i / (n - 1)) * innerW : innerW / 2)
  const y = (v: number) => padT + innerH - (Math.min(v, top) / top) * innerH
  const t0 = n ? new Date(points[0].t).getTime() : 0
  const t1 = n ? new Date(points[n - 1].t).getTime() : 1
  const xAt = (iso: string) => padL + ((new Date(iso).getTime() - t0) / Math.max(1, t1 - t0)) * innerW
  const path = points.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p.v).toFixed(1)}`).join(' ')
  const area = n ? `${path} L${x(n - 1).toFixed(1)},${(padT + innerH).toFixed(1)} L${x(0).toFixed(1)},${(padT + innerH).toFixed(1)} Z` : ''
  const h = hover !== null ? points[hover] : null

  return (
    <div className={`bars line${compact ? ' bars--compact' : ''}`} style={{ height }}>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={n ? `${n} points, latest ${format(points[n - 1].v)}${unit}` : 'No data'}
        onMouseLeave={() => setHover(null)}
        onMouseMove={(e) => {
          if (compact || !n) return
          const r = e.currentTarget.getBoundingClientRect()
          const px = ((e.clientX - r.left) / r.width) * W
          setHover(Math.max(0, Math.min(n - 1, Math.round(((px - padL) / innerW) * (n - 1)))))
        }}
      >
        {!compact && (
          <g className="bars__grid">
            {[0.5, 1].map((f) => (
              <line key={f} x1={padL} x2={W} y1={y(top * f)} y2={y(top * f)} />
            ))}
            <text x={0} y={y(top) + 4} className="bars__ax">{format(top)}{unit}</text>
            <text x={0} y={y(top / 2) + 4} className="bars__ax">{format(top / 2)}{unit}</text>
            <text x={0} y={H - 2} className="bars__ax">0</text>
          </g>
        )}
        {n > 0 && <path d={area} className="line__area" />}
        {n > 0 && <path d={path} className="line__path" />}
        {!compact &&
          markers.map((m) => {
            const mx = xAt(m.at)
            if (Number.isNaN(mx) || mx < padL) return null
            return (
              <g key={m.number} className="bars__marker">
                <line x1={mx} x2={mx} y1={padT} y2={padT + innerH} />
                <text x={mx + 4} y={padT + 10}>#{m.number} live</text>
              </g>
            )
          })}
        {h && !compact && hover !== null && (
          <g className="line__cross">
            <line x1={x(hover)} x2={x(hover)} y1={padT} y2={padT + innerH} />
            <circle cx={x(hover)} cy={y(h.v)} r={3.5} />
          </g>
        )}
      </svg>
      {h && !compact && hover !== null && (
        <div className="bars__tip" style={{ left: `${(x(hover) / W) * 100}%` }}>
          <span className="mono">{new Date(h.t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>
          <b>{format(h.v)}{unit}</b>
        </div>
      )}
    </div>
  )
}
