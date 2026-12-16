import { Link } from 'react-router-dom'
import type { App, MetricPoint, MetricsResult } from '../api/types'
import { bytes as fmtBytes, pct } from '../lib/format'
import { BarChart } from '../ui/BarChart/BarChart'
import { LineChart } from '../ui/LineChart/LineChart'
import './MetricTiles.css'

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }
const last = (pts: { v: number }[] | undefined) => (pts && pts.length ? pts[pts.length - 1].v : null)
const sum = (pts: { v: number }[] | undefined) => (pts ? pts.reduce((a, p) => a + p.v, 0) : null)
const avg = (pts: { v: number }[] | undefined) => (pts && pts.length ? pts.reduce((a, p) => a + p.v, 0) / pts.length : null)
const max = (pts: { v: number }[] | undefined) => (pts && pts.length ? Math.max(...pts.map((p) => p.v)) : null)
const ms = (v: number | null) => (v === null ? '—' : v >= 1000 ? `${(v / 1000).toFixed(1)} s` : `${Math.round(v)} ms`)

/**
 * The Overview's glance at the last hour. Three tiles every app has —
 * Requests, Errors, Response time — plus one the runtime owns: CPU for a
 * container, Running now for serverless, Bandwidth for a static site.
 */
export function MetricTiles({ app, metrics, to }: { app: App; metrics: MetricsResult | null; to: string }) {
  const s = metrics?.series
  const req = sum(s?.requests)
  const err = sum(s?.errors5xx)
  const lat = avg(s?.latency)
  const tile = (label: string, value: string, detail: string, pts: MetricPoint[] | undefined, opts: { tone?: 'bad'; owned?: boolean; kind?: 'bar' | 'line'; max?: number } = {}) => (
    <Link to={to} className={`mtile${opts.owned ? ' mtile--owned' : ''}`}>
      <span className="mtile__l">{label}</span>
      <span className={`mtile__n${opts.tone ? ` is-${opts.tone}` : ''}`}>{value}</span>
      <span className="mtile__d">{detail}</span>
      <span className="mtile__spark">
        {!pts || pts.length === 0 ? <span className="mtile__nodata">no data yet</span> : opts.kind === 'bar' ? <BarChart points={pts} compact height={26} /> : <LineChart points={pts} compact height={26} max={opts.max} />}
      </span>
    </Link>
  )
  const owned = (() => {
    switch (app.runtime) {
      case 'serverless': {
        const now = max(s?.concurrency)
        return tile('Running now', now === null ? '—' : String(Math.round(now)), 'copies at once · last hour', s?.concurrency, { owned: true })
      }
      case 'static': {
        const b = sum(s?.bytes)
        return tile('Bandwidth', b === null ? '—' : fmtBytes(b), 'served · last hour', s?.bytes, { owned: true, kind: 'bar' })
      }
      default: {
        const cpu = last(s?.cpu)
        return tile('CPU', cpu === null ? '—' : `${pct(cpu)}%`, `of ${cpuLabel[app.cpu] ?? app.cpu} · last hour`, s?.cpu, { owned: true, max: 100 })
      }
    }
  })()
  return (
    <div className="mtiles mtiles--4" aria-label="Last hour">
      {tile('Requests', req === null ? '—' : Math.round(req).toLocaleString('en'), 'last hour', s?.requests, { kind: 'bar' })}
      {tile('Errors', err === null ? '—' : Math.round(err).toLocaleString('en'), '5xx · last hour', s?.errors5xx, { tone: err ? 'bad' : undefined, kind: 'bar' })}
      {tile('Response time', ms(lat), `${app.runtime === 'static' ? 'average at the edge' : 'average'} · last hour`, s?.latency)}
      {owned}
    </div>
  )
}
