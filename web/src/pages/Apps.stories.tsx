import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { SandboxBanner, TopBar } from '../ui/TopBar/TopBar'
import { Button } from '../ui/Button/Button'
import { AppsBoard } from './Apps'

const meta = {
  title: 'Screens/Apps',
  component: AppsBoard,
  parameters: { layout: 'fullscreen' },
  args: { apps: [fx.echoBuilding, fx.hello, { ...fx.echo, id: 'a3', name: 'sandbox-invoices', url: 'https://sandbox-invoices.sandbox.fufild.com', framework: 'vite', requireAuth: false, latestDeployment: fx.rolloutFailedDeployment }] },
  render: (args) => (
    <>
      <TopBar crumbs={[]} stage="sandbox" user={fx.admin} onSignOut={() => {}} />
      <SandboxBanner />
      <div className="page">
        <div className="page-head">
          <div>
            <h1>Apps</h1>
            <p className="small">{args.apps.length} apps across the sandbox</p>
          </div>
          <Button to="/new" variant="primary">
            New app
          </Button>
        </div>
        <AppsBoard {...args} />
      </div>
    </>
  ),
} satisfies Meta<typeof AppsBoard>

export default meta
type Story = StoryObj<typeof meta>

export const Board: Story = {}
export const AdminView: Story = { args: { showOwner: true } }
