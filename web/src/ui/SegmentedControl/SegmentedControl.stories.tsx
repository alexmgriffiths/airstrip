import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { SegmentedControl } from './SegmentedControl'

const meta = {
  title: 'Primitives/SegmentedControl',
  component: SegmentedControl,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof SegmentedControl>

export default meta
type Story = StoryObj<typeof meta>

function Demo({ size }: { size?: 'sm' | 'md' }) {
  const [mode, setMode] = useState<'read' | 'write'>('read')
  return (
    <SegmentedControl
      size={size}
      ariaLabel="Mode"
      value={mode}
      onChange={setMode}
      options={[
        { value: 'read', label: 'Read only' },
        { value: 'write', label: 'Read and write', tone: 'danger' },
      ]}
    />
  )
}

export const ReadWrite: Story = { args: { value: 'read', onChange: () => {}, options: [], ariaLabel: 'x' }, render: () => <Demo /> }
export const Small: Story = { args: { value: 'read', onChange: () => {}, options: [], ariaLabel: 'x' }, render: () => <Demo size="sm" /> }
