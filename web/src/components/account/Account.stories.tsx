import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { CloseAccountCard, IdentityCard } from './AccountCards'

const wait = () => new Promise<void>((r) => setTimeout(r, 600))

const meta = {
  title: 'Screens/Account',
  component: IdentityCard,
  parameters: { layout: 'padded' },
  args: { me: fx.admin },
} satisfies Meta<typeof IdentityCard>

export default meta
type Story = StoryObj<typeof meta>

/** Who you are signed in as. GitHub owns all of it. */
export const Identity: Story = {}
/** Somebody who is not an operator: no platform role row. */
export const IdentityAsMember: Story = { args: { me: fx.member } }
/** The danger card: the GitHub login has to be typed before it does anything. */
export const CloseAccount: Story = { render: () => <CloseAccountCard me={fx.admin} onClose={wait} /> }
/** What a 409 looks like: the workspaces that have to be handed over first. */
export const CloseAccountRefused: Story = {
  render: () => (
    <CloseAccountCard
      me={fx.admin}
      error="You are the only owner of workspaces that still have apps. Make someone else an owner, or delete the apps and the workspace."
      blocking={[{ name: 'Acme', onOpen: wait }, { name: 'Side projects', onOpen: wait }]}
      onClose={wait}
    />
  ),
}
/** The whole page, as it is laid out. */
export const WholePage: Story = {
  render: () => (
    <div className="stack stack--lg">
      <IdentityCard me={fx.admin} />
      <CloseAccountCard me={fx.admin} onClose={wait} />
    </div>
  ),
}
