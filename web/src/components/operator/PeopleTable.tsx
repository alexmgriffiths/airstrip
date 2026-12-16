import { api, failure } from '../../api/client'
import type { OperatorUser } from '../../api/types'
import { useProduct } from '../../lib/product'
import { dateTime, relativeTime } from '../../lib/time'
import { usePoll } from '../../lib/usePoll'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Switch } from '../../ui/Form/Switch'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import { useToast } from '../../ui/Toast/Toast'
import { useSession } from '../Session'

/** Everyone who has signed in, with the operator switch. Operators see every workspace and the platform cards here. */
export function PeopleTable() {
  const product = useProduct()
  const { me } = useSession()
  const toast = useToast()
  const users = usePoll(api.operatorUsers)

  async function setOperator(u: OperatorUser, on: boolean) {
    try {
      await api.setOperator(u.id, on)
      toast.notify(on ? `${u.login} is now an operator.` : `${u.login} is no longer an operator.`)
      await users.reload()
    } catch (e) {
      toast.fail(failure(e, 'Could not change that.'))
    }
  }

  return (
    <Card>
      <CardHeader title="People" description={`Everyone who has signed in to ${product.name}. Operators are the ${product.name} team: they see every workspace, allow vulnerabilities, and manage the database server.`} />
      {users.error && (
        <CardBody>
          <ErrorNote>{users.error}</ErrorNote>
        </CardBody>
      )}
      {users.loading && !users.data && (
        <CardBody>
          <SkeletonTable rows={3} cols={4} />
        </CardBody>
      )}
      {users.data && (
        <Table>
          <thead>
            <tr>
              <th>GitHub</th>
              <th>Name</th>
              <th>Last seen</th>
              <th>Operator</th>
            </tr>
          </thead>
          <tbody>
            {users.data.map((u) => (
              <tr key={u.id}>
                <td className="mono" title={u.email}>
                  {u.login}
                </td>
                <td>{u.name || <span className="dim">-</span>}</td>
                <td className="small muted" title={dateTime(u.lastSeen)}>
                  {relativeTime(u.lastSeen)}
                </td>
                <td>
                  <Switch
                    checked={u.operator}
                    disabled={u.id === me.id}
                    label={u.id === me.id ? 'You' : u.operator ? 'Operator' : 'Not an operator'}
                    onChange={(v) => void setOperator(u, v)}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  )
}
