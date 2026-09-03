import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { BarChart } from './BarChart'

const m = fx.metricsFor('6h')

const meta = {
  title: 'Metrics/BarChart',
  component: BarChart,
  parameters: { layout: 'padded' },
  args: { points: m.series.cpu, markers: m.deployments, max: 100, unit: '%' },
} satisfies Meta<typeof BarChart>

export default meta
type Story = StoryObj<typeof meta>

export const CpuPercent: Story = {}
export const RequestsWithErrors: Story = { args: { points: m.series.requests, errors: m.series.errors5xx, max: undefined, unit: '' } }
export const Sparkline: Story = { args: { points: fx.metricsFor('1h').series.cpu, compact: true, height: 28, markers: [] } }
export const Empty: Story = { args: { points: [], markers: [] } }
