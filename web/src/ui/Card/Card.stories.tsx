import type { Meta, StoryObj } from '@storybook/react-vite'
import { Button } from '../Button/Button'
import { Field } from '../Form/Field'
import { Input } from '../Form/Input'
import { Card, CardBody, CardFooter, CardHeader } from './Card'

const meta = {
  title: 'Primitives/Card',
  component: Card,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Card>

export default meta
type Story = StoryObj<typeof meta>

export const Basic: Story = {
  args: { children: null },
  render: () => (
    <Card style={{ maxWidth: 520 }}>
      <CardHeader title="Postgres" description="A private database just for this app." actions={<Button size="sm">Details</Button>} />
      <CardBody>
        The connection string is handed to the app as <code>DATABASE_URL</code>. Nothing else can reach it.
      </CardBody>
    </Card>
  ),
}

export const SettingsSection: Story = {
  args: { children: null },
  render: () => (
    <Card style={{ maxWidth: 520 }}>
      <CardBody className="stack">
        <div>
          <h3>Build command</h3>
          <p className="muted small">Runs once during the build. Leave empty if there is nothing to build.</p>
        </div>
        <Field label="Command" htmlFor="cmd">
          <Input id="cmd" mono defaultValue="npm run build" style={{ maxWidth: 320 }} />
        </Field>
      </CardBody>
      <CardFooter note="Applies on the next deployment.">
        <Button variant="primary" size="sm">
          Save
        </Button>
      </CardFooter>
    </Card>
  ),
}

export const RedeployFooter: Story = {
  args: { children: null },
  render: () => (
    <Card style={{ maxWidth: 520 }}>
      <CardBody>
        <h3>Require sign-in</h3>
        <p className="muted small">Visitors sign in with a fufild.com Google account before the app answers.</p>
      </CardBody>
      <CardFooter tone="info" note="Saving redeploys echo right away. It stays reachable during the rollout.">
        <Button variant="ghost" size="sm">
          Discard
        </Button>
        <Button variant="primary" size="sm">
          Save and redeploy
        </Button>
      </CardFooter>
    </Card>
  ),
}

export const Danger: Story = {
  args: { children: null },
  render: () => (
    <Card tone="danger" style={{ maxWidth: 520 }}>
      <CardBody className="stack">
        <h3>Delete this app</h3>
        <p className="muted small">Removes the running app, its address, its variables, and its database. This can't be undone.</p>
        <Field label="Type echo to confirm" htmlFor="c">
          <Input id="c" mono style={{ maxWidth: 240 }} />
        </Field>
      </CardBody>
      <CardFooter tone="danger">
        <Button variant="danger" size="sm" disabled>
          Delete app
        </Button>
      </CardFooter>
    </Card>
  ),
}
