import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { ScanReport } from './ScanReport'

const meta = {
  title: 'Deployments/ScanReport',
  component: ScanReport,
  parameters: { layout: 'padded' },
  args: { deployment: fx.scanFailedDeployment },
} satisfies Meta<typeof ScanReport>

export default meta
type Story = StoryObj<typeof meta>

/** What a member sees: the reason and what to update, with no way to override. */
export const BlockedAsMember: Story = {}

/** A member with the build permission can rebuild the same commit. */
export const BlockedWithRetry: Story = { args: { onRetry: () => {} } }

/** A workspace owner or admin can deploy the blocked build anyway. */
export const BlockedAsWorkspaceAdmin: Story = {
  args: {
    onOverride: () => new Promise((r) => setTimeout(r, 600)),
    onRetry: () => {},
  },
}

/** The workspace warns about vulnerabilities, so this one is live with its findings on it. */
export const Warned: Story = { args: { deployment: fx.warnedScanDeployment } }

/** The gate failed but its findings could not be read back from the log. */
export const BlockedWithoutFindings: Story = {
  args: {
    deployment: {
      ...fx.scanFailedDeployment,
      scanFindings: [],
      scanSummary: 'The build stopped at the security scan or the image push, and no findings could be read back (builds from before findings were recorded, or a push failure). The Build log panel below has the scan table and the push output.',
    },
  },
}
