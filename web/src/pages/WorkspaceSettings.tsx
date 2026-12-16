import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, ApiError, failure } from '../api/client'
import type { WorkspaceMember, WorkspaceRole, WorkspaceScanSettings } from '../api/types'
import { useSession } from '../components/Session'
import { BillingCard } from '../components/workspace/BillingCard'
import { DeleteWorkspaceCard } from '../components/workspace/DeleteWorkspaceCard'
import { GeneralCard } from '../components/workspace/GeneralCard'
import { GitHubCard } from '../components/workspace/GitHubCard'
import { SecurityCard } from '../components/workspace/SecurityCard'
import { InviteDrawer, MembersCard, PendingInvitesCard } from '../components/workspace/MembersCard'
import { SlackCard } from '../components/workspace/SlackCard'
import { ActivityCard } from '../components/operator/ActivityCard'
import { useFlag } from '../lib/features'
import { usePoll } from '../lib/usePoll'
import { withSpan } from '../lib/telemetry'
import { SideIndex } from '../ui/SideIndex/SideIndex'
import { useToast } from '../ui/Toast/Toast'
import '../components/settings/Settings.css'

const indexAll = [
  { id: 'general', label: 'General' },
  { id: 'security', label: 'Security' },
  { id: 'members', label: 'Members' },
  { id: 'github', label: 'GitHub' },
  { id: 'notifications', label: 'Notifications' },
  { id: 'billing', label: 'Billing' },
  { id: 'activity', label: 'Activity' },
  { id: 'danger', label: 'Delete', tone: 'danger' as const },
]

/**
 * Sectioned settings for the workspace you are in, with a side index like an
 * app's Settings. Members see General, Members and Billing (read only); admins
 * get everything; only owners can delete.
 */
