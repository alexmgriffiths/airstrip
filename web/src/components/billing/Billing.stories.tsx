import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../../fixtures'
import { CappedNotice } from './BillingNotice'
import { CapSlider } from './CapSlider'
import { PaymentMethodForm } from './PaymentMethodForm'

const wait = () => new Promise<void>((r) => setTimeout(r, 600))

const meta = {
  title: 'Billing/Pieces',
  component: CapSlider,
  parameters: { layout: 'padded' },
  args: { value: 25, onChange: () => {} },
} satisfies Meta<typeof CapSlider>

export default meta
type Story = StoryObj<typeof meta>

function CapDemo() {
  const [v, setV] = useState(25)
  return <CapSlider value={v} onChange={setV} />
}
export const Cap: Story = { render: () => <CapDemo /> }
export const CardFormMock: Story = {
  render: () => <PaymentMethodForm publishableKey="pk_mock_story" setupIntent={() => Promise.resolve({ clientSecret: 'seti_mock' })} onSave={wait} onCancel={() => {}} />,
}
export const Capped: Story = { render: () => <CappedNotice billing={fx.billingCapped} /> }
