import type { Meta, StoryObj } from '@storybook/react-vite'
import { useState } from 'react'
import type { OperatorDatabase, OperatorDatabaseAction, OperatorDatabaseApp } from '../../api/types'
import * as fx from '../../fixtures'
import { SharedDatabaseCard } from './SharedDatabase'

const meta = {
  title: 'Operator/SharedDatabase',
  component: SharedDatabaseCard,
  parameters: { layout: 'padded' },
  args: { data: fx.operatorDatabase, onAction: () => {} },
} satisfies Meta<typeof SharedDatabaseCard>

export default meta
type Story = StoryObj<typeof meta>

/** One server, four apps: fine, cooling down, full, and suspended. */
export const Default: Story = {}

/** Pressing an action changes the row the way the API would. */
function InteractiveCard({ initial }: { initial: OperatorDatabase }) {
  const [data, setData] = useState<OperatorDatabase>(initial)
  const [busy, setBusy] = useState<string | null>(null)
  const act = async (app: OperatorDatabaseApp, action: OperatorDatabaseAction) => {
    setBusy(app.slug)
    await new Promise((r) => setTimeout(r, 500))
    setData((d) => ({
      ...d,
      apps: d.apps.map((a) =>
        a.slug !== app.slug
          ? a
          : action === 'lift'
            ? { ...a, state: 'ok', until: null }
            : action === 'cooldown'
              ? { ...a, state: 'cooldown', until: new Date(Date.now() + 3_600_000).toISOString(), incidents24h: a.incidents24h + 1 }
              : { ...a, state: 'suspended', until: null, incidents24h: a.incidents24h + 1 },
      ),
    }))
    setBusy(null)
  }
  return <SharedDatabaseCard data={data} onAction={act} busy={busy} />
}
export const Interactive: Story = { render: (args) => <InteractiveCard initial={args.data!} /> }

/** Storage with no allocation figure and no CPU sample: only the numbers that exist. */
export const PartialSamples: Story = {
  args: { data: { ...fx.operatorDatabase, instance: { ...fx.operatorDatabase.instance, cpuPercent: null, allocatedBytes: null } } },
}

/** Near the ceiling: the meters turn amber and red. */
export const Busy: Story = {
  args: { data: { ...fx.operatorDatabase, instance: { ...fx.operatorDatabase.instance, connections: 98, cpuPercent: 74, storageBytes: 18.6 * 1024 ** 3 } } },
}

export const NoApps: Story = { args: { data: { ...fx.operatorDatabase, apps: [] } } }
export const NotConfigured: Story = { args: { data: { enabled: false, instance: { maxConnections: 0, connections: 0, cpuPercent: null, storageBytes: 0, allocatedBytes: null, sampledAt: null }, apps: [] } } }
export const Loading: Story = { args: { data: null, loading: true } }
export const Failed: Story = { args: { data: null, error: 'Could not reach Airstrip. Check your connection and try again.' } }
