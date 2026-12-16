import { createContext, useContext } from 'react'
import type { Meta, User } from '../api/types'
import { fallbackMeta } from './meta'

export type Session = {
  me: User
  meta: Meta
  signOut: () => Promise<void>
  /** Replace the signed-in user, e.g. with the answer of PUT /me/workspace. */
  setMe: (me: User) => void
  /** Ask the API for /me again (after accepting an invite, or when a role changed elsewhere). */
  refresh: () => Promise<void>
}

export const SessionContext = createContext<Session | null>(null)

/** Meta for pages that render before or without a session (the invite page). */
export const MetaContext = createContext<Meta | null>(null)

/** The session if someone is signed in, null otherwise. Only for pages rendered with `anonymousOk`. */
export function useSessionMaybe(): Session | null {
  return useContext(SessionContext)
}

export function useMeta(): Meta {
  return useContext(MetaContext) ?? fallbackMeta
}
