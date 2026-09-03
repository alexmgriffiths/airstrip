import type { Meta, StoryObj } from '@storybook/react-vite'
import { Steps } from './Steps'

const meta = {
  title: 'Navigation/Steps',
  component: Steps,
  parameters: { layout: 'padded' },
  args: { steps: ['Repository', 'Configure', 'Confirm'], current: 1 },
} satisfies Meta<typeof Steps>

export default meta
type Story = StoryObj<typeof meta>

export const Middle: Story = {}
export const First: Story = { args: { current: 0 } }
export const Last: Story = { args: { current: 2 } }
