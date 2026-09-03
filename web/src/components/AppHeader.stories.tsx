import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { Tabs } from '../ui/Tabs/Tabs'
import { SandboxBanner, TopBar } from '../ui/TopBar/TopBar'
import { AppHeader } from './AppHeader'

const meta = {
  title: 'Apps/AppHeader',
  component: AppHeader,
  parameters: { layout: 'fullscreen' },
  args: { app: fx.echo, onDeploy: () => {} },
} satisfies Meta<typeof AppHeader>

export default meta
type Story = StoryObj<typeof meta>

export const Live: Story = {}
export const Building: Story = { args: { app: fx.echoBuilding } }
export const Deploying: Story = { args: { app: { ...fx.echo, latestDeployment: fx.deployingDeployment } } }
export const RolloutFailed: Story = { args: { app: fx.echoFailed } }
export const ScanFailed: Story = { args: { app: { ...fx.echo, latestDeployment: fx.scanFailedDeployment } } }
export const NotDeployed: Story = { args: { app: { ...fx.echo, latestDeployment: null } } }
export const Deleting: Story = { args: { app: { ...fx.echo, status: 'deleting' } } }

export const FullChrome: Story = {
  args: { app: fx.echoBuilding },
  render: (args) => (
    <>
      <TopBar crumbs={[{ label: args.app.name }]} stage="sandbox" user={fx.admin} onSignOut={() => {}} />
      <SandboxBanner />
      <AppHeader {...args} />
      <Tabs
        bleed
        ariaLabel="App sections"
        items={[
          { to: '/apps/echo', label: 'Overview', end: true },
          { to: '/apps/echo/deployments', label: 'Deployments' },
          { to: '/apps/echo/logs', label: 'Logs' },
          { to: '/apps/echo/settings', label: 'Settings' },
        ]}
      />
    </>
  ),
  parameters: { router: { path: '/apps/echo' } },
}
