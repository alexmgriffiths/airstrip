import { useBooleanFlagValue } from '@openfeature/react-sdk'
import { InMemoryProvider, OpenFeature } from '@openfeature/web-sdk'
import type { Meta, User } from '../api/types'
import type { FlagKey } from './flagKeys'

/**
 * Feature flags, served through OpenFeature. The API hands the UI plain
 * booleans: `features` on GET /api/v1/meta (the same for everyone) and on
 * GET /api/v1/me (decided per person and workspace, and winning over meta).
 * They feed an in-memory provider, so any screen can ask `useFlag('...')`
 * and re-render when `/me` is loaded again. Nothing here talks to a flag
 * service: the control plane decides, this only reads.
 *
 * Every flag hides a piece of UI when it is off; the code behind it stays.
 */
export type { FlagKey } from './flagKeys'
export { defaultFeatures, flagKeys, flagLabels } from './flagKeys'

const provider = new InMemoryProvider({})
let installed = false

type FlagConfiguration = Parameters<InMemoryProvider['putConfiguration']>[0]

function toConfiguration(features: Record<string, boolean>): FlagConfiguration {
  const out: FlagConfiguration = {}
  for (const [key, on] of Object.entries(features)) {
    out[key] = { variants: { on: true, off: false }, defaultVariant: on ? 'on' : 'off', disabled: false }
  }
  return out
}

/**
 * Serve these booleans to every `useFlag` from now on. Called by the session
 * once meta and /me have answered, and again whenever /me is replaced.
 * `/me` wins over meta for a key both name.
 */
export async function applyFeatures(features: Record<string, boolean>, context: { userId?: string; workspaceId?: string } = {}): Promise<void> {
  await provider.putConfiguration(toConfiguration(features))
  if (!installed) {
    installed = true
    await OpenFeature.setProviderAndWait(provider)
  }
  await OpenFeature.setContext({
    ...(context.userId ? { targetingKey: context.userId } : {}),
    ...(context.workspaceId ? { workspaceId: context.workspaceId } : {}),
  })
}

/** The flags a session sees: meta's, overridden by the person's. */
export function sessionFeatures(meta: Meta, me: User | null): Record<string, boolean> {
  return { ...(meta.features ?? {}), ...(me?.features ?? {}) }
}

/** True when the flag is on for this person and workspace; `fallback` until the provider has answered, or for an unknown key. */
export function useFlag(key: FlagKey, fallback = false): boolean {
  return useBooleanFlagValue(key, fallback)
}
