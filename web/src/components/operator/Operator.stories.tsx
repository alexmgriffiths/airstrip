import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { WorkspacesTable } from './WorkspacesTable'

const wait = () => new Promise<void>((r) => setTimeout(r, 400))

const meta = {
  title: 'Screens/Operator console',
  component: WorkspacesTable,
  parameters: { layout: 'padded' },
  args: { workspaces: fx.operatorWorkspaces, onExempt: wait },
} satisfies Meta<typeof WorkspacesTable>

export default meta
type Story = StoryObj<typeof meta>

export const Workspaces: Story = {}
export const WorkspacesLoading: Story = { args: { workspaces: null, loading: true } }
export const WorkspacesError: Story = { args: { workspaces: null, error: 'Operators only.' } }
