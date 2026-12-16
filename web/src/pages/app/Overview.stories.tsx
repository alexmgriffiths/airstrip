import type { Meta, StoryObj } from '@storybook/react-vite'
import { AppHeader } from '../../components/AppHeader'
import * as fx from '../../fixtures'
import { Tabs } from '../../ui/Tabs/Tabs'
import { TopBar } from '../../ui/TopBar/TopBar'
import { OverviewBody } from './Overview'

const meta = {
  title: 'Screens/App overview',
  component: OverviewBody,
  parameters: { layout: 'fullscreen', router: { path: '/apps/echo' } },
  args: { app: fx.echo, audit: fx.audit.filter((e) => e.appName === 'echo') },
  render: (args) => (
    <>
      <TopBar crumbs={[{ label: args.app.name }]} stage="sandbox" user={fx.admin} onSignOut={() => {}} />
      <AppHeader app={args.app} onDeploy={() => {}} />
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
      <div className="page">
        <OverviewBody {...args} />
      </div>
    </>
  ),
} satisfies Meta<typeof OverviewBody>

export default meta
type Story = StoryObj<typeof meta>

export const Live: Story = {}
export const Building: Story = { args: { app: fx.echoBuilding } }
export const Failed: Story = { args: { app: fx.echoFailed } }
export const DatabaseCoolingDown: Story = { args: { app: fx.echoThrottled } }
export const DatabaseSuspended: Story = { args: { app: fx.echoSuspended } }
export const DatabaseReadOnly: Story = { args: { app: fx.echoReadOnly } }
export const Bare: Story = { args: { app: { ...fx.hello, latestDeployment: null }, audit: [] } }
export const JobApp: Story = { args: { app: fx.salesSync, audit: fx.audit.filter((e) => e.appName === 'echo').slice(0, 3), runs: fx.salesSyncRuns } }
