import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import { Field } from './Field'
import { Input, Select, Textarea } from './Input'
import { RadioGroup } from './RadioGroup'
import { Slider } from './Slider'
import { Switch } from './Switch'

const meta = {
  title: 'Primitives/Form',
  component: Field,
  parameters: { layout: 'padded' },
} satisfies Meta<typeof Field>

export default meta
type Story = StoryObj<typeof meta>

export const TextField: Story = {
  args: { label: 'App name', htmlFor: 'name', hint: 'https://echo-7f3k.airstrip.test', children: null },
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
      hint="Visitors must sign in before the app answers. Saving this redeploys the app."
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

function RadiosDemo() {
  const [v, setV] = useState<'member' | 'admin' | 'owner'>('member')
  return (
      <div style={{ width: 420 }}>
        <RadioGroup
          name="role"
          ariaLabel="Role"
          value={v}
          onChange={setV}
          options={[
            { value: 'member', label: 'Member', hint: 'Deploys and manages apps.' },
            { value: 'admin', label: 'Admin', hint: 'Plus settings, repositories, people.' },
            { value: 'owner', label: 'Owner', hint: 'Everything, including billing and deleting the workspace.' },
          ]}
        />
      </div>
  )
}
export const Radios: Story = { args: { label: 'Role', children: null }, render: () => <RadiosDemo /> }

function RangeDemo() {
  const [v, setV] = useState(25)
  return (
    <div style={{ width: 420 }}>
      <Slider value={v} onChange={setV} min={5} max={500} step={5} format={(n) => `$${n}`} aria-label="Cap" />
    </div>
  )
}
export const Range: Story = { args: { label: 'Cap', children: null }, render: () => <RangeDemo /> }
