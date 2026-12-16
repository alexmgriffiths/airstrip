import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { WorkspaceMenu } from './WorkspaceMenu'

const wait = () => new Promise<void>((r) => setTimeout(r, 600))

const meta = {
  title: 'Navigation/WorkspaceMenu',
  component: WorkspaceMenu,
  args: { current: fx.acme, workspaces: fx.workspaces, onSwitch: () => {}, onCreate: wait },
  render: (args) => (
    <div style={{ height: 320, padding: 8 }}>
      <WorkspaceMenu {...args} />
    </div>
  ),
} satisfies Meta<typeof WorkspaceMenu>

export default meta
type Story = StoryObj<typeof meta>

export const Closed: Story = {}
export const OneWorkspace: Story = { args: { workspaces: [fx.acme] } }
export const CreateFails: Story = { args: { onCreate: () => Promise.reject(new Error('You already have a workspace with that name.')) } }
