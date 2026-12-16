import { useCallback, useState } from 'react'
import { api } from '../api/client'
import type { Billing, GitHubStatus } from '../api/types'
import { usePoll } from './usePoll'

export type Onboarding = {
  loading: boolean
  error: string | null
  github: GitHubStatus | null
  billing: Billing | null
  /** No GitHub App installation reaches this workspace yet. */
  githubUnmet: boolean
  /** Stripe is set up here and the workspace has no card. */
  billingUnmet: boolean
  unmet: boolean
  /** The welcome flow was closed once everything was met (per workspace, this browser). */
  dismissed: boolean
  dismiss: () => void
  reload: () => Promise<void>
}

const key = (workspaceId: string) => `onboarding-done:${workspaceId}`

function readDismissed(workspaceId: string): boolean {
  try {
    return localStorage.getItem(key(workspaceId)) === '1'
  } catch {
    return false
  }
}

/**
 * What the welcome flow needs: is the GitHub App installed for this
 * workspace, and is there a card when the platform bills. Both are cheap
 * reads, so pages that route on them (the board, the wizard) call this too.
 */
export function useOnboarding(workspaceId: string): Onboarding {
  const poll = usePoll(() => Promise.all([api.workspaceGithub('/welcome'), api.billing()]), { deps: [workspaceId] })
  const [dismissed, setDismissed] = useState(() => readDismissed(workspaceId))
  // Re-read the flag for a different workspace during render, so no stale answer shows for it.
  const [seen, setSeen] = useState(workspaceId)
  if (seen !== workspaceId) {
    setSeen(workspaceId)
    setDismissed(readDismissed(workspaceId))
  }

  const github = poll.data?.[0] ?? null
  const billing = poll.data?.[1] ?? null
  const githubUnmet = !!github && github.installations.length === 0
  const billingUnmet = !!billing && billing.configured && billing.status === 'no_card'
  const dismiss = useCallback(() => {
    try {
      localStorage.setItem(key(workspaceId), '1')
    } catch {
      /* private mode; the flow shows again next time */
    }
    setDismissed(true)
  }, [workspaceId])

  return { loading: poll.loading || (poll.data === null && !poll.error), error: poll.error, github, billing, githubUnmet, billingUnmet, unmet: githubUnmet || billingUnmet, dismissed, dismiss, reload: poll.reload }
}
