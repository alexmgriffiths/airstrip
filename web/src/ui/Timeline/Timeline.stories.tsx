import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { Chip } from '../Chip/Chip'
import { Timeline, TimelineNode } from './Timeline'

const meta = {
  title: 'Primitives/Timeline',
  component: Timeline,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Timeline>

export default meta
type Story = StoryObj<typeof meta>

function Demo() {
  const [open, setOpen] = useState<number | null>(14)
  return (
    <Timeline ariaLabel="Example">
      <TimelineNode tone="info" pulse number="#15" title="Note the Firefox private-window edge case" meta={<><span className="mono">a91c2ef</span><span>pushed to main</span><span>40s</span></>} aside={<Chip tone="info">Building</Chip>} open={open === 15} onToggle={() => setOpen(open === 15 ? null : 15)}>
        Body for #15.
      </TimelineNode>
      <TimelineNode tone="ok" number="#14" title="Resync Dex periodic to recover from reboot" meta={<><span className="mono">35d0dee</span><span>pushed to main</span><span>3m 12s</span><span>2 hours ago</span></>} aside={<Chip tone="ok">Live</Chip>} open={open === 14} onToggle={() => setOpen(open === 14 ? null : 14)}>
        Body for #14: build details and the log go here.
      </TimelineNode>
      <TimelineNode number="#13" title="Fix deadlock" meta={<><span className="mono">5f0ff8f</span><span>deployed by alex@example.com</span><span>yesterday</span></>} aside={<Chip>Superseded</Chip>} open={open === 13} onToggle={() => setOpen(open === 13 ? null : 13)} />
      <TimelineNode tone="bad" number="#12" title="Replace Cognito with Dex" meta={<><span className="mono">c31c023</span><span>2 days ago</span></>} aside={<Chip tone="bad">Failed</Chip>} />
    </Timeline>
  )
}

export const Expandable: Story = { args: { children: null }, render: () => <Demo /> }

export const Static: Story = {
  args: { children: null },
  render: () => (
    <Timeline>
      <TimelineNode tone="ok" title="deployment.live" meta="github · 2 hours ago" />
      <TimelineNode title="env.set" meta="alex@example.com · 2 days ago" />
      <TimelineNode tone="bad" title="deployment.failed" meta="alex@example.com · 2 days ago" />
    </Timeline>
  ),
}
