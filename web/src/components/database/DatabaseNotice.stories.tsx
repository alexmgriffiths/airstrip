import type { Meta, StoryObj } from '@storybook/react-vite'
import { ApiError } from '../../api/client'
import * as fx from '../../fixtures'
import { DatabaseNotice } from './DatabaseNotice'

const meta = {
  title: 'Database/DatabaseNotice',
  component: DatabaseNotice,
  parameters: { layout: 'padded' },
  args: { database: fx.databaseCooldown, to: '/apps/echo/database' },
} satisfies Meta<typeof DatabaseNotice>

export default meta
type Story = StoryObj<typeof meta>

/** Amber: the cooldown ends at a set time and the reason says why. */
export const CoolingDown: Story = {}
export const NoticeOnly: Story = { args: { database: fx.databaseNotice } }
/** Red: a workspace admin lifts it from here. */
export const Suspended: Story = { args: { database: fx.databaseSuspended } }
/** A workspace admin sees Resume now on a cooldown and on a suspension. */
export const CoolingDownAsAdmin: Story = { args: { canResume: true, onResume: () => new Promise<void>((r) => setTimeout(r, 700)) } }
export const SuspendedAsAdmin: Story = { args: { database: fx.databaseSuspended, canResume: true, onResume: () => new Promise<void>((r) => setTimeout(r, 700)) } }
/** Already used today: the 429's words, and when it can be used again. */
export const ResumeRefused: Story = {
  args: {
    database: fx.databaseSuspended,
    canResume: true,
    onResume: () =>
      Promise.reject(new ApiError(429, 'hello was already resumed in the last 24 hours.', { retryAfter: new Date(Date.now() + 20 * 3600_000).toISOString() })),
  },
}
/** Full, on Standard: what Reliable would give it instead. */
export const ReadOnlyWithUpgrade: Story = { args: { database: fx.databaseReadOnly, reliableStorageGb: fx.reliableLimits.dbStorageGb, settingsTo: '/apps/echo/settings#tier' } }
/** Red: the database is full; reads work, writes fail. */
export const ReadOnly: Story = { args: { database: fx.databaseReadOnly } }
/** Both at once: full and cooling down. */
export const ReadOnlyAndCoolingDown: Story = { args: { database: { ...fx.databaseCooldown, readOnly: true, sizeBytes: 2 * 1024 ** 3 } } }
/** On the Database tab itself there is no link to it. */
export const WithoutLink: Story = { args: { to: undefined } }
/** Nothing renders when the database is fine. */
export const Fine: Story = { args: { database: fx.database } }
