package stacks

import (
	"os/exec"
	"strings"
	"testing"
)

// Execute the actual CloudFront source with a fake KVS/origin API. These
// requests used to be misrouted by trailing-slash/extension heuristics.
func TestEdgeRoutes(t *testing.T) {
	for _, kind := range []string{"static", "server"} {
		t.Run(kind, func(t *testing.T) {
			source := strings.Replace(edgeFunctionSource("test", kind), "import cf from 'cloudfront';", "", 1)
			script := `const assert=require('node:assert/strict');
let entry={v:2,d:'release-two',a:'demo/build-two',m:'spa',s:'new.lambda-url.on.aws',i:'image.lambda-url.on.aws',k:'app-secret'};
let keys=new Set(['f:demo/build-two/favicon.ico','f:demo/_immutable/_next/static/old-hash.js']);
let origin;
const cf={kvs:()=>({get:async k=>k==='app.example'?JSON.stringify(entry):keys.has(k)?'1':Promise.reject()}),selectRequestOriginById:id=>origin=id,updateRequestOrigin:o=>origin=o.domainName};
` + source + `
async function request(uri,method='GET'){origin='default';return handler({request:{uri,method,headers:{host:{value:'app.example'},'x-origin-verify':{value:'forged'},rsc:{value:'1'},'next-router-prefetch':{value:'1'}}}})}
(async()=>{
 for(const path of ['/../other-app/index.html','/%2e%2e/other-app/index.html','/bad%encoding'])assert.equal((await request(path)).statusCode,404);
 if(KIND==='static'){
  for(const path of ['/dashboard/','/users/jane.doe'])assert.equal((await request(path)).uri,'/demo/build-two/site/index.html');
  assert.equal((await request('/favicon.ico')).uri,'/demo/build-two/site/favicon.ico');
 }else{
  for(const path of ['/sitemap.xml','/api/report.pdf','/assets/dynamic.js']){assert.equal((await request(path)).uri,path);assert.equal(origin,entry.s)}
  let r=await request('/isr');assert.equal(r.headers['x-origin-verify'].value,entry.k);assert.equal(r.headers['x-airstrip-release'].value,'release-two');assert.equal(r.headers.rsc.value,'1');
  await request('/_next/image');assert.equal(origin,entry.i);
  await request('/_next/image-custom');assert.equal(origin,entry.s);
  await request('/favicon.ico');assert.equal(origin,'assets');
 }
 assert.equal((await request('/_next/static/old-hash.js')).uri,'/demo/_immutable/_next/static/old-hash.js');
 entry.a='demo/build-three';assert.equal((await request('/_next/static/old-hash.js')).uri,'/demo/_immutable/_next/static/old-hash.js');
 entry.paused=true;assert.equal((await request('/')).statusCode,503);
})().catch(e=>{console.error(e);process.exitCode=1});`
			cmd := exec.Command("node", "-e", script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
