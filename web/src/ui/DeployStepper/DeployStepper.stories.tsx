import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { DeployStepper } from './DeployStepper'

const meta = {
  title: 'Deployments/DeployStepper',
  component: DeployStepper,
  parameters: { layout: 'padded' },
  args: { deployment: fx.buildingDeployment },
} satisfies Meta<typeof DeployStepper>

export default meta
type Story = StoryObj<typeof meta>

export const Building: Story = {}
export const Queued: Story = { args: { deployment: { ...fx.buildingDeployment, status: 'queued', buildStatus: 'pending' } } }
export const Deploying: Story = { args: { deployment: fx.deployingDeployment } }
export const Live: Story = { args: { deployment: fx.liveDeployment } }
export const ScanFailed: Story = { args: { deployment: fx.scanFailedDeployment } }
export const RolloutFailed: Story = { args: { deployment: fx.rolloutFailedDeployment } }
export const BuildFailed: Story = { args: { deployment: { ...fx.scanFailedDeployment, scanPassed: null } } }
export const Superseded: Story = { args: { deployment: fx.deployments[2] } }
export const NotDeployed: Story = { args: { deployment: null } }
export const ImageReuse: Story = { args: { deployment: { ...fx.liveDeployment, number: 5, buildStatus: 'skipped', scanPassed: null, commitMessage: 'Apply environment change' } } }
export const Compact: Story = { args: { deployment: fx.deployingDeployment, compact: true } }

export const EveryState: Story = {
  render: () => (
    <div className="stack stack--lg" style={{ maxWidth: 640 }}>
      <DeployStepper deployment={{ ...fx.buildingDeployment, status: 'queued', buildStatus: 'pending' }} />
      <DeployStepper deployment={fx.buildingDeployment} />
      <DeployStepper deployment={fx.deployingDeployment} />
      <DeployStepper deployment={fx.liveDeployment} />
      <DeployStepper deployment={fx.scanFailedDeployment} />
      <DeployStepper deployment={fx.rolloutFailedDeployment} />
      <DeployStepper deployment={fx.deployments[2]} />
    </div>
  ),
}
