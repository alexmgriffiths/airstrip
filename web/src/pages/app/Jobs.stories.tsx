import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { JobsPanel } from './Jobs'

const noop = async () => {}

const meta = {
  title: 'Jobs/Jobs tab',
  component: JobsPanel,
  parameters: { layout: 'padded' },
  args: { app: fx.echo, jobs: fx.jobs, runs: fx.jobRuns, onAdd: noop, onUpdate: noop, onDelete: noop, onRun: noop },
} satisfies Meta<typeof JobsPanel>

export default meta
type Story = StoryObj<typeof meta>

export const WithJobs: Story = {}
export const NoJobs: Story = { args: { jobs: [], runs: [] } }
export const NeverRun: Story = { args: { runs: [] } }
export const NotDeployedYet: Story = { args: { app: { ...fx.echo, latestDeployment: null }, runs: [] } }
