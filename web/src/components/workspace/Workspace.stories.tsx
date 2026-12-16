import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../../fixtures'
import { Button } from '../../ui/Button/Button'
import { BillingCard } from './BillingCard'
import { DeleteWorkspaceCard } from './DeleteWorkspaceCard'
import { GeneralCard } from './GeneralCard'
import { GitHubCard } from './GitHubCard'
import { InviteDrawer, MembersCard, PendingInvitesCard } from './MembersCard'
import { SecurityCard } from './SecurityCard'

const wait = () => new Promise<void>((r) => setTimeout(r, 500))
const invite = () => new Promise<(typeof fx.invites)[number]>((r) => setTimeout(() => r(fx.invites[0]), 500))

const meta = {
  title: 'Screens/Workspace settings',
  component: GeneralCard,
  parameters: { layout: 'padded' },
  args: { workspace: fx.acme, baseDomain: fx.meta.baseDomain, canEdit: true, onRename: wait },
} satisfies Meta<typeof GeneralCard>

export default meta
type Story = StoryObj<typeof meta>

export const General: Story = {}
export const GeneralReadOnly: Story = { args: { canEdit: false } }
/** The defaults: warn about vulnerabilities, block on secrets. */
export const Security: Story = { render: () => <SecurityCard workspace={fx.acme} canEdit onSave={wait} /> }
/** A workspace that blocks on both. */
export const SecurityStrict: Story = { render: () => <SecurityCard workspace={{ ...fx.acme, scanVulnerabilities: 'block' }} canEdit onSave={wait} /> }
/** What a member sees: the settings, read only. */
export const SecurityAsMember: Story = { render: () => <SecurityCard workspace={{ ...fx.acme, role: 'member' }} canEdit={false} onSave={wait} /> }
export const Members: Story = { render: () => <MembersCard members={fx.members} meId="u1" myRole="owner" onRole={wait} onRemove={wait} onInvite={() => {}} /> }
export const MembersAsAdmin: Story = { render: () => <MembersCard members={fx.members} meId="u2" myRole="admin" onRole={wait} onRemove={wait} onInvite={() => {}} /> }
export const MembersAsMember: Story = { render: () => <MembersCard members={fx.members} meId="u3" myRole="member" onRole={wait} onRemove={wait} onInvite={() => {}} /> }
function InviteDemo() {
  const [open, setOpen] = useState(true)
  return (
    <>
      <Button onClick={() => setOpen(true)}>Invite</Button>
      <InviteDrawer open={open} onClose={() => setOpen(false)} myRole="owner" onCreate={invite} />
    </>
  )
}
export const Invite: Story = { render: () => <InviteDemo /> }
export const PendingInvites: Story = { render: () => <PendingInvitesCard invites={fx.invites} onRevoke={wait} /> }
export const PendingInvitesEmpty: Story = { render: () => <PendingInvitesCard invites={[]} onRevoke={wait} /> }
export const GitHub: Story = { render: () => <GitHubCard status={fx.githubStatus} canEdit onDetach={wait} onRefresh={() => {}} /> }
export const GitHubNotInstalled: Story = { render: () => <GitHubCard status={fx.githubNone} canEdit onDetach={wait} /> }
/** Someone installed the App on GitHub without starting here: one press takes it. */
export const GitHubClaimable: Story = { render: () => <GitHubCard status={fx.githubClaimable} canEdit onClaim={wait} onDetach={wait} onRefresh={() => {}} /> }
/** Nothing installed here yet, but one waiting to be claimed. */
export const GitHubOnlyClaimable: Story = { render: () => <GitHubCard status={fx.githubOnlyClaimable} canEdit onClaim={wait} onDetach={wait} /> }
export const Billing: Story = { render: () => <BillingCard billing={fx.billing} canEdit setupIntent={() => Promise.resolve({ clientSecret: 'seti_mock' })} onPaymentMethod={wait} onCap={wait} /> }
export const BillingNoCard: Story = { render: () => <BillingCard billing={fx.billingNoCard} canEdit setupIntent={() => Promise.resolve({ clientSecret: 'seti_mock' })} onPaymentMethod={wait} onCap={wait} /> }
export const BillingCapped: Story = { render: () => <BillingCard billing={fx.billingCapped} canEdit setupIntent={() => Promise.resolve({ clientSecret: 'seti_mock' })} onPaymentMethod={wait} onCap={wait} /> }
export const BillingNotConfigured: Story = { render: () => <BillingCard billing={fx.billingUnconfigured} canEdit setupIntent={() => Promise.resolve({ clientSecret: '' })} onPaymentMethod={wait} onCap={wait} /> }
/** Really deletes: the workspace name has to be typed first. */
export const Delete: Story = { render: () => <DeleteWorkspaceCard workspace={fx.acme} appCount={0} onDelete={wait} /> }
export const DeleteWithApps: Story = { render: () => <DeleteWorkspaceCard workspace={fx.acme} appCount={3} onDelete={wait} /> }
/** What a 409 looks like: the control plane's own words, in the card. */
export const DeleteRefused: Story = {
  render: () => <DeleteWorkspaceCard workspace={fx.acme} appCount={3} error="Acme still has 3 apps. Delete them first." onDelete={wait} />,
}
/** The last owner leaving: the workspace passes to the longest-standing admin. */
export const MembersLastOwnerLeaving: Story = { render: () => <MembersCard members={fx.members} meId="u1" myRole="owner" onRole={wait} onRemove={wait} onInvite={() => {}} /> }
/** Nobody to hand it to: no admins, so the last owner cannot leave yet. */
export const MembersLastOwnerAlone: Story = {
  render: () => <MembersCard members={[fx.members[0], { ...fx.members[1], role: 'member' }]} meId="u1" myRole="owner" onRole={wait} onRemove={wait} onInvite={() => {}} />,
}
