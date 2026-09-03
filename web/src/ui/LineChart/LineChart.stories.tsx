import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { LineChart } from './LineChart'

const m = fx.metricsFor('6h')
const meta = {
  title: 'Metrics/LineChart',
  component: LineChart,
  parameters: { layout: 'padded' },
  args: { points: m.series.cpu, markers: m.deployments, max: 100, unit: '%' },
} satisfies Meta<typeof LineChart>
export default meta
type Story = StoryObj<typeof meta>
export const CpuPercent: Story = {}
export const Memory: Story = { args: { points: m.series.memory } }
export const Sparkline: Story = { args: { points: fx.metricsFor('1h').series.cpu, compact: true, height: 28, markers: [] } }
export const Empty: Story = { args: { points: [], markers: [] } }
