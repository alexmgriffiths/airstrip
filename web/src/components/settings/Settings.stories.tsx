import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { SideIndex } from '../../ui/SideIndex/SideIndex'
import { AddOnsSection, BuildSection, DangerSection, GeneralSection, NotificationsSection, SignInSection, SizeSection, VariablesSection } from './Sections'
import { DomainsSection } from './DomainsSection'
import { SettingsCard } from './SettingsCard'
import { TierControl } from './TierControl'

const wait = () => new Promise<void>((r) => setTimeout(r, 700))

const meta = {
  title: 'Settings/Sections',
  component: SettingsCard,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof SettingsCard>

export default meta
type Story = StoryObj<typeof meta>

export const General: Story = { args: { id: 'x', title: '' }, render: () => <GeneralSection app={fx.echo} onSave={wait} /> }
export const Build: Story = { args: { id: 'x', title: '' }, render: () => <BuildSection app={fx.echo} onSave={wait} /> }
export const BuildStatic: Story = { args: { id: 'x', title: '' }, render: () => <BuildSection app={fx.hello} onSave={wait} /> }
export const SignIn: Story = { args: { id: 'x', title: '' }, render: () => <SignInSection app={fx.echo} gating workspaceAdmin onSave={wait} /> }
export const SignInUnavailable: Story = { args: { id: 'x', title: '' }, render: () => <SignInSection app={fx.hello} gating={false} workspaceAdmin onSave={wait} /> }
export const Size: Story = { args: { id: 'x', title: '' }, render: () => <SizeSection app={fx.echo} onSave={wait} /> }
/** Every control at its Standard ceiling, so each one says what Reliable would allow. */
export const SizeAtCeiling: Story = { args: { id: 'x', title: '' }, render: () => <SizeSection app={fx.echoAtCeiling} onSave={wait} /> }
/** On Reliable the ceilings are the high ones, and there is nothing left to offer. */
export const SizeReliable: Story = { args: { id: 'x', title: '' }, render: () => <SizeSection app={{ ...fx.echoReliable, cpu: 1024, memoryMb: 2048, replicas: 2 }} onSave={wait} /> }
export const Variables: Story = { args: { id: 'x', title: '' }, render: () => <VariablesSection vars={fx.envVars} onSave={wait} onRemove={wait} /> }
export const VariablesEmpty: Story = { args: { id: 'x', title: '' }, render: () => <VariablesSection vars={[]} onSave={wait} onRemove={wait} /> }
export const AddOns: Story = { args: { id: 'x', title: '' }, render: () => <AddOnsSection app={fx.echo} onProvisionDatabase={wait} onCache={wait} onStorage={wait} /> }
/** The database facts read the tier's ceilings, and say what Reliable raises them to. */
export const AddOnsOnReliable: Story = { args: { id: 'x', title: '' }, render: () => <AddOnsSection app={fx.echoReliable} onProvisionDatabase={wait} onCache={wait} onStorage={wait} /> }
export const AddOnsNoDatabase: Story = { args: { id: 'x', title: '' }, render: () => <AddOnsSection app={fx.hello} onProvisionDatabase={wait} onCache={wait} onStorage={wait} /> }
export const AddOnsRedis: Story = {
  args: { id: 'x', title: '' },
  render: () => <AddOnsSection app={{ ...fx.echo, hasCache: true }} onProvisionDatabase={wait} onCache={wait} onFlushCache={wait} onStorage={wait} />,
}
export const AddOnsAllAttached: Story = {
  args: { id: 'x', title: '' },
  render: () => (
    <AddOnsSection
      app={{ ...fx.echo, hasCache: true, hasStorage: true, storageRetentionDays: 0, storageBucket: fx.storageBucket }}
      onProvisionDatabase={wait}
      onCache={wait}
      onFlushCache={wait}
      onStorage={wait}
    />
  ),
}
export const Notifications: Story = { args: { id: 'x', title: '' }, render: () => <NotificationsSection app={fx.echo} configured onChange={wait} /> }
export const Danger: Story = { args: { id: 'x', title: '' }, render: () => <DangerSection app={fx.echo} onDelete={wait} /> }

const index = [
  { id: 'general', label: 'General' },
  { id: 'build', label: 'Build and run' },
  { id: 'signin', label: 'Sign-in' },
  { id: 'size', label: 'Size and scale' },
  { id: 'variables', label: 'Variables' },
  { id: 'addons', label: 'Add-ons' },
  { id: 'danger', label: 'Delete', tone: 'danger' as const },
]

export const WholePage: Story = {
  args: { id: 'x', title: '' },
  render: () => (
    <div className="settings">
      <SideIndex items={index} />
      <div className="settings__sections">
        <GeneralSection app={fx.echo} onSave={wait} />
        <BuildSection app={fx.echo} onSave={wait} />
        <SignInSection app={fx.echo} gating workspaceAdmin onSave={wait} />
        <SizeSection app={fx.echo} onSave={wait} />
        <VariablesSection vars={fx.envVars} onSave={wait} onRemove={wait} />
        <AddOnsSection app={fx.echo} onProvisionDatabase={wait} onCache={wait} onStorage={wait} />
        <DangerSection app={fx.echo} onDelete={wait} />
      </div>
    </div>
  ),
}

export const Domains: Story = { args: { id: 'x', title: '' }, render: () => <DomainsSection slug={fx.echo.slug} baseDomain={fx.meta.baseDomain} domains={fx.domains} onAdd={wait} onRemove={wait} /> }
export const DomainsEmpty: Story = { args: { id: 'x', title: '' }, render: () => <DomainsSection slug={fx.echo.slug} baseDomain={fx.meta.baseDomain} domains={[]} onAdd={wait} onRemove={wait} /> }
export const Tier: Story = { args: { id: 'x', title: '' }, render: () => <TierControl value="standard" onChange={() => {}} /> }
