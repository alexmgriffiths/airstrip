// Runs before the function's handler module loads (NODE_OPTIONS=--import).
// Reads the app's variables and its own origin key from its SSM prefix, once per sandbox, and puts them in process.env. Secrets stay in
// SSM: the function's own configuration never carries a value.
import { SSMClient, GetParametersByPathCommand } from '@aws-sdk/client-ssm'

const prefix = process.env.PLATFORM_SSM_PREFIX

if (prefix) {
  const ssm = new SSMClient({})
  let token
  do {
    const out = await ssm.send(new GetParametersByPathCommand({ Path: prefix, WithDecryption: true, Recursive: false, NextToken: token }))
    for (const p of out.Parameters ?? []) {
      const key = p.Name.slice(prefix.length).replace(/^\//, '')
      if (key && !(key in process.env)) process.env[key] = p.Value
    }
    token = out.NextToken
  } while (token)
}
