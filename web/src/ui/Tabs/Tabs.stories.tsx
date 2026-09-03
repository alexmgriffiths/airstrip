import type { Meta, StoryObj } from '@storybook/react-vite'
import { Tabs } from './Tabs'

const items = [
  { to: '/apps/echo', label: 'Overview', end: true },
  { to: '/apps/echo/deployments', label: 'Deployments' },
  { to: '/apps/echo/logs', label: 'Logs' },
  { to: '/apps/echo/settings', label: 'Settings' },
]

const meta = {
  title: 'Navigation/Tabs',
  component: Tabs,
  parameters: { layout: 'padded', router: { path: '/apps/echo/deployments' } },
  args: { items, ariaLabel: 'App sections' },
} satisfies Meta<typeof Tabs>

export default meta
type Story = StoryObj<typeof meta>

export const Inline: Story = {}
export const Bleed: Story = { args: { bleed: true }, parameters: { layout: 'fullscreen', router: { path: '/apps/echo' } } }
