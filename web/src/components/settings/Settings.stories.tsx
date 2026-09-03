import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { SideIndex } from '../../ui/SideIndex/SideIndex'
import { AddOnsSection, BuildSection, DangerSection, GeneralSection, NotificationsSection, SignInSection, SizeSection, VariablesSection } from './Sections'
import { SettingsCard } from './SettingsCard'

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
export const SignIn: Story = { args: { id: 'x', title: '' }, render: () => <SignInSection app={fx.echo} gating isAdmin onSave={wait} /> }
export const SignInUnavailable: Story = { args: { id: 'x', title: '' }, render: () => <SignInSection app={fx.hello} gating={false} isAdmin={true} onSave={wait} /> }
export const Size: Story = { args: { id: 'x', title: '' }, render: () => <SizeSection app={fx.echo} onSave={wait} /> }
export const Variables: Story = { args: { id: 'x', title: '' }, render: () => <VariablesSection vars={fx.envVars} onSave={wait} onRemove={wait} /> }
export const VariablesEmpty: Story = { args: { id: 'x', title: '' }, render: () => <VariablesSection vars={[]} onSave={wait} onRemove={wait} /> }
export const AddOns: Story = { args: { id: 'x', title: '' }, render: () => <AddOnsSection app={fx.echo} onProvisionDatabase={wait} onCache={wait} onStorage={wait} /> }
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
        <SignInSection app={fx.echo} gating isAdmin onSave={wait} />
        <SizeSection app={fx.echo} onSave={wait} />
        <VariablesSection vars={fx.envVars} onSave={wait} onRemove={wait} />
        <AddOnsSection app={fx.echo} onProvisionDatabase={wait} onCache={wait} onStorage={wait} />
        <DangerSection app={fx.echo} onDelete={wait} />
      </div>
    </div>
  ),
}
