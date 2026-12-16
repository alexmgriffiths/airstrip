export const CAP_MIN = 5
export const CAP_MAX = 500
export const CAP_DEFAULT = 25

/** "$25", or "$11.40" with cents. */
export const usd = (n: number, cents = false) => (cents ? `$${n.toFixed(2)}` : `$${Math.round(n)}`)

const usageUnits: Record<string, { label: string; divisor: number; unit: string }> = {
  build_seconds: { label: 'Build time', divisor: 60, unit: 'minutes' },
  function_requests: { label: 'Function requests', divisor: 1, unit: 'requests' },
  function_gb_seconds: { label: 'Function execution', divisor: 1, unit: 'GB-seconds' },
  transfer_bytes: { label: 'CDN response transfer', divisor: 1024 ** 3, unit: 'GiB' },
  storage_byte_seconds: { label: 'Object storage', divisor: 1024 ** 3 * 86400, unit: 'GiB-days' },
  job_vcpu_seconds: { label: 'Scheduled job CPU', divisor: 3600, unit: 'vCPU-hours' },
}

export function usageLabel(metric: string): string {
  if (metric.startsWith('compute/')) {
    const [, tier, cpu, memory] = metric.split('/')
    if (cpu === '0') return 'Reliable serverless warming'
    return `${tier === 'reliable' ? 'Reliable' : 'Standard'} compute · ${Number(cpu) / 1024} vCPU · ${Number(memory ?? Number(cpu) * 2) / 1024} GiB`
  }
  return usageUnits[metric]?.label ?? metric.replaceAll('_', ' ')
}

export function usageQuantity(metric: string, quantity: number): string {
  const spec = usageUnits[metric] ?? { divisor: metric.startsWith('compute/') ? 3600 : 1, unit: metric.startsWith('compute/') ? 'instance-hours' : 'units' }
  return `${(quantity / spec.divisor).toLocaleString(undefined, { maximumFractionDigits: 2 })} ${spec.unit}`
}

/** Plain words for a 402: what the control plane refused and where to fix it. */
export function billingRefusalText(reason: 'no_card' | 'capped'): string {
  return reason === 'no_card' ? 'Add a payment method first: this workspace has no card on file.' : 'This workspace reached its monthly cap. Raise it under Workspace settings → Billing to deploy again.'
}
