import type { Meta, StoryObj } from '@storybook/react-vite'
import { Button } from '../Button/Button'
import { ToastList, ToastProvider, useToast } from './Toast'

const meta = {
  title: 'Primitives/Toast',
  component: ToastList,
  parameters: { layout: 'padded' },
  args: { items: [], onDismiss: () => {} },
} satisfies Meta<typeof ToastList>

export default meta
type Story = StoryObj<typeof meta>

export const Static: Story = {
  args: {
    items: [
      { id: 1, text: 'Deployment #15 started.', kind: 'info' },
      { id: 2, text: 'Could not start a deployment: repository not found.', kind: 'error' },
    ],
  },
}

function Trigger() {
  const toast = useToast()
  return (
    <div className="row">
      <Button onClick={() => toast.notify('Settings saved. They apply on the next deployment.')}>Notify</Button>
      <Button variant="danger" onClick={() => toast.fail('Could not save settings.')}>
        Fail
      </Button>
    </div>
  )
}

export const Interactive: Story = {
  render: () => (
    <ToastProvider>
      <Trigger />
    </ToastProvider>
  ),
}
