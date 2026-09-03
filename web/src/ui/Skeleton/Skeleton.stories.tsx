import type { Meta, StoryObj } from '@storybook/react-vite'
import { Card, CardBody, CardHeader } from '../Card/Card'
import { Skeleton, SkeletonAppHeader, SkeletonCards, SkeletonChart, SkeletonTable, SkeletonText } from './Skeleton'

const meta = { title: 'Primitives/Skeleton', component: Skeleton, parameters: { layout: 'padded' } } satisfies Meta<typeof Skeleton>
export default meta
type Story = StoryObj<typeof meta>

export const Board: Story = { render: () => <SkeletonCards /> }
export const Table: Story = { render: () => <SkeletonTable rows={6} cols={4} /> }
export const Text: Story = { render: () => <div style={{ maxWidth: 420 }}><SkeletonText lines={4} /></div> }
export const AppHeader: Story = { render: () => <div style={{ background: 'var(--surface)' }}><SkeletonAppHeader /></div> }
export const Chart: Story = {
  render: () => (
    <Card>
      <CardHeader title="CPU" />
      <CardBody>
        <SkeletonChart />
      </CardBody>
    </Card>
  ),
}
