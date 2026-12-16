import type { User } from '../../api/types'
import { useProduct } from '../../lib/product'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../../ui/Card/Card'
import { ErrorNote } from '../../ui/Feedback/Feedback'
import { Avatar } from '../../ui/Identity/Identity'
import { KeyValue } from '../../ui/Table/Table'
import './Account.css'

/** Who you are signed in as, and how you signed in. Nothing here is editable: GitHub owns it. */
export function IdentityCard({ me }: { me: User }) {
  const { name } = useProduct()
  return (
    <Card id="identity" className="settings-card">
      <CardHeader title="Your account" description={`The GitHub account you signed in with. ${name} reads your name, login and email from GitHub; change them there and they follow on your next sign-in.`} />
      <CardBody className="stack">
        <div className="account-who">
          <Avatar name={me.name || me.login} size={40} />
          <span className="account-who__text">
            <span className="account-who__name">{me.name || me.login}</span>
            <span className="account-who__email">{me.email}</span>
          </span>
        </div>
        <KeyValue
          items={[
            { key: 'GitHub login', value: me.login },
            { key: 'Email', value: me.email },
            { key: 'Sign-in method', value: 'GitHub' },
            ...(me.operator ? [{ key: 'Platform role', value: 'Operator' }] : []),
          ]}
        />
      </CardBody>
      <CardFooter note="Your workspaces, and who is in them, live in Workspace settings.">
        <Button size="sm" variant="ghost" href={`https://github.com/${me.login}`} target="_blank" rel="noreferrer">
          Open GitHub profile ↗
        </Button>
      </CardFooter>
    </Card>
  )
}

/** One workspace that has to be handed over before the account can go. */
export type BlockingWorkspace = { name: string; onOpen?: () => void | Promise<void> }

/**
 * Closing the account for good, after typing the GitHub login. The control
 * plane refuses while the person is the only owner of a workspace that still
 * has apps, and names those workspaces: `blocking` lists them so each one can
 * be opened and handed over.
 */
export function CloseAccountCard({
  me,
  error,
  blocking,
  onClose,
}: {
  me: User
  /** What the control plane said when it refused. */
  error?: string | null
  /** The workspaces a 409 named, in the order it named them. */
  blocking?: BlockingWorkspace[]
  onClose: () => Promise<void>
}) {
  return (
    <Card id="close" tone="danger" className="settings-card">
      <CardHeader
        title="Close account"
        description="Removes you from every workspace you are in and deletes your account. Workspaces you own on your own, with apps still in them, have to be handed to another owner or deleted first."
      />
      <CardBody className="stack stack--sm">
        <p className="small muted">Signing in again afterwards makes a new, empty account.</p>
        {error && <ErrorNote>{error}</ErrorNote>}
        {blocking && blocking.length > 0 && (
          <div className="stack stack--sm">
            <p className="small">Hand these over in Members, or delete them:</p>
            <ul className="account-blocking">
              {blocking.map((w) => (
                <li key={w.name}>
                  {w.onOpen ? (
                    <button type="button" className="account-blocking__link" onClick={() => void w.onOpen?.()}>
                      {w.name}
                    </button>
                  ) : (
                    w.name
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </CardBody>
      <CardFooter tone="danger" note="This cannot be undone.">
        <ConfirmButton label="Close account" variant="danger" question="Close this account for good?" confirmWord={me.login} onConfirm={onClose} />
      </CardFooter>
    </Card>
  )
}
