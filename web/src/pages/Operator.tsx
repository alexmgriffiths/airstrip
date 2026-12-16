import { Outlet } from 'react-router-dom'
import { api, failure } from '../api/client'
import { SharedDatabase } from '../components/admin/SharedDatabase'
import { ActivityCard } from '../components/operator/ActivityCard'
import { PeopleTable } from '../components/operator/PeopleTable'
import { WorkspacesTable } from '../components/operator/WorkspacesTable'
import { useSession } from '../components/Session'
import { useProduct } from '../lib/product'
import { usePoll } from '../lib/usePoll'
import { Tabs } from '../ui/Tabs/Tabs'
import { useToast } from '../ui/Toast/Toast'
import { NotFound } from './NotFound'

/** The platform team's page: every workspace, every person, and the platform-wide cards. Operators only; everyone else sees Not found. */
export function Operator() {
  const { me } = useSession()
  const product = useProduct()
  if (!me.operator) return <NotFound />
  return (
    <>
      <Tabs
        bleed
        ariaLabel="Operator sections"
        items={[
          { to: '/operator', label: 'Workspaces', end: true },
          { to: '/operator/people', label: 'People' },
          { to: '/operator/database', label: 'Database' },
          { to: '/operator/activity', label: 'Activity' },
        ]}
      />
      <div className="page">
        <div className="page-head">
          <div>
            <h1>Operator console</h1>
            <p className="small">{product.name} across every workspace. Everything here is platform-wide.</p>
          </div>
        </div>
        <div className="stack stack--lg">
          <Outlet />
        </div>
      </div>
    </>
  )
}

export function OperatorWorkspaces() {
  const toast = useToast()
  const list = usePoll(api.operatorWorkspaces)
  return (
    <WorkspacesTable
      workspaces={list.data}
      loading={list.loading}
      error={list.error}
      onExempt={async (w, exempt) => {
        try {
          await api.setWorkspaceBillingExempt(w.id, exempt)
          toast.notify(exempt ? `${w.name} is exempt from billing.` : `${w.name} is billed again.`)
          await list.reload()
        } catch (e) {
          toast.fail(failure(e, 'Could not change that.'))
        }
      }}
    />
  )
}

export const OperatorPeople = () => <PeopleTable />
export const OperatorDatabase = () => <SharedDatabase />
export const OperatorActivity = () => <ActivityCard title="All activity" description="Everything anyone did in any workspace, newest first." load={api.operatorAudit} />
