import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { describeSchedule, ScheduleBuilder } from './ScheduleBuilder'

function Demo({ initial }: { initial: string }) {
  const [v, setV] = useState(initial)
  return (
    <div className="stack">
      <ScheduleBuilder value={v} onChange={setV} />
      <p className="small dim">
        Sends <span className="mono">{v || '(empty)'}</span> · reads as {describeSchedule(v) || '…'}
      </p>
    </div>
  )
}

const meta = {
  title: 'Form/ScheduleBuilder',
  component: Demo,
  parameters: { layout: 'padded' },
  args: { initial: '30 6 * * 1-5' },
} satisfies Meta<typeof Demo>

export default meta
type Story = StoryObj<typeof meta>

export const Weekday: Story = {}
export const Daily: Story = { args: { initial: '0 2 * * *' } }
export const EveryFifteenMinutes: Story = { args: { initial: 'every 15 minutes' } }
export const Hourly: Story = { args: { initial: '15 * * * *' } }
export const Custom: Story = { args: { initial: '0 9 * 6 *' } }
