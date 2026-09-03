import type { Meta, StoryObj } from '@storybook/react-vite'
import { Status } from './Status'

const meta = {
  title: 'Primitives/Status',
  component: Status,
  args: { status: 'live', size: 'md' },
  argTypes: {
    status: { control: 'radio', options: ['queued', 'building', 'deploying', 'live', 'failed', 'superseded', null] },
    size: { control: 'radio', options: ['sm', 'md', 'lg'] },
  },
} satisfies Meta<typeof Status>

export default meta
type Story = StoryObj<typeof meta>

export const Live: Story = {}

export const Vocabulary: Story = {
  render: () => (
    <div className="stack">
      <Status status={null} />
      <Status status="queued" />
      <Status status="building" />
      <Status status="deploying" />
      <Status status="live" />
      <Status status="failed" />
      <Status status="superseded" />
    </div>
  ),
}

export const Sizes: Story = {
  render: () => (
    <div className="row" style={{ gap: 24 }}>
      <Status status="live" size="sm" />
      <Status status="live" size="md" />
      <Status status="live" size="lg" />
    </div>
  ),
}
