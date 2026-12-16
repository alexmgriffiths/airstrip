import type { AuditEvent } from '../../api/types'
import { usePoll } from '../../lib/usePoll'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { AuditList } from '../AuditList'

/** The audit log for one scope: the workspace, or (for operators) everything. */
export function ActivityCard({ title, description, load }: { title: string; description: string; load: (limit: number) => Promise<AuditEvent[]> }) {
  const audit = usePoll(() => load(200), { intervalMs: 15_000, active: true, deps: [load] })
  return (
    <Card>
      <CardHeader title={title} description={description} />
      <CardBody>
        {audit.error && <ErrorNote>{audit.error}</ErrorNote>}
        {audit.loading && !audit.data && <SkeletonTable rows={6} cols={2} />}
        {audit.data && audit.data.length === 0 && <p className="dim small">Nothing yet.</p>}
        {audit.data && audit.data.length > 0 && <AuditList events={audit.data} />}
      </CardBody>
    </Card>
  )
}
