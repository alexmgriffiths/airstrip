import type { Meta, StoryObj } from '@storybook/react-vite'
import { Button } from './Button'

const meta = {
  title: 'Primitives/Button',
  component: Button,
  args: { children: 'Deploy now', variant: 'primary', size: 'md' },
  argTypes: {
    variant: { control: 'radio', options: ['primary', 'secondary', 'ghost', 'danger'] },
    size: { control: 'radio', options: ['sm', 'md', 'lg'] },
  },
} satisfies Meta<typeof Button>

export default meta
type Story = StoryObj<typeof meta>

export const Primary: Story = {}
export const Secondary: Story = { args: { variant: 'secondary', children: 'Open ↗' } }
export const Ghost: Story = { args: { variant: 'ghost', children: 'Cancel' } }
export const Danger: Story = { args: { variant: 'danger', children: 'Delete app' } }
export const Loading: Story = { args: { loading: true, children: 'Creating…' } }
export const Disabled: Story = { args: { disabled: true, children: 'Save changes' } }
export const AsLink: Story = { args: { to: '/new', children: 'New app' } }

export const Sizes: Story = {
  render: (args) => (
    <div className="row">
      <Button {...args} size="sm">
        Small
      </Button>
      <Button {...args} size="md">
        Medium
      </Button>
      <Button {...args} size="lg">
        Large
      </Button>
    </div>
  ),
}

export const AllVariants: Story = {
  render: () => (
    <div className="stack">
      <div className="row">
        <Button variant="primary">Create and deploy</Button>
        <Button variant="secondary">Change repository</Button>
        <Button variant="ghost">Discard</Button>
        <Button variant="danger">Delete app</Button>
      </div>
      <div className="row">
        <Button variant="primary" size="sm">
          Save
        </Button>
        <Button variant="secondary" size="sm">
          Copy
        </Button>
        <Button variant="ghost" size="sm">
          Remove
        </Button>
        <Button variant="danger" size="sm">
          Remove Redis
        </Button>
      </div>
    </div>
  ),
}
