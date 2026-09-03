import { useState } from 'react'
import { api } from '../../api/client'
import type { MetricRangeName, MetricsResult } from '../../api/types'
import { pct } from '../../lib/format'
import { usePoll } from '../../lib/usePoll'
import { BarChart } from '../../ui/BarChart/BarChart'
import { LineChart } from '../../ui/LineChart/LineChart'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonChart } from '../../ui/Skeleton/Skeleton'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import { useApp } from '../AppDetail'

const RANGES: { value: MetricRangeName; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '6h', label: '6h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
]

export function Metrics() {
  const { app } = useApp()
  const [range, setRange] = useState<MetricRangeName>('6h')
  const m = usePoll(() => api.metrics(app.name, range), { intervalMs: 60_000, active: true, deps: [app.name, range] })
  return (
    <div className="stack stack--lg">
      <div className="row row--between row--wrap">
        <SegmentedControl ariaLabel="Time range" value={range} onChange={setRange} options={RANGES} />
        <span className="small dim">{m.data ? `${m.data.periodSeconds / 60}-minute buckets · refreshes every minute` : ''}</span>
      </div>
      {m.error && <ErrorNote>{m.error}</ErrorNote>}
      {m.loading && !m.data && (
        <div className="stack stack--lg">
          {['CPU', 'Memory', 'Requests'].map((t) => (
            <Card key={t}>
              <CardHeader title={t} />
              <CardBody>
                <SkeletonChart />
              </CardBody>
            </Card>
          ))}
        </div>
      )}
      {m.data && (
        <div className={m.refreshing ? 'is-stale' : undefined}>
          <MetricsCharts metrics={m.data} cpu={app.cpu} memoryMb={app.memoryMb} />
        </div>
      )}
    </div>
  )
}

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }
const stats = (pts: { v: number }[]) => (pts.length ? { avg: pts.reduce((a, p) => a + p.v, 0) / pts.length, max: Math.max(...pts.map((p) => p.v)), sum: pts.reduce((a, p) => a + p.v, 0) } : null)

/** The three charts, pure so a story can feed them. */
export function MetricsCharts({ metrics, cpu, memoryMb }: { metrics: MetricsResult; cpu: number; memoryMb: number }) {
  const s = metrics.series
  const c = stats(s.cpu)
  const mem = stats(s.memory)
  const r = stats(s.requests)
  const e = stats(s.errors5xx)
  const empty = !s.cpu.length && !s.requests.length
  return (
    <div className="stack stack--lg">
      {empty && <ErrorNote>No data points in this window. Metrics appear a few minutes after the first deployment goes live.</ErrorNote>}
      <Card>
        <CardHeader title="CPU" description={`Percent of ${cpuLabel[cpu] ?? cpu}, averaged per bucket.`} actions={c && <span className="small dim">avg {pct(c.avg)}% · max {pct(c.max)}%</span>} />
        <CardBody>
          <LineChart points={s.cpu} markers={metrics.deployments} max={100} unit="%" format={pct} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader title="Memory" description={`Percent of ${memoryMb} MB, averaged per bucket.`} actions={mem && <span className="small dim">avg {Math.round((mem.avg / 100) * memoryMb)} MB · max {Math.round((mem.max / 100) * memoryMb)} MB</span>} />
        <CardBody>
          <LineChart points={s.memory} markers={metrics.deployments} max={100} unit="%" format={pct} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader title="Requests" description="Requests reaching the app per bucket, with 5xx responses stacked in red." actions={r && <span className="small dim">{Math.round(r.sum).toLocaleString('en')} requests · {Math.round(e?.sum ?? 0).toLocaleString('en')} × 5xx</span>} />
        <CardBody>
          <BarChart points={s.requests} errors={s.errors5xx} markers={metrics.deployments} />
        </CardBody>
      </Card>
    </div>
  )
}
