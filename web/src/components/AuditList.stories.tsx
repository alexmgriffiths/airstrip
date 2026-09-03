import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { AuditList } from './AuditList'

const meta = {
  title: 'Apps/AuditList',
  component: AuditList,
  parameters: { layout: 'padded' },
  args: { events: fx.audit },
} satisfies Meta<typeof AuditList>

export default meta
type Story = StoryObj<typeof meta>

export const Global: Story = {}
export const WithinApp: Story = { args: { events: fx.audit.filter((e) => e.appName === 'echo'), withinApp: true } }
