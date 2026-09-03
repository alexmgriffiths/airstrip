import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { EgressReport } from './Egress'

const meta = {
  title: 'Egress/Egress tab',
  component: EgressReport,
  parameters: { layout: 'padded' },
  args: { report: fx.egressFor('24h') },
} satisfies Meta<typeof EgressReport>

export default meta
type Story = StoryObj<typeof meta>

export const Day: Story = {}
export const Week: Story = { args: { report: fx.egressFor('7d') } }
export const Nothing: Story = { args: { report: { ...fx.egressFor('1h'), hosts: [], connections: [], taskIps: [] } } }
export const NotDeployed: Story = { args: { report: { ...fx.egressFor('1h'), enabled: false, hosts: [], connections: [], taskIps: [] } } }
