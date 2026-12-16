import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import type { Runtime, RuntimeChoice } from '../../api/types'
import { RuntimePicker } from './RuntimePicker'

const meta: Meta<typeof RuntimePicker> = { title: 'UI/RuntimePicker', component: RuntimePicker, parameters: { layout: 'padded' } }
export default meta
type Story = StoryObj<typeof RuntimePicker>

const next: RuntimeChoice[] = [
  { runtime: 'static', label: 'Static site', ok: false, reason: 'a static site needs a build that produces files; this app’s build produces a server' },
  { runtime: 'serverless', label: 'Serverless', ok: true },
  { runtime: 'container', label: 'Container', ok: true },
]

function Demo({ initial, choices, detected }: { initial: Runtime; choices?: RuntimeChoice[]; detected?: Runtime }) {
  const [v, setV] = useState<Runtime>(initial)
  return <RuntimePicker value={v} onChange={setV} choices={choices} detected={detected} />
}

export const NextDetectedServerless: Story = { render: () => <Demo initial="serverless" detected="serverless" choices={next} /> }
export const ViteStatic: Story = {
  render: () => (
    <Demo
      initial="static"
      detected="static"
      choices={[
        { runtime: 'static', label: 'Static site', ok: true },
        { runtime: 'serverless', label: 'Serverless', ok: false, reason: 'serverless needs a framework adapter, which exists for Next.js and Nuxt; Vite runs as a container' },
        { runtime: 'container', label: 'Container', ok: true },
      ]}
    />
  ),
}
export const NoEdge: Story = {
  render: () => (
    <Demo
      initial="container"
      detected="container"
      choices={[
        { runtime: 'static', label: 'Static site', ok: false, reason: 'not available on this platform: the edge is not deployed' },
        { runtime: 'serverless', label: 'Serverless', ok: false, reason: 'not available on this platform: the edge is not deployed' },
        { runtime: 'container', label: 'Container', ok: true },
      ]}
    />
  ),
}
