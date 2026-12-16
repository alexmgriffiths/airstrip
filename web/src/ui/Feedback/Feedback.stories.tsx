import type { Meta, StoryObj } from '@storybook/react-vite'
import { Button } from '../Button/Button'
import { EmptyState, ErrorNote, Loading, Notice } from './Feedback'

const meta = {
  title: 'Primitives/Feedback',
  component: Notice,
  parameters: { layout: 'padded' },
  args: { children: 'Values are encrypted the moment you save them.' },
} satisfies Meta<typeof Notice>

export default meta
type Story = StoryObj<typeof meta>

export const Notices: Story = {
  render: () => (
    <div className="stack" style={{ maxWidth: 640 }}>
      <Notice>Changes apply on the next deployment.</Notice>
      <Notice tone="info">Saving redeploys echo right away so the sign-in change takes effect.</Notice>
      <Notice tone="warn">This app is being deleted. Its address will stop working shortly.</Notice>
      <Notice tone="accent">Not available yet: an admin needs to finish the sign-in setup.</Notice>
      <ErrorNote actions={<Button size="sm">Retry</Button>}>Could not reach Airstrip. Check your connection and try again.</ErrorNote>
    </div>
  ),
}

export const LoadingText: Story = { render: () => <Loading>Listing repositories</Loading> }

export const Empty: Story = {
  render: () => (
    <EmptyState
      title="No apps yet"
      body="Connect a GitHub repository and Airstrip builds it, hosts it, and gives it an address. No AWS, no tickets."
      action={{ to: '/new', label: 'Create your first app' }}
    />
  ),
}

export const EmptyCompact: Story = {
  render: () => <EmptyState compact title="Nothing deployed yet" body="Push to main or press Deploy now." />,
}
