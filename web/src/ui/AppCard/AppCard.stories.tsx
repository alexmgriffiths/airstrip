import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { AppCard } from './AppCard'

const meta = {
  title: 'Apps/AppCard',
  component: AppCard,
  parameters: { layout: 'padded' },
  args: { app: fx.echo },
} satisfies Meta<typeof AppCard>

export default meta
type Story = StoryObj<typeof meta>

export const Live: Story = {}
export const Building: Story = { args: { app: fx.echoBuilding } }
export const Failed: Story = { args: { app: fx.echoFailed } }
export const Paused: Story = { args: { app: fx.echoPaused } }
export const NotDeployed: Story = { args: { app: { ...fx.hello, latestDeployment: null } } }
export const AdminSeesOwner: Story = { args: { app: fx.hello, showOwner: true } }
export const JobApp: Story = { args: { app: fx.salesSync } }

export const Grid: Story = {
  render: () => (
    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))', gap: 16 }}>
      <AppCard app={fx.echoBuilding} />
      <AppCard app={fx.hello} />
      <AppCard app={fx.echoPaused} />
      <AppCard app={{ ...fx.echo, name: 'sandbox-invoices', url: 'https://sandbox-invoices.sandbox.fufild.com', framework: 'vite', requireAuth: false, latestDeployment: fx.rolloutFailedDeployment }} />
    </div>
  ),
}
