import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { SignIn } from './SignIn'

const meta = {
  title: 'Screens/SignIn',
  component: SignIn,
  parameters: { layout: 'fullscreen' },
  args: { meta: fx.meta },
} satisfies Meta<typeof SignIn>

export default meta
type Story = StoryObj<typeof meta>

export const Default: Story = {}
