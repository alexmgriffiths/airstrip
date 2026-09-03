import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { RunsTable } from './RunsTable'

const meta = {
  title: 'Jobs/RunsTable',
  component: RunsTable,
  parameters: { layout: 'padded' },
  args: { appName: 'echo', runs: fx.jobRuns },
} satisfies Meta<typeof RunsTable>

export default meta
type Story = StoryObj<typeof meta>

export const SeveralJobs: Story = {}
export const OneJobApp: Story = { args: { appName: 'sales-sync', runs: fx.salesSyncRuns, showJob: false } }
