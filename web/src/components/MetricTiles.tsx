import { Link } from 'react-router-dom'
import type { App, MetricPoint, MetricsResult } from '../api/types'
import { pct } from '../lib/format'
import { BarChart } from '../ui/BarChart/BarChart'
import { LineChart } from '../ui/LineChart/LineChart'
import './MetricTiles.css'

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }
const last = (pts: { v: number }[]) => (pts.length ? pts[pts.length - 1].v : null)
const sum = (pts: { v: number }[]) => pts.reduce((a, p) => a + p.v, 0)

/** The Overview's glance at the last hour: CPU, memory, requests, each with a sparkline. */
export function MetricTiles({ app, metrics, to }: { app: App; metrics: MetricsResult | null; to: string }) {
  const s = metrics?.series
  const cpu = s ? last(s.cpu) : null
  const mem = s ? last(s.memory) : null
  const req = s ? sum(s.requests) : null
  const err = s ? sum(s.errors5xx) : null
  const tile = (label: string, value: string, detail: string, pts: MetricPoint[] | undefined, tone?: 'bad') => (
    <Link to={to} className="mtile">
      <span className="mtile__l">{label}</span>
      <span className={`mtile__n${tone ? ` is-${tone}` : ''}`}>{value}</span>
      <span className="mtile__d">{detail}</span>
      <span className="mtile__spark">
        {!pts || pts.length === 0 ? <span className="mtile__nodata">no data yet</span> : label === 'Requests' ? <BarChart points={pts} compact height={26} /> : <LineChart points={pts} compact height={26} max={100} />}
      </span>
    </Link>
  )
  return (
    <div className="mtiles" aria-label="Last hour">
      {tile('CPU', cpu === null ? '—' : `${pct(cpu)}%`, `of ${cpuLabel[app.cpu] ?? app.cpu} · last hour`, s?.cpu)}
      {tile('Memory', mem === null ? '—' : `${Math.round((mem / 100) * app.memoryMb)} MB`, `of ${app.memoryMb} MB · last hour`, s?.memory)}
      {tile('Requests', req === null ? '—' : req.toLocaleString('en'), err ? `${err.toLocaleString('en')} × 5xx · last hour` : 'no 5xx · last hour', s?.requests, err ? 'bad' : undefined)}
    </div>
  )
}
