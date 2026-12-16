import { readFile } from 'node:fs/promises'

// Queue records belong to this published version. The record's host is never
// trusted: it may be a custom domain that now points at a different release.
export async function revalidate(event, { endpoint, secret, previewModeId, request = fetch } = {}) {
  if (!endpoint) {
    const { LambdaClient, GetFunctionUrlConfigCommand } = await import('@aws-sdk/client-lambda')
    const name = process.env.PLATFORM_SERVER_FUNCTION
    if (!name?.includes(':')) throw new Error('Revalidation requires a qualified server function')
    const result = await new LambdaClient({}).send(new GetFunctionUrlConfigCommand({ FunctionName: name.slice(0, name.lastIndexOf(':')), Qualifier: name.slice(name.lastIndexOf(':') + 1) }))
    endpoint = result.FunctionUrl
  }
  secret ??= process.env.PLATFORM_ORIGIN_SECRET
  previewModeId ??= JSON.parse(await readFile('prerender-manifest.json', 'utf8')).preview.previewModeId
  if (!secret || !previewModeId) throw new Error('Revalidation configuration is incomplete')
  const base = new URL(endpoint)
  const failures = []
  // Preserve FIFO ordering by retrying this and every later record on failure.
  for (const [index, record] of event.Records.entries()) {
    try {
      const { url } = JSON.parse(record.body)
      if (typeof url !== 'string' || !url.startsWith('/') || url.startsWith('//') || url.includes('\\')) throw new Error('Invalid revalidation path')
      const target = new URL(url, base)
      if (target.origin !== base.origin) throw new Error('Invalid revalidation origin')
      const res = await request(target, { method: 'HEAD', redirect: 'manual', signal: AbortSignal.timeout(25000), headers: { 'x-origin-verify': secret, 'x-prerender-revalidate': previewModeId, 'x-isr': '1' } })
      await res.body?.cancel()
      if (![200, 307, 308, 404].includes(res.status) || res.headers.get('x-nextjs-cache') !== 'REVALIDATED') throw new Error('Revalidation failed')
    } catch {
      failures.push(...event.Records.slice(index).map((r) => ({ itemIdentifier: r.messageId })))
      break
    }
  }
  return { batchItemFailures: failures }
}
