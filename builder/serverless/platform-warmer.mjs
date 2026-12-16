// The platform's warmer: the reliable tier's "one copy kept warm". Every
// five minutes (an EventBridge schedule in the app's stack) it invokes the
// server function CONCURRENCY times at once with a ping the platform
// wrapper answers itself, so each ping costs a sandbox and nothing else.
// The same file serves every adapter; it is packaged as the warmer
// function's index.mjs behind platform.mjs.
import { LambdaClient, InvokeCommand } from '@aws-sdk/client-lambda'

const lambda = new LambdaClient({})

export async function handler() {
  const name = process.env.FUNCTION_NAME
  const n = Math.max(1, Number(process.env.CONCURRENCY ?? '1') || 1)
  if (!name) throw new Error('FUNCTION_NAME is not set')
  const payload = Buffer.from(JSON.stringify({ platformWarm: true }))
  const results = await Promise.allSettled(
    Array.from({ length: n }, () => lambda.send(new InvokeCommand({ FunctionName: name, Payload: payload }))),
  )
  const warmed = results.filter((r) => r.status === 'fulfilled' && !r.value.FunctionError).length
  return { function: name, requested: n, warmed }
}
