import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { Field } from './Field'
import { Input, Select, Textarea } from './Input'
import { Switch } from './Switch'

const meta = {
  title: 'Primitives/Form',
  component: Field,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Field>

export default meta
type Story = StoryObj<typeof meta>

export const TextField: Story = {
  args: { label: 'App name', htmlFor: 'name', hint: 'https://echo.sandbox.fufild.com', children: null },
  render: (args) => (
    <Field {...args}>
      <Input id="name" mono defaultValue="echo" />
    </Field>
  ),
}

export const WithError: Story = {
  args: {
    label: 'App name',
    htmlFor: 'name2',
    error: 'Lowercase letters, numbers and hyphens only; must start and end with a letter or number.',
    children: null,
  },
  render: (args) => (
    <Field {...args}>
      <Input id="name2" mono invalid defaultValue="Echo_App" />
    </Field>
  ),
}

export const SelectField: Story = {
  args: { label: 'How to build it', htmlFor: 'builder', hint: 'For apps that run a server: Next.js, Node, Python, Go.', children: null },
  render: (args) => (
    <Field {...args}>
      <Select id="builder" defaultValue="buildpacks">
        <option value="buildpacks">Auto-detect (buildpacks)</option>
        <option value="static">Static site</option>
        <option value="dockerfile">Dockerfile</option>
      </Select>
    </Field>
  ),
}

export const TextareaField: Story = {
  args: { label: 'KEY=value, one per line', htmlFor: 'bulk', hint: 'Lines starting with # are ignored.', children: null },
  render: (args) => (
    <Field {...args}>
      <Textarea id="bulk" mono rows={5} defaultValue={'DATABASE_URL=postgres://…\nNEXTAUTH_SECRET=…'} />
    </Field>
  ),
}

function SwitchDemo() {
  const [on, setOn] = useState(true)
  return (
    <Switch
      checked={on}
      onChange={setOn}
      label="Require sign-in"
      hint="Visitors must sign in with a fufild.com Google account before the app answers. Saving this redeploys the app."
    />
  )
}

export const Toggle: Story = {
  args: { label: '', children: null },
  render: () => <SwitchDemo />,
}

export const FormLayout: Story = {
  args: { label: '', children: null },
  render: () => (
    <div className="stack stack--lg" style={{ maxWidth: 560 }}>
      <div className="grid-2">
        <Field label="Build command" htmlFor="b" hint="Runs once during the build.">
          <Input id="b" mono defaultValue="npm run build" />
        </Field>
        <Field label="Start command" htmlFor="s" hint="Must listen on the port below.">
          <Input id="s" mono defaultValue="npm start" />
        </Field>
      </div>
      <div className="grid-3">
        <Field label="Root folder" htmlFor="r" hint="Empty means the repo root.">
          <Input id="r" mono placeholder="apps/site" />
        </Field>
        <Field label="Port" htmlFor="p" hint="Always 8080 for buildpacks.">
          <Input id="p" mono type="number" defaultValue={8080} disabled />
        </Field>
        <Field label="Health check path" htmlFor="h">
          <Input id="h" mono defaultValue="/" />
        </Field>
      </div>
      <SwitchDemo />
    </div>
  ),
}