export function WorkspaceSettings() {
  const { me, meta, refresh } = useSession()
  const toast = useToast()
  const navigate = useNavigate()
  const { hash } = useLocation()
  const ws = me.workspace
  const admin = ws.role !== 'member'
  const invitesFlag = useFlag('workspace-invites')
  const index = indexAll.filter((i) => admin || ['general', 'security', 'members', 'billing'].includes(i.id))

  const members = usePoll(api.workspaceMembers, { deps: [ws.id] })
  const invites = usePoll(() => (admin && invitesFlag ? api.invites() : Promise.resolve([])), { deps: [ws.id, admin, invitesFlag] })
  const github = usePoll(api.workspaceGithub, { deps: [ws.id] })
  const billing = usePoll(api.billing, { deps: [ws.id] })
  const apps = usePoll(api.apps, { deps: [ws.id] })
  const [inviting, setInviting] = useState(false)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  useEffect(() => {
    if (!hash) return
    const el = document.getElementById(hash.slice(1))
    if (el) el.scrollIntoView({ block: 'start' })
  }, [hash, members.data])

  const fail = (e: unknown, fallback: string) => toast.fail(failure(e, fallback))

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1>Workspace settings</h1>
          <p className="small">{ws.name}: who is in it, where its code comes from, and how it is billed.</p>
        </div>
      </div>
      <div className="settings">
        <SideIndex items={index} />
        <div className="settings__sections">
          <GeneralCard
            workspace={ws}
            baseDomain={meta.baseDomain}
            canEdit={admin}
            onRename={async (name) => {
              try {
                await api.renameWorkspace(name)
                await refresh()
                toast.notify(`Renamed to ${name}.`)
              } catch (e) {
                fail(e, 'Could not rename the workspace.')
                throw e
              }
            }}
          />
          <SecurityCard
            workspace={ws}
            canEdit={admin}
            onSave={async (settings: WorkspaceScanSettings) => {
              try {
                await api.setWorkspaceScanPolicy(settings)
                await refresh()
                toast.notify('Scan policy saved. It applies from the next deployment.')
              } catch (e) {
                fail(e, 'Could not save the scan policy.')
                throw e
              }
            }}
          />
          <MembersCard
            members={members.data}
            loading={members.loading}
            error={members.error}
            meId={me.id}
            myRole={ws.role}
            onInvite={() => setInviting(true)}
            onRole={async (m: WorkspaceMember, role: WorkspaceRole) => {
              try {
                await api.setMemberRole(m.userId, role)
                toast.notify(`${m.login} is now ${role === 'admin' ? 'an' : 'a'} ${role}.`)
                await Promise.all([members.reload(), m.userId === me.id ? refresh() : Promise.resolve()])
              } catch (e) {
                fail(e, 'Could not change the role.')
              }
            }}
            onRemove={async (m: WorkspaceMember) => {
              try {
                await api.removeMember(m.userId)
                if (m.userId === me.id) {
                  toast.notify(`You left ${ws.name}.`)
                  await refresh()
                  navigate('/')
                } else {
                  toast.notify(`Removed ${m.login}.`)
                  await members.reload()
                }
              } catch (e) {
                fail(e, 'Could not remove them.')
              }
            }}
          />
          {admin && invitesFlag && (
            <PendingInvitesCard
              invites={invites.data}
              loading={invites.loading}
              error={invites.error}
              onRevoke={async (i) => {
                try {
                  await api.revokeInvite(i.id)
                  toast.notify(`Revoked the invite for ${i.email}.`)
                  await invites.reload()
                } catch (e) {
                  fail(e, 'Could not revoke it.')
                }
              }}
            />
          )}
          {admin && (
            <GitHubCard
              status={github.data}
              loading={github.loading}
              error={github.error}
              canEdit={admin}
              onRefresh={() => void github.reload()}
              onClaim={async (id) => {
                try {
                  await api.claimGithub(id)
                  toast.notify(`Installation added to ${ws.name}.`)
                  await github.reload()
                } catch (e) {
                  fail(e, 'Could not take that installation.')
                }
              }}
              onDetach={async (id) => {
                try {
                  await api.detachGithub(id)
                  toast.notify('Installation detached.')
                  await github.reload()
                } catch (e) {
                  if (e instanceof ApiError && e.status === 409 && Array.isArray(e.data.apps)) {
                    toast.fail(`${e.message} Apps still using it: ${(e.data.apps as string[]).join(', ')}.`)
                  } else fail(e, 'Could not detach it.')
                }
              }}
            />
          )}
          {admin && <SlackCard />}
          <BillingCard
            billing={billing.data}
            loading={billing.loading}
            error={billing.error}
            canEdit={ws.role === 'owner'}
            setupIntent={api.billingSetupIntent}
            onPaymentMethod={async (id) => {
              try {
                billing.setData(await api.billingPaymentMethod(id))
                toast.notify('Card saved.')
              } catch (e) {
                fail(e, 'Could not save the card.')
                throw e
              }
            }}
            onResume={async () => { try { billing.setData(await api.resumeBilling()) } catch (e) { fail(e, 'Could not change the billing state.') } }}
            onCancel={async () => { try { billing.setData(await api.cancelBilling()) } catch (e) { fail(e, 'Could not change the billing state.') } }}
            onOverages={async (enabled) => {
              try {
                billing.setData(await api.setBillingOverages(enabled))
                toast.notify(enabled ? 'Overages enabled.' : 'Overages disabled.')
              } catch(e) { fail(e, 'Could not change overages.') }
            }}
            onCap={async (cap) => {
              try {
                billing.setData(await api.setBillingCap(cap))
                toast.notify(`Cap set to $${cap} a month.`)
              } catch (e) {
                fail(e, 'Could not change the cap.')
              }
            }}
          />
          {admin && (
            <div id="activity">
              <ActivityCard title="Activity" description={`Everything anyone did in ${ws.name}, newest first.`} load={api.workspaceAudit} />
            </div>
          )}
          {admin && (
            <DeleteWorkspaceCard
              workspace={ws}
              appCount={apps.data ? apps.data.length : null}
              error={deleteError}
              onDelete={async () => {
                setDeleteError(null)
                try {
                  await api.deleteWorkspace()
                  toast.notify(`Deleted ${ws.name}.`)
                  await refresh()
                  navigate('/')
                } catch (e) {
                  if (e instanceof ApiError && e.status === 409) {
                    setDeleteError(e.message || `${ws.name} still has apps. Delete them first.`)
                  } else {
                    const f = failure(e, 'Could not delete the workspace.')
                    setDeleteError(f.text)
                    toast.fail(f)
                  }
                }
              }}
            />
          )}
        </div>
      </div>
      <InviteDrawer
        open={inviting && invitesFlag}
        onClose={() => setInviting(false)}
        myRole={ws.role}
        onCreate={async (email, role) => {
          const inv = await withSpan('invite', { 'invite.role': role }, () => api.createInvite(email, role))
          await invites.reload()
          return inv
        }}
      />
    </div>
  )
}
