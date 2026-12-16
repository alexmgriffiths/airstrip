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
/** All three jobs Standard allows: the form is closed, and points at Reliable. */
export const AtJobLimit: Story = {
  args: { jobs: [...fx.jobs, { ...fx.jobs[0], name: 'archive', command: 'npm run archive' }] },
}
export const NotDeployedYet: Story = { args: { app: { ...fx.echo, latestDeployment: null }, runs: [] } }
