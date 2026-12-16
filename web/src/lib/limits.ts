import type { App, Meta, Tier, TierLimits } from '../api/types.ts'

/**
 * What each tier allows when meta has not answered yet (and in Storybook).
 * The API is the authority; these only keep the UI from showing nothing.
 */
export const fallbackTierLimits: Record<Tier, TierLimits> = {
  standard: { cpu: 512, memoryMb: 1024, replicas: 1, jobs: 3, dbConnections: 10, dbStorageGb: 2 },
  reliable: { cpu: 1024, memoryMb: 2048, replicas: 2, jobs: 10, dbConnections: 40, dbStorageGb: 10 },
}

/** The ceilings of one tier, from meta when it says. */
export function tierLimits(meta: Meta, tier: Tier): TierLimits {
  return meta.tierLimits?.[tier] ?? fallbackTierLimits[tier]
}

/**
 * The Reliable ceilings to offer this app, or null when there is nothing to
 * offer: the app is already Reliable.
 */
export function reliableLimits(meta: Meta, app: Pick<App, 'tier'>): TierLimits | null {
  return (app.tier ?? 'standard') === 'standard' ? tierLimits(meta, 'reliable') : null
}

/** "¼ vCPU", "½ vCPU", "1 vCPU": the same words the CPU control uses. */
export function cpuLabel(cpu: number): string {
  if (cpu <= 256) return '¼ vCPU'
  if (cpu <= 512) return '½ vCPU'
  return `${cpu / 1024} vCPU`
}

/** "512 MB", "1 GB", "2 GB". */
export function memoryLabel(mb: number): string {
  return mb < 1024 ? `${mb} MB` : `${mb / 1024} GB`
}

/** True once a control is at its tier's ceiling and cannot go higher on this tier. */
export function atCeiling(value: number, ceiling: number): boolean {
  return value >= ceiling
}
