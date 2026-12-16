import type { OperatorWorkspace } from '../../api/types'
import { dateTime, relativeTime } from '../../lib/time'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Switch } from '../../ui/Form/Switch'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'

/** Every workspace on the platform, with the billing exemption switch. */
export function WorkspacesTable({ workspaces, loading, error, onExempt }: { workspaces: OperatorWorkspace[] | null; loading?: boolean; error?: string | null; onExempt: (w: OperatorWorkspace, exempt: boolean) => Promise<void> }) {
  return (
    <Card>
      <CardHeader title="Workspaces" description="Everyone's workspaces. An exempt workspace is never charged and never capped; use it for the team's own apps and for trials." />
      {error && (
        <CardBody>
          <ErrorNote>{error}</ErrorNote>
        </CardBody>
      )}
      {loading && !workspaces && (
        <CardBody>
          <SkeletonTable rows={3} cols={6} />
        </CardBody>
      )}
      {workspaces && (
        <Table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Slug</th>
              <th>Members</th>
              <th>Apps</th>
              <th>Created</th>
              <th>Billing</th>
            </tr>
          </thead>
          <tbody>
            {workspaces.map((w) => (
              <tr key={w.id}>
                <td className="is-key">{w.name}</td>
                <td className="mono">{w.slug}</td>
                <td>{w.members}</td>
                <td>{w.apps}</td>
                <td className="small muted" title={dateTime(w.createdAt)}>
                  {relativeTime(w.createdAt)}
                </td>
                <td>
                  <Switch checked={w.billingExempt} label={w.billingExempt ? 'Exempt from billing' : 'Billed'} onChange={(v) => void onExempt(w, v)} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  )
}
