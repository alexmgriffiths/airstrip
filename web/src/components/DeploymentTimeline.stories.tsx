import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../fixtures'
import { LogPanel } from '../ui/LogPanel/LogPanel'
import { DeploymentTimeline } from './DeploymentTimeline'

const meta = {
  title: 'Deployments/DeploymentTimeline',
  component: DeploymentTimeline,
  parameters: { layout: 'padded' },
  args: {
    deployments: fx.deployments,
    repo: 'acme/echo',
    branch: 'main',
    open: null,
    onToggle: () => {},
    canRollback: (d) => !!d.imageUri && d.status !== 'live',
    onRollback: () => new Promise((r) => setTimeout(r, 600)),
    renderLog: (d) => <LogPanel lines={d.status === 'building' ? fx.buildLogs : fx.buildLogs.slice(0, 4)} maxHeight={260} live={d.status === 'building'} />,
  },
} satisfies Meta<typeof DeploymentTimeline>

export default meta
type Story = StoryObj<typeof meta>

function Interactive(args: React.ComponentProps<typeof DeploymentTimeline>) {
  const [open, setOpen] = useState<number | null>(args.open)
  return <DeploymentTimeline {...args} open={open} onToggle={(n) => setOpen(open === n ? null : n)} />
}

export const Collapsed: Story = { render: (args) => <Interactive {...args} /> }
export const OpenOnBuilding: Story = { args: { open: 15 }, render: (args) => <Interactive {...args} /> }
export const OpenOnFailed: Story = { args: { open: 11 }, render: (args) => <Interactive {...args} /> }
export const OnlyOne: Story = { args: { deployments: [fx.liveDeployment], open: 14 }, render: (args) => <Interactive {...args} /> }
/** Live with what the scan found on it: a quiet "Findings" chip, not a failure. */
export const LiveWithFindings: Story = { args: { deployments: [fx.warnedScanDeployment], open: null }, render: (args) => <Interactive {...args} /> }
/** Blocked by a secret, with the workspace admin's "Deploy anyway". */
export const BlockedWithOverride: Story = {
  args: { deployments: [fx.scanFailedDeployment], open: 12, onOverride: () => new Promise((r) => setTimeout(r, 600)) },
  render: (args) => <Interactive {...args} />,
}
