import { api } from '../../api/client'
import type { App } from '../../api/types'
import { useFlag } from '../../lib/features'
import { reliableLimits } from '../../lib/limits'
import { useMeta, useSessionMaybe } from '../../lib/session'

/**
 * What the database banner and the limits chip need for one app: whether the
 * viewer may lift a cooldown or a suspension (workspace admins), how to do it,
 * and what Reliable would raise the database to. Safe without a session, so
 * stories can render the same components.
 */
export function useDatabaseControls(app: App, onResumed?: () => Promise<void>) {
  const session = useSessionMaybe()
  const meta = useMeta()
  const tierFlag = useFlag('reliable-tier')
  const up = tierFlag ? reliableLimits(meta, app) : null
  return {
    canResume: !!session && session.me.workspace.role !== 'member',
    onResume: async () => {
      await api.resumeDatabase(app.name)
      await onResumed?.()
    },
    reliable: up ? { connections: up.dbConnections, storageGb: up.dbStorageGb } : undefined,
    /** The tier control on this app's Settings. */
    settingsTo: `/apps/${app.name}/settings#tier`,
  }
}
