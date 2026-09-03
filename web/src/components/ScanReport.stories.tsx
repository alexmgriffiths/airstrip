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

/** What a member sees: the reason, what to update, and who can allow a finding. */
export const BlockedAsMember: Story = {}

/** An admin can allow a vulnerability id on every app and rebuild. */
export const BlockedAsAdmin: Story = {
  args: {
    onAllow: () => new Promise((r) => setTimeout(r, 600)),
    onRetry: () => {},
  },
}

/** A clean build that still carries an allowed finding. */
export const PassedWithAllowed: Story = { args: { deployment: fx.allowedScanDeployment } }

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
