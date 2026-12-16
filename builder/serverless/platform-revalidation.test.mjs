import { test } from 'node:test'
import assert from 'node:assert/strict'
import { revalidate } from './platform-revalidation.mjs'

test('revalidation reaches its qualified release and carries its own origin key', async () => {
 const requests=[]
 const result=await revalidate({Records:[{messageId:'1',body:JSON.stringify({host:'new-release.example',url:'/old-page'})}]},{endpoint:'https://old-release.example/',secret:'own-key',previewModeId:'preview',request:async(url,init)=>{requests.push({url:String(url),init});return new Response(null,{status:200,headers:{'x-nextjs-cache':'REVALIDATED'}})}})
 assert.deepEqual(result,{batchItemFailures:[]})
 assert.equal(requests[0].url,'https://old-release.example/old-page')
 assert.equal(requests[0].init.headers['x-origin-verify'],'own-key')
 assert.equal(requests[0].init.headers['x-prerender-revalidate'],'preview')
})
test('a failed FIFO item retries itself and later records without sending to an injected host',async()=>{
 let calls=0
 const result=await revalidate({Records:[{messageId:'bad',body:JSON.stringify({url:'//attacker.example/'})},{messageId:'later',body:JSON.stringify({url:'/ok'})}]},{endpoint:'https://release.example/',secret:'key',previewModeId:'preview',request:async()=>{calls++;throw Error('unreachable')}})
 assert.equal(calls,0)
 assert.deepEqual(result,{batchItemFailures:[{itemIdentifier:'bad'},{itemIdentifier:'later'}]})
})
