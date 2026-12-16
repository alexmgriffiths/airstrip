import type { Meta, StoryObj } from '@storybook/react-vite'
import { Meter } from './Meter'

const meta = {
  title: 'Primitives/Meter',
  component: Meter,
  parameters: { layout: 'padded' },
  args: { label: 'Connections', value: '27 / 112', ratio: 27 / 112 },
  argTypes: { size: { control: 'radio', options: ['sm', 'md'] } },
} satisfies Meta<typeof Meter>

export default meta
type Story = StoryObj<typeof meta>

export const Default: Story = { render: (args) => <div style={{ width: 240 }}><Meter {...args} /></div> }

/** The tone follows the ratio: accent, warn from 70%, bad from 90%. */
export const Tones: Story = {
  render: () => (
    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 200px)', gap: 24 }}>
      <Meter label="Connections" value="27 / 112" ratio={27 / 112} />
      <Meter label="CPU" value="74%" ratio={0.74} />
      <Meter label="Storage" value="18.6 GB of 20 GB" ratio={0.93} />
    </div>
  ),
}

/** No ratio, no bar: a total with no limit to measure against. */
export const NoLimit: Story = { args: { label: 'Storage', value: '6.1 GB', ratio: null }, render: (args) => <div style={{ width: 240 }}><Meter {...args} /></div> }

/** The small one that sits inside a popover. */
export const Small: Story = { args: { label: 'Size', value: '1.7 GB of 2 GB', ratio: 0.85, size: 'sm' }, render: (args) => <div style={{ width: 300 }}><Meter {...args} /></div> }
