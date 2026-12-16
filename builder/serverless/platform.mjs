// The platform's handler: refuses requests that did not come through the
// edge (x-origin-verify), then hands the event to the adapter's handler,
// streaming or buffered. For the revalidation function it also loads the
// build's ISR tags into the table when the control plane asks; for the
// server function it answers the platform warmer's ping without touching
// the adapter, so a warm sandbox is all a ping costs.
import * as inner from './index.mjs'

const STREAMING = Symbol.for('aws.lambda.runtime.handler.streaming')
const innerHandler = inner.handler
const innerStreams = innerHandler && innerHandler[STREAMING] === 'response'
const secret = () => process.env.PLATFORM_ORIGIN_SECRET

function verified(event) {
  const s = secret()
  if (!s) return false // HTTP always fails closed; internal events are handled separately
  const h = event?.headers ?? {}
  return (h['x-origin-verify'] ?? h['X-Origin-Verify']) === s
}

// seed writes the build's tag entries to the table. OpenNext's
// dynamodb-cache.json already holds DynamoDB attribute values
// ({tag: {S}, path: {S}, revalidatedAt: {N}}), so the items go in as they
// are, 25 per batch, which is what BatchWriteItem allows.
export async function seed(items, write) {
  const table = process.env.CACHE_DYNAMO_TABLE
  if (!table) throw new Error('CACHE_DYNAMO_TABLE is not set')
  write = write ?? (await dynamoWriter())
  for (let i = 0; i < items.length; i += 25) {
    let pending = items.slice(i, i + 25).map((it) => ({ PutRequest: { Item: it } }))
    for (let attempt = 0; pending.length && attempt < 8; attempt++) {
      const result = await write(table, pending)
      pending = result?.UnprocessedItems?.[table] ?? []
      if (pending.length) await new Promise((resolve) => setTimeout(resolve, 50 * 2 ** attempt))
    }
    if (pending.length) throw new Error('ISR tag seed remained throttled')
  }
  return { seeded: items.length }
}

// dynamoWriter is the real BatchWriteItem; the SDK comes from the runtime.
async function dynamoWriter() {
  const { DynamoDBClient, BatchWriteItemCommand } = await import('@aws-sdk/client-dynamodb')
  const db = new DynamoDBClient({})
  return (table, batch) => db.send(new BatchWriteItemCommand({ RequestItems: { [table]: batch } }))
}

const forbidden = { statusCode: 403, headers: { 'content-type': 'text/plain' }, body: 'forbidden' }

const httpHandler = awslambda.streamifyResponse(async (event, responseStream, context) => {
  if (event && event.platformWarm) {
    // The init module already ran: this sandbox is warm. Nothing else to do.
    responseStream.write(JSON.stringify({ warm: true }))
    responseStream.end()
    return
  }
  if (event && Array.isArray(event.platformSeed)) {
    const res = await seed(event.platformSeed)
    responseStream.write(JSON.stringify(res))
    responseStream.end()
    return
  }
  if (event && event.requestContext && !verified(event)) {
    const s = awslambda.HttpResponseStream.from(responseStream, forbidden)
    s.write(forbidden.body)
    s.end()
    return
  }
  if (innerStreams) {
    return innerHandler(event, responseStream, context)
  }
  const res = await innerHandler(event, context)
  if (res && typeof res === 'object' && 'statusCode' in res) {
    const s = awslambda.HttpResponseStream.from(responseStream, { statusCode: res.statusCode, headers: res.headers ?? {}, cookies: res.cookies })
    if (res.body) s.write(res.isBase64Encoded ? Buffer.from(res.body, 'base64') : res.body)
    s.end()
    return
  }
  responseStream.write(res === undefined ? '' : JSON.stringify(res))
  responseStream.end()
})

// Event source mappings need a buffered JSON response to acknowledge records.
export const handler = ['revalidation', 'warmer'].includes(process.env.PLATFORM_FUNCTION_KIND)
  ? async (event, context) => {
      if (Array.isArray(event?.platformSeed)) return seed(event.platformSeed)
      if (Array.isArray(event?.Records)) return (await import('./platform-revalidation.mjs')).revalidate(event)
      return innerHandler(event, context)
    }
  : httpHandler
