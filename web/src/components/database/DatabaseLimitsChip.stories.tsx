import type { Meta, StoryObj } from '@storybook/react-vite'
import * as fx from '../../fixtures'
import { DatabaseLimitsChip } from './DatabaseLimitsChip'

const meta = {
  title: 'Database/DatabaseLimitsChip',
  component: DatabaseLimitsChip,
  parameters: { layout: 'padded' },
  args: { database: fx.database },
  render: (args) => (
    <div style={{ display: 'flex', justifyContent: 'flex-end', minHeight: 420, width: 560 }}>
      <div>
        <DatabaseLimitsChip {...args} />
      </div>
    </div>
  ),
} satisfies Meta<typeof DatabaseLimitsChip>

export default meta
type Story = StoryObj<typeof meta>

/** "Postgres · 10 connections · 2 GB"; press it for the full list. */
export const Fine: Story = {}
export const NoticeState: Story = { args: { database: fx.databaseNotice } }
export const CoolingDown: Story = { args: { database: fx.databaseCooldown } }
export const Suspended: Story = { args: { database: fx.databaseSuspended } }
export const ReadOnly: Story = { args: { database: fx.databaseReadOnly } }
/** On Standard the panel says what Reliable would raise the database to. */
export const WithUpgrade: Story = {
  args: { reliable: { connections: fx.reliableLimits.dbConnections, storageGb: fx.reliableLimits.dbStorageGb }, settingsTo: '/apps/echo/settings#tier' },
}
/** Suspended, seen by a workspace admin: Resume now sits under the limits. */
export const SuspendedAsAdmin: Story = {
  args: { database: fx.databaseSuspended, canResume: true, onResume: () => new Promise<void>((r) => setTimeout(r, 700)) },
}

export const Vocabulary: Story = {
  render: () => (
    <div className="row row--wrap" style={{ gap: 10 }}>
      <DatabaseLimitsChip database={fx.database} />
      <DatabaseLimitsChip database={fx.databaseNotice} />
      <DatabaseLimitsChip database={fx.databaseCooldown} />
      <DatabaseLimitsChip database={fx.databaseSuspended} />
      <DatabaseLimitsChip database={fx.databaseReadOnly} />
    </div>
  ),
}
