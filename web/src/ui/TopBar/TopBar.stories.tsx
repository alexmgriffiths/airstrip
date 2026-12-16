import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { Tabs } from '../Tabs/Tabs'
import { TopBar } from './TopBar'

const meta = {
  title: 'Navigation/TopBar',
  component: TopBar,
  parameters: { layout: 'fullscreen' },
  args: { crumbs: [{ label: 'echo' }], stage: 'sandbox', user: fx.admin, workspaces: fx.workspaces, onSignOut: () => {}, onSwitchWorkspace: () => {}, onCreateWorkspace: () => Promise.resolve() },
} satisfies Meta<typeof TopBar>

export default meta
type Story = StoryObj<typeof meta>

export const InApp: Story = {}
export const Home: Story = { args: { crumbs: [] } }
export const Member: Story = { args: { user: fx.member, crumbs: [{ label: 'New app' }] } }
export const DeepCrumb: Story = { args: { crumbs: [{ label: 'echo', to: '/apps/echo' }, { label: 'Settings' }] } }
export const OperatorConsole: Story = { args: { crumbs: [{ label: 'Operator console' }], operatorMode: true } }

export const WithTabs: Story = {
  render: (args) => (
    <>
      <TopBar {...args} />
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
  parameters: { router: { path: '/apps/echo/deployments' } },
}
