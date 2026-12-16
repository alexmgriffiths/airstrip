import type { WorkspaceRole } from '../api/types'

/** One line per role, used wherever a role is chosen. */
export const roleHints: Record<WorkspaceRole, string> = {
  member: 'Deploys and manages apps.',
  admin: 'Plus settings, repositories, people.',
  owner: 'Everything, including billing and deleting the workspace. Only owners can grant it.',
}
