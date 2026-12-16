import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { OnboardingSteps } from './OnboardingSteps'
import { ConnectGitHubStep, FirstAppStep, PaymentStep } from './Steps'

const wait = () => new Promise<void>((r) => setTimeout(r, 500))
const intent = () => Promise.resolve({ clientSecret: 'seti_mock' })

const meta = {
  title: 'Screens/Welcome',
  component: OnboardingSteps,
  parameters: { layout: 'padded' },
  args: { current: 'github', done: ['signin'], paymentNeeded: true },
  render: (args) => (
    <div className="welcome">
      <OnboardingSteps {...args} />
    </div>
  ),
} satisfies Meta<typeof OnboardingSteps>

export default meta
type Story = StoryObj<typeof meta>

export const Header: Story = {}
export const HeaderNoPayment: Story = { args: { paymentNeeded: false, current: 'app', done: ['signin', 'github'] } }
export const ConnectGitHub: Story = { render: () => <div className="welcome"><ConnectGitHubStep status={fx.githubNone} onRefresh={wait} onNext={() => {}} /></div> }
export const ConnectGitHubDone: Story = { render: () => <div className="welcome"><ConnectGitHubStep status={fx.githubStatus} onRefresh={wait} onNext={() => {}} /></div> }
export const Payment: Story = { render: () => <div className="welcome"><PaymentStep billing={fx.billingNoCard} setupIntent={intent} onPaymentMethod={wait} onCap={wait} onNext={() => {}} /></div> }
export const PaymentDone: Story = { render: () => <div className="welcome"><PaymentStep billing={fx.billing} setupIntent={intent} onPaymentMethod={wait} onCap={wait} onNext={() => {}} /></div> }
export const PaymentNotNeeded: Story = { render: () => <div className="welcome"><PaymentStep billing={fx.billingUnconfigured} setupIntent={intent} onPaymentMethod={wait} onCap={wait} onNext={() => {}} /></div> }
export const FirstApp: Story = { render: () => <div className="welcome"><FirstAppStep onDismiss={() => {}} onCreate={() => {}} /></div> }
