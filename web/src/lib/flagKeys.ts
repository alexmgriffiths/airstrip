// The flag keys and their defaults, with no imports: the mock API (which runs
// inside the Vite server) and the fixtures read this file too.

/** Every flag the UI knows. Each hides a piece of UI when it is off; the code behind it stays. */
export type FlagKey = 'app-sign-in-gating' | 'custom-domains' | 'reliable-tier' | 'workspace-invites' | 'scheduled-jobs'

export const flagKeys: FlagKey[] = ['app-sign-in-gating', 'custom-domains', 'reliable-tier', 'workspace-invites', 'scheduled-jobs']

/** What each flag is for, in the words the README and Storybook use. */
export const flagLabels: Record<FlagKey, string> = {
  'app-sign-in-gating': 'Sign-in in front of apps: the switch, the Sign-in settings section, the chips',
  'custom-domains': 'The Domains section in app Settings',
  'reliable-tier': 'The Standard / Reliable tier control',
  'workspace-invites': 'Inviting people to a workspace',
  'scheduled-jobs': 'The Jobs tab and the scheduled-job kind in the wizard',
}

/** What Storybook and the mock start from: everything on but sign-in gating. */
export const defaultFeatures: Record<FlagKey, boolean> = {
  'app-sign-in-gating': false,
  'custom-domains': true,
  'reliable-tier': true,
  'workspace-invites': true,
  'scheduled-jobs': true,
}
