import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { Tabs } from '../ui/Tabs/Tabs'
import { TopBar } from '../ui/TopBar/TopBar'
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
export const JobApp: Story = { args: { app: fx.salesSync, lastRun: fx.salesSyncRuns[1], onRunNow: () => {}, onSaveSchedule: async () => {} } }
export const JobAppPaused: Story = { args: { app: { ...fx.salesSync, job: { ...fx.salesSync.job!, enabled: false } }, lastRun: null, onRunNow: () => {}, onSaveSchedule: async () => {} } }
export const Paused: Story = { args: { app: fx.echoPaused } }
export const Throttled: Story = { args: { app: fx.echoThrottled } }
export const Suspended: Story = { args: { app: fx.echoSuspended } }
export const NotDeployed: Story = { args: { app: { ...fx.echo, latestDeployment: null } } }
export const Deleting: Story = { args: { app: { ...fx.echo, status: 'deleting' } } }

export const FullChrome: Story = {
  args: { app: fx.echoBuilding },
  render: (args) => (
    <>
      <TopBar crumbs={[{ label: args.app.name }]} stage="sandbox" user={fx.admin} onSignOut={() => {}} />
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
