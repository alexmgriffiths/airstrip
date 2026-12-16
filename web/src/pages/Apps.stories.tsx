import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../fixtures'
import { TopBar } from '../ui/TopBar/TopBar'
import { Button } from '../ui/Button/Button'
import { AppsBoard } from './Apps'

const meta = {
  title: 'Screens/Apps',
  component: AppsBoard,
  parameters: { layout: 'fullscreen' },
  args: { apps: [fx.echoBuilding, fx.hello, { ...fx.echo, id: 'a3', name: 'invoices', slug: 'invoices-9e2f', url: 'https://invoices-9e2f.airstrip.test', framework: 'vite', requireAuth: false, latestDeployment: fx.rolloutFailedDeployment }] },
  render: (args) => (
    <>
      <TopBar crumbs={[]} stage="sandbox" user={fx.admin} onSignOut={() => {}} />
      <div className="page">
        <div className="page-head">
          <div>
            <h1>Apps</h1>
            <p className="small">{args.apps.length} apps in {fx.admin.workspace.name}</p>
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
export const WorkspaceAdminView: Story = { args: { showOwner: true } }
