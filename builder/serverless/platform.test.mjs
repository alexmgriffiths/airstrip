// Run with: node --test builder/serverless
//
// platform.mjs imports the adapter's ./index.mjs and expects the Lambda
// runtime's `awslambda` global, so each case copies the wrapper next to a
// stub handler in a temporary directory and provides the global.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, writeFileSync, copyFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, dirname } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))

class FakeStream {
  constructor() { this.chunks = []; this.ended = false; this.meta = null }
  write(c) { this.chunks.push(Buffer.isBuffer(c) ? c.toString() : String(c)) }
  end() { this.ended = true }
  get body() { return this.chunks.join('') }
}

globalThis.awslambda = {
  streamifyResponse: (fn) => fn,
  HttpResponseStream: { from: (stream, meta) => { stream.meta = meta; return stream } },
}

async function load(indexSource) {
  const dir = mkdtempSync(join(tmpdir(), 'platform-'))
  writeFileSync(join(dir, 'index.mjs'), indexSource)
  copyFileSync(join(here, 'platform.mjs'), join(dir, 'platform.mjs'))
  return import(pathToFileURL(join(dir, 'platform.mjs')).href)
}

const buffered = `export async function handler(event) { return { statusCode: 200, headers: { 'content-type': 'text/plain' }, body: 'hello ' + (event.rawPath ?? '') } }`
const streaming = `const S = Symbol.for('aws.lambda.runtime.handler.streaming')
export async function handler(event, stream) { stream.write('streamed'); stream.end() }
handler[S] = 'response'`

test('the warmer ping is answered without the adapter', async () => {
  const { handler } = await load(`export async function handler() { throw new Error('adapter should not run') }`)
  const s = new FakeStream()
  await handler({ platformWarm: true }, s, {})
  assert.equal(s.body, JSON.stringify({ warm: true }))
  assert.ok(s.ended)
})

test('a request that did not come through the edge is refused', async () => {
  process.env.PLATFORM_ORIGIN_SECRET = 'shh'
  const { handler } = await load(buffered)
  const s = new FakeStream()
  await handler({ requestContext: { http: { method: 'GET' } }, headers: {} }, s, {})
  assert.equal(s.meta.statusCode, 403)
  const ok = new FakeStream()
  await handler({ requestContext: { http: { method: 'GET' } }, headers: { 'x-origin-verify': 'shh' }, rawPath: '/x' }, ok, {})
  assert.equal(ok.meta.statusCode, 200)
  assert.equal(ok.body, 'hello /x')
  delete process.env.PLATFORM_ORIGIN_SECRET
})

test('a buffered adapter response is written through the stream, base64 decoded', async () => {
  const { handler } = await load(`export async function handler() { return { statusCode: 201, headers: { h: '1' }, cookies: ['a=b'], isBase64Encoded: true, body: Buffer.from('bytes').toString('base64') } }`)
  const s = new FakeStream()
  process.env.PLATFORM_ORIGIN_SECRET = 'own-key'
  await handler({ requestContext: {}, headers: { 'x-origin-verify': 'own-key' } }, s, {})
  delete process.env.PLATFORM_ORIGIN_SECRET
  assert.deepEqual(s.meta, { statusCode: 201, headers: { h: '1' }, cookies: ['a=b'] })
  assert.equal(s.body, 'bytes')
})

test('a streaming adapter gets the stream itself', async () => {
  const { handler } = await load(streaming)
  const s = new FakeStream()
  process.env.PLATFORM_ORIGIN_SECRET = 'own-key'
  await handler({ requestContext: {}, headers: { 'x-origin-verify': 'own-key' } }, s, {})
  delete process.env.PLATFORM_ORIGIN_SECRET
  assert.equal(s.body, 'streamed')
  assert.equal(s.meta, null)
})

test('the seed writes OpenNext tag items as they are, 25 per batch', async () => {
  process.env.CACHE_DYNAMO_TABLE = 'tags'
  const { seed } = await load(buffered)
  const items = Array.from({ length: 30 }, (_, i) => ({ tag: { S: `build/t${i}` }, path: { S: `build/p${i}` }, revalidatedAt: { N: '1' } }))
  const sent = []
  const res = await seed(items, async (table, batch) => { sent.push({ table, batch }) })
  assert.deepEqual(res, { seeded: 30 })
  assert.equal(sent.length, 2)
  assert.equal(sent[0].table, 'tags')
  assert.equal(sent[0].batch.length, 25)
  assert.equal(sent[1].batch.length, 5)
  // Already attribute values: no second layer of {S: ...}.
  assert.deepEqual(sent[0].batch[0].PutRequest.Item, items[0])
  delete process.env.CACHE_DYNAMO_TABLE
})

test('the seed refuses to run without a table', async () => {
  delete process.env.CACHE_DYNAMO_TABLE
  const { seed } = await load(buffered)
  await assert.rejects(() => seed([{ tag: { S: 'x' } }], async () => {}), /CACHE_DYNAMO_TABLE/)
})

 test('HTTP cannot bypass verification when the key is absent or belongs to another app', async () => {
 const {handler}=await load(buffered)
 for (const secret of ['', 'my-app']) {
 process.env.PLATFORM_ORIGIN_SECRET=secret
 const stream=new FakeStream()
 await handler({requestContext:{},headers:{'x-origin-verify':'another-app'}},stream,{})
 assert.equal(stream.meta.statusCode,403)
 }
 delete process.env.PLATFORM_ORIGIN_SECRET
 })
