import { useState } from 'react'
import type { GitHubStatus } from '../../api/types'
import { dateTime, relativeTime } from '../../lib/time'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import './Workspace.css'

/**
 * Where the GitHub App is installed for this workspace. Installing happens on
 * GitHub (the button opens it there); detaching only forgets the installation
 * here, and is refused while apps still deploy through it.
 *
 * An installation made on GitHub without starting from here belongs to no
 * workspace yet: those are listed as claimable, and one press takes it.
 */
export function GitHubCard({ status, loading, error, canEdit, onClaim, onDetach, onRefresh }: { status: GitHubStatus | null; loading?: boolean; error?: string | null; canEdit: boolean; onClaim?: (id: number) => Promise<void>; onDetach: (id: number) => Promise<void>; onRefresh?: () => void }) {
  const installUrl = status?.installUrl ?? ''
  const claimable = status?.claimable ?? []
  return (
    <Card id="github" className="settings-card">
      <CardHeader
        title="GitHub"
        description="Repositories come through the GitHub App. It only sees the repositories you choose when you install it, and you can change that on GitHub at any time."
        actions={
          <>
            {onRefresh && (
              <Button size="sm" variant="ghost" onClick={onRefresh}>
                Refresh
              </Button>
            )}
            {installUrl && canEdit && (
              <Button size="sm" href={installUrl} target="_blank" rel="noreferrer">
                Install on GitHub ↗
              </Button>
            )}
          </>
        }
      />
      {error && (
        <CardBody>
          <ErrorNote>{error}</ErrorNote>
        </CardBody>
      )}
      {loading && !status && (
        <CardBody>
          <SkeletonTable rows={2} cols={4} />
        </CardBody>
      )}
      {status && status.installations.length === 0 && (
        <CardBody className="stack stack--sm">
          <p>Not installed anywhere yet, so there are no repositories to deploy.</p>
          <p className="small muted">Install the App on your organization or account and pick the repositories it may see; nothing else on GitHub is visible to it.</p>
        </CardBody>
      )}
      {status && claimable.length > 0 && canEdit && onClaim && (
        <CardBody className="stack stack--sm">
          <h4 className="claimable__title">Claimable installations</h4>
          <p className="small muted">Someone installed the App on GitHub without starting from here, so no workspace has it yet. Take one and its repositories can be deployed here.</p>
          <Table>
            <thead>
              <tr>
                <th>Account</th>
                <th>Type</th>
                <th>Installed</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {claimable.map((c) => (
                <tr key={c.id}>
                  <td className="is-key">{c.account}</td>
                  <td>{c.accountType}</td>
                  <td className="small muted" title={dateTime(c.installedAt)}>
                    {relativeTime(c.installedAt)}
                  </td>
                  <td className="is-right">
                    <ClaimButton onClaim={() => onClaim(c.id)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        </CardBody>
      )}
      {status && status.installations.length > 0 && (
        <Table>
          <thead>
            <tr>
              <th>Account</th>
              <th>Type</th>
              <th>Repositories</th>
              <th>Installed</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {status.installations.map((i) => (
              <tr key={i.id}>
                <td className="is-key">
                  {i.account} {i.suspended && <Chip tone="warn">suspended</Chip>}
                </td>
                <td>{i.accountType}</td>
                <td>{i.repos === 0 ? <span className="dim">none chosen</span> : i.repos}</td>
                <td className="small muted" title={dateTime(i.installedAt)}>
                  {relativeTime(i.installedAt)}
                </td>
                <td className="is-right">
                  {canEdit && <ConfirmButton label="Detach" variant="ghost" question="Forget this installation here? Apps that deploy through it will block this." onConfirm={() => onDetach(i.id)} />}
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  )
}

/** One row's "Use in this workspace", which stays busy until the list is back. */
function ClaimButton({ onClaim }: { onClaim: () => Promise<void> }) {
  const [busy, setBusy] = useState(false)
  return (
    <Button
      size="sm"
      variant="primary"
      loading={busy}
      onClick={async () => {
        setBusy(true)
        try {
          await onClaim()
        } finally {
          setBusy(false)
        }
      }}
    >
      Use in this workspace
    </Button>
  )
}
