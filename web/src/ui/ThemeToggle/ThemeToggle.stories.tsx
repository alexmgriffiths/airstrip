import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import type { Theme } from '../../lib/theme'
import { ThemeToggle } from './ThemeToggle'

const meta = {
  title: 'Primitives/ThemeToggle',
  component: ThemeToggle,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof ThemeToggle>

export default meta
type Story = StoryObj<typeof meta>

/** Applies for real: the whole Storybook canvas follows the choice. */
export const Live: Story = {}

function Controlled() {
  const [t, setT] = useState<Theme>('dark')
  return (
    <div className="stack">
      <ThemeToggle value={t} onChange={setT} />
      <span className="small dim">value: {t}</span>
    </div>
  )
}
export const ControlledDark: Story = { render: () => <Controlled /> }
