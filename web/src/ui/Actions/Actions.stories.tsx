import type { Meta, StoryObj } from '@storybook/react-vite'
import { ConfirmButton } from './ConfirmButton'
import { CopyButton } from './CopyButton'

const meta = {
  title: 'Primitives/Actions',
  component: ConfirmButton,
  parameters: { layout: 'padded' },
  args: { label: 'Remove', question: 'Remove DATABASE_URL?', onConfirm: () => new Promise((r) => setTimeout(r, 800)) },
} satisfies Meta<typeof ConfirmButton>

export default meta
type Story = StoryObj<typeof meta>

export const Confirm: Story = {}
export const ConfirmDanger: Story = { args: { label: 'Remove Redis', variant: 'danger', question: 'Remove Redis and redeploy?' } }
/** For the things that cannot be undone: the name has to be typed before the button works. */
export const ConfirmTyped: Story = {
  args: { label: 'Delete workspace', variant: 'danger', question: 'Delete Acme for good?', confirmWord: 'Acme' },
}
export const Copy: Story = { render: () => <CopyButton text="https://echo-7f3k.airstrip.test" /> }
