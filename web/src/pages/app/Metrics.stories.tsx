import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { MetricTiles } from '../../components/MetricTiles'
import { MetricsCharts } from './Metrics'

const meta = {
  title: 'Metrics/Metrics tab',
  component: MetricsCharts,
  parameters: { layout: 'padded' },
  args: { metrics: fx.metricsFor('6h'), app: { runtime: 'container', cpu: 256, memoryMb: 512 } },
} satisfies Meta<typeof MetricsCharts>

export default meta
type Story = StoryObj<typeof meta>

export const SixHours: Story = {}
export const SevenDays: Story = { args: { metrics: fx.metricsFor('7d') } }
export const NoData: Story = { args: { metrics: { ...fx.metricsFor('1h'), series: { cpu: [], memory: [], requests: [], errors5xx: [], latency: [] }, deployments: [] } } }
export const OverviewTiles: Story = { render: () => <MetricTiles app={fx.echo} metrics={fx.metricsFor('1h')} to="/apps/echo/metrics" /> }
export const OverviewTilesEmpty: Story = { render: () => <MetricTiles app={fx.echo} metrics={null} to="/apps/echo/metrics" /> }
