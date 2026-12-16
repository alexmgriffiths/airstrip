import { useState } from 'react'
import { api } from '../../api/client'
import type { EgressResult, MetricRangeName } from '../../api/types'
import { bytes, count } from '../../lib/format'
import { useProduct } from '../../lib/product'
import { relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { EmptyState, ErrorNote, Notice } from '../../ui/Feedback/Feedback'
import { SegmentedControl } from '../../ui/SegmentedControl/SegmentedControl'
import { SkeletonChart } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import { useSession } from '../../components/Session'
import { useApp } from '../AppDetail'

const RANGES: { value: MetricRangeName; label: string }[] = [
  { value: '1h', label: '1h' },
  { value: '6h', label: '6h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
]

/**
 * What the app's tasks talked to: every name they looked up and every
 * endpoint outside the VPC they connected to, from the DNS query and flow
 * logs. Reads are slow (two log queries), so this refreshes on demand and
 * every five minutes, not every ten seconds. Operators only: this is
 * moderation evidence, and the people deploying apps do not get to see it.
 */
export function Egress() {
  const { app } = useApp()
  const { me } = useSession()
  const operator = me.operator
  const { name: productName } = useProduct()
  const [range, setRange] = useState<MetricRangeName>('24h')
  // Non-operators never even issue the request; the API would refuse it anyway.
  const e = usePoll<EgressResult | null>(() => (operator ? api.egress(app.name, range) : Promise.resolve(null)), { intervalMs: 300_000, active: operator, deps: [app.name, range, operator] })
  if (!operator) return <Notice tone="warn">Egress logs are visible to the {productName} team only.</Notice>
  if (app.runtime === 'static') return <Notice tone="info">This app is static files on a CDN. It runs no server, so it makes no outbound connections and there is nothing to show here.</Notice>
  return (
    <div className="stack stack--lg">
      <div className="row row--between row--wrap">
        <SegmentedControl ariaLabel="Time range" value={range} onChange={setRange} options={RANGES} />
        <div className="row">
          <span className="small dim">{e.refreshing ? 'Querying the logs…' : e.data ? `Task addresses in this window: ${e.data.taskIps.length || 'none'}` : ''}</span>
          <Button variant="ghost" size="sm" onClick={() => void e.reload()} disabled={e.refreshing}>
            Refresh
          </Button>
        </div>
      </div>
      {e.error && <ErrorNote>{e.error}</ErrorNote>}
      {e.loading && !e.data && (
        <div className="stack stack--lg">
          {['Hostnames', 'Connections'].map((t) => (
            <Card key={t}>
              <CardHeader title={t} />
              <CardBody>
                <SkeletonChart />
              </CardBody>
            </Card>
          ))}
        </div>
      )}
      {e.data && (
        <div className={e.refreshing ? 'is-stale' : undefined}>
          <EgressReport report={e.data} />
        </div>
      )}
    </div>
  )
}

/** The two tables, pure so a story can feed them. */
export function EgressReport({ report }: { report: EgressResult }) {
  if (!report.enabled) {
    return (
      <Notice tone="warn">
        Egress logging is not deployed on this control plane yet. The network stack has to publish the DNS query and flow log groups before this tab can read them.
      </Notice>
    )
  }
  const empty = report.hosts.length === 0 && report.connections.length === 0
  return (
    <div className="stack stack--lg">
      <Notice tone="info">
        From the DNS query log and the VPC flow log for this app's tasks. Hostnames and endpoints are visible; paths inside HTTPS requests are not, since they are encrypted end to end. Traffic
        inside the VPC (the database, the load balancer) is left out.
      </Notice>
      {empty && (
        <EmptyState title="Nothing recorded in this window" body="Either the app made no outbound calls, or its tasks were not running. Logs appear a few minutes after the traffic." />
      )}
      {report.hosts.length > 0 && (
        <Card>
          <CardHeader title="Hostnames looked up" description="Every DNS name the tasks resolved, most looked-up first." />
          <Table>
            <thead>
              <tr>
                <th>Host</th>
                <th className="num">Lookups</th>
                <th className="num">Failed</th>
                <th>Resolved to</th>
                <th>Last seen</th>
              </tr>
            </thead>
            <tbody>
              {report.hosts.map((h) => (
                <tr key={h.name}>
                  <td className="mono is-key">{h.name}</td>
                  <td className="num">{count(h.queries)}</td>
                  <td className="num">{h.failed > 0 ? <Chip tone="warn">{count(h.failed)}</Chip> : <span className="dim">0</span>}</td>
                  <td className="mono small dim">{h.addresses.length ? h.addresses.join(', ') : '—'}</td>
                  <td className="small dim">{relativeTime(h.lastSeen)}</td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
      {report.connections.length > 0 && (
        <Card>
          <CardHeader title="Connections outside the VPC" description="Accepted outbound flows by destination, most data first. The host is filled in when the address matches a lookup in the same window." />
          <Table>
            <thead>
              <tr>
                <th>Destination</th>
                <th>Host</th>
                <th>Port</th>
                <th className="num">Data sent</th>
                <th className="num">Flows</th>
                <th>Last seen</th>
              </tr>
            </thead>
            <tbody>
              {report.connections.map((c) => (
                <tr key={`${c.address}:${c.port}:${c.protocol}`}>
                  <td className="mono is-key">{c.address}</td>
                  <td className="mono small">{c.host || <Chip tone="warn">no lookup seen</Chip>}</td>
                  <td className="mono small dim">
                    {c.port}/{c.protocol}
                  </td>
                  <td className="num">{bytes(c.bytes)}</td>
                  <td className="num">{count(c.flows)}</td>
                  <td className="small dim">{relativeTime(c.lastSeen)}</td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
    </div>
  )
}
