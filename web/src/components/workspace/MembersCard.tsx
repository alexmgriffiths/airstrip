import { useState } from 'react'
import type { Invite, WorkspaceMember, WorkspaceRole } from '../../api/types'
import { useFlag } from '../../lib/features'
import { roleHints } from '../../lib/roles'
import { dateTime, relativeTime } from '../../lib/time'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { CopyButton } from '../../ui/Actions/CopyButton'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { Drawer } from '../../ui/Drawer/Drawer'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Field } from '../../ui/Form/Field'
import { Input } from '../../ui/Form/Input'
import { RadioGroup } from '../../ui/Form/RadioGroup'
import { Select } from '../../ui/Form/Input'
import { Avatar } from '../../ui/Identity/Identity'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import { Table } from '../../ui/Table/Table'
import './Workspace.css'

/**
 * Everyone in the workspace. Admins change roles, owners grant Owner and
 * remove people, and anyone can leave. A workspace always keeps at least one
 * owner: the last one cannot be demoted, and leaving hands the workspace to
 * the longest-standing admin.
 */
export function MembersCard({
  members,
  loading,
  error,
  meId,
  myRole,
  onRole,
  onRemove,
  onInvite,
}: {
  members: WorkspaceMember[] | null
  loading?: boolean
  error?: string | null
  meId: string
  myRole: WorkspaceRole
  onRole: (m: WorkspaceMember, role: WorkspaceRole) => Promise<void>
  onRemove: (m: WorkspaceMember) => Promise<void>
  onInvite: () => void
}) {
  const admin = myRole !== 'member'
  const owner = myRole === 'owner'
  const invitesFlag = useFlag('workspace-invites')
  const owners = members?.filter((m) => m.role === 'owner').length ?? 0
  // Who the workspace goes to when its last owner leaves: the admin who has been here longest.
  const heir = [...(members ?? [])].filter((m) => m.role === 'admin').sort((a, b) => a.joinedAt.localeCompare(b.joinedAt))[0]
  return (
    <Card id="members" className="settings-card">
      <CardHeader
        title="Members"
        description="Who is in this workspace and what they can do. Members deploy and manage apps; admins also change settings, repositories and people; owners can do everything. A workspace always keeps at least one owner."
        actions={
          admin && invitesFlag && (
            <Button variant="primary" size="sm" onClick={onInvite}>
              Invite
            </Button>
          )
        }
      />
      {error && (
        <CardBody>
          <ErrorNote>{error}</ErrorNote>
        </CardBody>
      )}
      {loading && !members && (
        <CardBody>
          <SkeletonTable rows={3} cols={3} />
        </CardBody>
      )}
      {members && (
        <Table>
          <thead>
            <tr>
              <th>Person</th>
              <th>Role</th>
              <th>Joined</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {members.map((m) => {
              const isMe = m.userId === meId
              const lastOwner = m.role === 'owner' && owners === 1
              const canChangeRole = admin && !lastOwner && (owner || m.role !== 'owner')
              return (
                <tr key={m.userId}>
                  <td>
                    <span className="member">
                      <Avatar name={m.name || m.login} />
                      <span className="member__text">
                        <span className="member__name">
                          {m.name || m.login}
                          {isMe && <span className="dim"> (you)</span>}
                        </span>
                        <span className="member__email">{m.email}</span>
                      </span>
                    </span>
                  </td>
                  <td>
                    {canChangeRole ? (
                      <Select aria-label={`Role of ${m.login}`} value={m.role} onChange={(e) => void onRole(m, e.target.value as WorkspaceRole)} style={{ width: 130 }}>
                        <option value="member">Member</option>
                        <option value="admin">Admin</option>
                        {owner && <option value="owner">Owner</option>}
                      </Select>
                    ) : (
                      <Chip tone={m.role === 'owner' ? 'accent' : m.role === 'admin' ? 'info' : 'neutral'} title={lastOwner ? 'The last owner cannot be demoted.' : undefined}>
                        {m.role}
                      </Chip>
                    )}
                  </td>
                  <td className="small muted" title={dateTime(m.joinedAt)}>
                    {relativeTime(m.joinedAt)}
                  </td>
                  <td className="is-right">
                    {isMe ? (
                      lastOwner && !heir ? (
                        <span className="small dim" title="Make someone else an owner or an admin first, so there is somebody to hand the workspace to.">
                          Last owner
                        </span>
                      ) : (
                        <ConfirmButton
                          label="Leave"
                          variant="ghost"
                          question={
                            lastOwner && heir
                              ? `Leave this workspace? You are its last owner, so ownership passes to ${heir.name || heir.login}, the longest-standing admin.`
                              : 'Leave this workspace?'
                          }
                          onConfirm={() => onRemove(m)}
                        />
                      )
                    ) : owner && !lastOwner ? (
                      <ConfirmButton label="Remove" variant="ghost" question={`Remove ${m.login}?`} onConfirm={() => onRemove(m)} />
                    ) : null}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </Table>
      )}
    </Card>
  )
}

/**
 * The invite drawer: an email, a role with one line each, and a link that
 * works once. The link is shown only here, so it comes with a Copy button.
 */
export function InviteDrawer({ open, onClose, myRole, onCreate }: { open: boolean; onClose: () => void; myRole: WorkspaceRole; onCreate: (email: string, role: WorkspaceRole) => Promise<Invite> }) {
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<WorkspaceRole>('member')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [made, setMade] = useState<Invite | null>(null)
  const close = () => {
    setEmail('')
    setRole('member')
    setError(null)
    setMade(null)
    onClose()
  }
  async function submit() {
    setBusy(true)
    setError(null)
    try {
      setMade(await onCreate(email.trim(), role))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not create the invite.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Drawer open={open} onClose={close} title="Invite someone" height="min(560px, 80vh)">
      {made ? (
        <div className="stack">
          <p>
            Send this link to <b>{made.email}</b>. They sign in with GitHub and join as {made.role === 'admin' ? 'an' : 'a'} <b>{made.role}</b>.
          </p>
          <div className="invite-link">
            <span className="invite-link__url mono">{made.url}</span>
            <CopyButton text={made.url ?? ''} />
          </div>
          <p className="small muted">The link works once and expires in 7 days. It is not shown again; make a new one if it is lost.</p>
          <div>
            <Button onClick={close}>Done</Button>
          </div>
        </div>
      ) : (
        <form
          className="stack invite-form"
          onSubmit={(e) => {
            e.preventDefault()
            void submit()
          }}
        >
          <Field label="Email" htmlFor="inv-email" hint="They sign in with GitHub; the email on that account has to match.">
            <Input id="inv-email" type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com" required autoFocus />
          </Field>
          <Field label="Role">
            <RadioGroup
              name="inv-role"
              ariaLabel="Role"
              value={role}
              onChange={setRole}
              options={[
                { value: 'member', label: 'Member', hint: roleHints.member },
                { value: 'admin', label: 'Admin', hint: roleHints.admin },
                { value: 'owner', label: 'Owner', hint: roleHints.owner, disabled: myRole !== 'owner' },
              ]}
            />
          </Field>
          {error && <ErrorNote>{error}</ErrorNote>}
          <div className="row" style={{ gap: 8 }}>
            <Button type="submit" variant="primary" loading={busy} disabled={!email.trim()}>
              Create invite link
            </Button>
            <span className="small dim">Works once, expires in 7 days.</span>
          </div>
        </form>
      )}
    </Drawer>
  )
}

/** Invitations that nobody has accepted yet. */
export function PendingInvitesCard({ invites, loading, error, onRevoke }: { invites: Invite[] | null; loading?: boolean; error?: string | null; onRevoke: (i: Invite) => Promise<void> }) {
  return (
    <Card id="invites" className="settings-card">
      <CardHeader title="Pending invites" description="Links that have not been used yet. Revoking one stops it working." />
      {error && (
        <CardBody>
          <ErrorNote>{error}</ErrorNote>
        </CardBody>
      )}
      {loading && !invites && (
        <CardBody>
          <SkeletonTable rows={1} cols={4} />
        </CardBody>
      )}
      {invites && invites.length === 0 && (
        <CardBody>
          <p className="dim small">No open invitations.</p>
        </CardBody>
      )}
      {invites && invites.length > 0 && (
        <Table>
          <thead>
            <tr>
              <th>Email</th>
              <th>Role</th>
              <th>Invited by</th>
              <th>Expires</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {invites.map((i) => (
              <tr key={i.id}>
                <td className="is-key">{i.email}</td>
                <td>
                  <Chip>{i.role}</Chip>
                </td>
                <td className="small muted">{i.invitedBy}</td>
                <td className="small muted" title={dateTime(i.expiresAt)}>
                  {relativeTime(i.expiresAt)}
                </td>
                <td className="is-right">
                  <ConfirmButton label="Revoke" variant="ghost" question="Stop this link working?" onConfirm={() => onRevoke(i)} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  )
}
