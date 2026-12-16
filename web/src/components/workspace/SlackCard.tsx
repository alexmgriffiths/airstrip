import { useState } from 'react'
import { api, failure } from '../../api/client'
import { usePoll } from '../../lib/usePoll'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { Button } from '../../ui/Button/Button'
import { Card, CardBody, CardFooter, CardHeader } from '../../ui/Card/Card'
import { Chip } from '../../ui/Chip/Chip'
import { Field } from '../../ui/Form/Field'
import { Input } from '../../ui/Form/Input'
import { useToast } from '../../ui/Toast/Toast'

/** One Slack incoming webhook for the workspace. Write-only, like a variable. */
export function SlackCard() {
  const toast = useToast()
  const status = usePoll(api.workspaceNotifications)
  const [url, setUrl] = useState('')
  const [busy, setBusy] = useState<'save' | 'test' | 'remove' | null>(null)
  const run = async (what: 'save' | 'test' | 'remove', fn: () => Promise<void>, ok: string) => {
    setBusy(what)
    try {
      await fn()
      toast.notify(ok)
      setUrl('')
      await status.reload()
    } catch (e) {
      toast.fail(failure(e, 'That did not work.'))
    } finally {
      setBusy(null)
    }
  }
  const configured = !!status.data?.slackConfigured
  return (
    <Card id="notifications" className="settings-card">
      <CardHeader
        title="Deploy notifications"
        description="Every app in this workspace posts its deployments to one Slack channel: started, live, failed and rolled back. Apps can opt out in their Settings."
        actions={configured ? <Chip tone="ok">Slack connected</Chip> : <Chip>Not configured</Chip>}
      />
      <CardBody className="stack">
        <Field label="Slack incoming webhook URL" htmlFor="slack" hint="Create one in Slack under Apps → Incoming Webhooks. Stored encrypted; never shown again.">
          <Input id="slack" mono value={url} onChange={(e) => setUrl(e.target.value)} placeholder={configured ? 'Paste a new URL to replace the current one' : 'https://hooks.slack.com/services/…'} autoComplete="off" spellCheck={false} style={{ maxWidth: 520 }} />
        </Field>
      </CardBody>
      <CardFooter note={configured ? 'Send a test to confirm the channel.' : undefined}>
        {configured && (
          <ConfirmButton label="Remove" variant="ghost" question="Stop posting deployments to Slack?" onConfirm={() => run('remove', () => api.workspaceSetSlack('').then(() => {}), 'Slack notifications removed.')} />
        )}
        {configured && (
          <Button size="sm" loading={busy === 'test'} onClick={() => void run('test', api.workspaceTestSlack, 'Test sent. Check the channel.')}>
            Send a test
          </Button>
        )}
        <Button size="sm" variant="primary" disabled={!url.trim()} loading={busy === 'save'} onClick={() => void run('save', () => api.workspaceSetSlack(url.trim()).then(() => {}), 'Slack connected.')}>
          Save
        </Button>
      </CardFooter>
    </Card>
  )
}
