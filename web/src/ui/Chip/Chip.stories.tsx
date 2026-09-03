import type { Meta, StoryObj } from '@storybook/react-vite'
import { Chip } from './Chip'

const meta = {
  title: 'Primitives/Chip',
  component: Chip,
  args: { children: 'Postgres', tone: 'ok' },
  argTypes: { tone: { control: 'radio', options: ['neutral', 'ok', 'warn', 'bad', 'info', 'accent'] } },
} satisfies Meta<typeof Chip>

export default meta
type Story = StoryObj<typeof meta>

export const Default: Story = {}

export const Tones: Story = {
  render: () => (
    <div className="row row--wrap">
      <Chip>Redis</Chip>
      <Chip tone="ok">Postgres</Chip>
      <Chip tone="accent">Sign-in required</Chip>
      <Chip tone="info">Deploying</Chip>
      <Chip tone="warn">Queued</Chip>
      <Chip tone="bad">Scan failed</Chip>
      <Chip mono>main</Chip>
      <Chip mono tone="neutral">
        sandbox
      </Chip>
    </div>
  ),
}
