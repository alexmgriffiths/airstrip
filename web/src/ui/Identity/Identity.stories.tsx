import type { Meta, StoryObj } from '@storybook/react-vite'
import { Avatar, FrameworkGlyph, Mark, Wordmark } from './Identity'

const meta = {
  title: 'Primitives/Identity',
  component: Wordmark,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Wordmark>

export default meta
type Story = StoryObj<typeof meta>

export const Marks: Story = {
  render: () => (
    <div className="stack stack--lg">
      <div className="row" style={{ gap: 20 }}>
        <Mark size={16} />
        <Mark size={20} />
        <Mark size={28} />
        <Mark size={40} />
      </div>
      <Wordmark />
      <Wordmark size="lg" />
      <div className="row">
        <Avatar name="Alex Griffiths" />
        <Avatar name="sam@example.com" size={32} />
      </div>
      <div className="row">
        {['next', 'vite', 'node', 'python', 'go', 'static', 'dockerfile', 'unknown-thing'].map((f) => (
          <FrameworkGlyph key={f} framework={f} />
        ))}
      </div>
    </div>
  ),
}
