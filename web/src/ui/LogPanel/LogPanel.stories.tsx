import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { LogPanel } from './LogPanel'

const meta = {
  title: 'Deployments/LogPanel',
  component: LogPanel,
  parameters: { layout: 'padded' },
  args: { lines: fx.runtimeLogs, follow: true },
} satisfies Meta<typeof LogPanel>

export default meta
type Story = StoryObj<typeof meta>

export const Runtime: Story = {}
export const BuildInProgress: Story = { args: { lines: fx.buildLogs, live: true } }
export const Empty: Story = { args: { lines: [], empty: 'Waiting for the build to start…' } }
export const Long: Story = {
  args: {
    lines: Array.from({ length: 80 }, (_, i) => fx.runtimeLogs[i % fx.runtimeLogs.length]),
    maxHeight: 320,
  },
}
