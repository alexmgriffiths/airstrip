import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import * as fx from '../fixtures'
import { Steps } from '../ui/Steps/Steps'
import { Configure, Confirm, defaultConfig, RepoList, type NewAppConfig } from './NewApp'

const meta = {
  title: 'Screens/New app',
  component: RepoList,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof RepoList>

export default meta
type Story = StoryObj<typeof meta>

const frame = (step: number, title: string, children: React.ReactNode) => (
  <div className="page page--narrow" style={{ padding: 0 }}>
    <div className="page-head">
      <h1>{title}</h1>
    </div>
    <div className="newapp__steps">
      <Steps steps={['Repository', 'Configure', 'Confirm']} current={step} />
    </div>
    {children}
  </div>
)

export const Step1Repository: Story = {
  args: { repos: fx.repos, query: '', onPick: () => {} },
  render: (args) => frame(0, 'Pick a repository', <RepoList {...args} />),
}

function ConfigureDemo() {
  const [config, setConfig] = useState<NewAppConfig>(defaultConfig(fx.repos[1]))
  return (
    <Configure
      workspaceAdmin
      repo={fx.repos[1]}
      meta={fx.meta}
      config={config}
      plan={fx.plan}
      onPlan={() => {}}
      onChange={setConfig}
      detect={() => new Promise((r) => setTimeout(() => r(fx.plan), 500))}
      onBack={() => {}}
      onNext={() => {}}
    />
  )
}

export const Step2Configure: Story = {
  args: { repos: [], query: '', onPick: () => {} },
  render: () => frame(1, 'Configure', <ConfigureDemo />),
}

export const Step3Confirm: Story = {
  args: { repos: [], query: '', onPick: () => {} },
  render: () =>
    frame(
      2,
      'Confirm and create',
      <Confirm
        repo={fx.repos[1]}
        meta={fx.meta}
        config={{ ...defaultConfig(fx.repos[1]), name: 'invoices', buildCommand: 'npm run build', startCommand: 'npm start', wantDatabase: true, requireAuth: true }}
        plan={fx.plan}
        onBack={() => {}}
        onCreate={() => {}}
      />,
    ),
}
