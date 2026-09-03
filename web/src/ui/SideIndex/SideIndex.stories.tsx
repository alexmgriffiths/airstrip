import type { Meta, StoryObj } from '@storybook/react-vite'
import { Card, CardBody } from '../Card/Card'
import { SideIndex } from './SideIndex'

const items = [
  { id: 'general', label: 'General' },
  { id: 'build', label: 'Build' },
  { id: 'signin', label: 'Sign-in' },
  { id: 'size', label: 'Size' },
  { id: 'danger', label: 'Danger zone', tone: 'danger' as const },
]

const meta = {
  title: 'Navigation/SideIndex',
  component: SideIndex,
  parameters: { layout: 'padded' },
  args: { items },
} satisfies Meta<typeof SideIndex>

export default meta
type Story = StoryObj<typeof meta>

export const WithSections: Story = {
  render: (args) => (
    <div style={{ display: 'grid', gridTemplateColumns: '180px 1fr', gap: 32 }}>
      <SideIndex {...args} />
      <div className="stack stack--lg">
        {items.map((i) => (
          <Card key={i.id} id={i.id}>
            <CardBody style={{ minHeight: 320 }}>
              <h3>{i.label}</h3>
            </CardBody>
          </Card>
        ))}
      </div>
    </div>
  ),
}
