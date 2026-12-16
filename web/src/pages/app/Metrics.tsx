import { useState } from 'react'
import { api } from '../../api/client'
import type { App, MetricRangeName, MetricsResult } from '../../api/types'
import { bytes as fmtBytes, pct } from '../../lib/format'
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
          {['Requests', 'Errors', 'Response time'].map((t) => (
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
          <MetricsCharts metrics={m.data} app={app} />
        </div>
      )}
    </div>
  )
}

const cpuLabel: Record<number, string> = { 256: '¼ vCPU', 512: '½ vCPU', 1024: '1 vCPU' }
const stats = (pts: { v: number }[] | undefined) => (pts && pts.length ? { avg: pts.reduce((a, p) => a + p.v, 0) / pts.length, max: Math.max(...pts.map((p) => p.v)), sum: pts.reduce((a, p) => a + p.v, 0) } : null)
const ms = (v: number) => (v >= 1000 ? `${(v / 1000).toFixed(1)} s` : `${Math.round(v)} ms`)

/**
 * The charts, pure so a story can feed them. Requests, Errors and Response
 * time on every app; then what the runtime owns: CPU and Memory for a
 * container, copies running at once for serverless, bandwidth and cache
 * hits for a static site.
 */
export function MetricsCharts({ metrics, app }: { metrics: MetricsResult; app: Pick<App, 'runtime' | 'cpu' | 'memoryMb'> }) {
  const s = metrics.series
  const r = stats(s.requests)
  const e = stats(s.errors5xx)
  const l = stats(s.latency)
  const empty = !s.requests?.length && !s.cpu?.length && !s.concurrency?.length
  const from = app.runtime === 'static' ? 'the edge' : app.runtime === 'serverless' ? 'the functions' : 'the load balancer'
  return (
    <div className="stack stack--lg">
      {empty && <ErrorNote>No data points in this window. Metrics appear a few minutes after the first deployment goes live.</ErrorNote>}
      <Card>
        <CardHeader title="Requests" description={`Requests reaching the app per bucket, from ${from}, with 5xx responses stacked in red.`} actions={r && <span className="small dim">{Math.round(r.sum).toLocaleString('en')} requests · {Math.round(e?.sum ?? 0).toLocaleString('en')} × 5xx</span>} />
        <CardBody>
          <BarChart points={s.requests} errors={s.errors5xx} markers={metrics.deployments} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader title="Response time" description="Average time to answer per bucket, in milliseconds." actions={l && <span className="small dim">avg {ms(l.avg)} · max {ms(l.max)}</span>} />
        <CardBody>
          <LineChart points={s.latency} markers={metrics.deployments} unit=" ms" format={(v) => String(Math.round(v))} />
        </CardBody>
      </Card>
      {app.runtime === 'container' && (
        <>
          <Card>
            <CardHeader title="CPU" description={`Percent of ${cpuLabel[app.cpu] ?? app.cpu}, averaged per bucket.`} actions={stats(s.cpu) && <span className="small dim">avg {pct(stats(s.cpu)!.avg)}% · max {pct(stats(s.cpu)!.max)}%</span>} />
            <CardBody>
              <LineChart points={s.cpu ?? []} markers={metrics.deployments} max={100} unit="%" format={pct} />
            </CardBody>
          </Card>
          <Card>
            <CardHeader title="Memory" description={`Percent of ${app.memoryMb} MB, averaged per bucket.`} actions={stats(s.memory) && <span className="small dim">avg {Math.round((stats(s.memory)!.avg / 100) * app.memoryMb)} MB · max {Math.round((stats(s.memory)!.max / 100) * app.memoryMb)} MB</span>} />
            <CardBody>
              <LineChart points={s.memory ?? []} markers={metrics.deployments} max={100} unit="%" format={pct} />
            </CardBody>
          </Card>
        </>
      )}
      {app.runtime === 'serverless' && (
        <Card>
          <CardHeader title="Running now" description="Copies of the app running at once, the most in each bucket. The Standard tier allows 10, Reliable 50." actions={stats(s.concurrency) && <span className="small dim">max {Math.round(stats(s.concurrency)!.max)}</span>} />
          <CardBody>
            <LineChart points={s.concurrency ?? []} markers={metrics.deployments} format={(v) => String(Math.round(v))} />
          </CardBody>
        </Card>
      )}
      {app.runtime === 'static' && (
        <>
          <Card>
            <CardHeader title="Bandwidth" description="Bytes served from the edge per bucket." actions={stats(s.bytes) && <span className="small dim">{fmtBytes(stats(s.bytes)!.sum)} in this window</span>} />
            <CardBody>
              <BarChart points={s.bytes ?? []} markers={metrics.deployments} />
            </CardBody>
          </Card>
          <Card>
            <CardHeader title="Served from cache" description="Requests the edge answered without reaching storage." actions={stats(s.cacheHits) && r && <span className="small dim">{r.sum ? pct((stats(s.cacheHits)!.sum / r.sum) * 100) : 0}% of requests</span>} />
            <CardBody>
              <BarChart points={s.cacheHits ?? []} markers={metrics.deployments} />
            </CardBody>
          </Card>
        </>
      )}
    </div>
  )
}
