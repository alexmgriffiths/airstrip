import type { Workspace } from '../../api/types'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Card, CardBody, CardFooter, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'

/**
 * The danger card. Owners delete the workspace here, after typing its name;
 * the control plane refuses while it still has apps and says why, which is
 * what `error` shows.
 */
export function DeleteWorkspaceCard({
  workspace,
  appCount,
  error,
  onDelete,
}: {
  workspace: Workspace
  appCount: number | null
  /** What the control plane said when it refused, e.g. that apps are still here. */
  error?: string | null
  onDelete: () => Promise<void>
}) {
  const owner = workspace.role === 'owner'
  return (
    <Card id="danger" tone="danger" className="settings-card">
      <CardHeader title="Delete workspace" description="Removes the workspace, its members, invites and settings. Apps have to go first, each from its own Settings." />
      <CardBody className="stack stack--sm">
        <p className="small muted">
          {!owner
            ? 'Only an owner can delete the workspace.'
            : appCount === null
              ? 'Checking for apps…'
              : appCount > 0
                ? `${workspace.name} still has ${appCount} ${appCount === 1 ? 'app' : 'apps'}. Delete them first, then delete the workspace.`
                : `${workspace.name} has no apps, so it can be deleted.`}
        </p>
        {error && <ErrorNote>{error}</ErrorNote>}
      </CardBody>
      <CardFooter tone="danger" note="This cannot be undone.">
        <ConfirmButton
          label="Delete workspace"
          variant="danger"
          question={`Delete ${workspace.name} for good?`}
          confirmWord={workspace.name}
          disabled={!owner}
          onConfirm={onDelete}
        />
      </CardFooter>
    </Card>
  )
}
