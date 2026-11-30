const assert=require('node:assert/strict');
const {spawnSync}=require('node:child_process');
if(!process.env.STEP6_ENTRY_URL){
 const run=spawnSync('go',['test','.','-run','^TestStep6EntryBrowserIntegration$','-count=1','-timeout=90s','-v'],{encoding:'utf8',env:{...process.env,REVIEW_BROWSER_NODE:process.execPath},timeout:100000});
 process.stdout.write(run.stdout||'');process.stderr.write(run.stderr||'');process.exit(run.status===0?0:run.status||1);
}
const {chromium}=require('playwright');
(async()=>{const browser=await chromium.launch({headless:true});try{
 const page=await browser.newPage(),origin=process.env.STEP6_ENTRY_URL,errors=[];
 page.on('pageerror',e=>errors.push(e.message));
 await page.route('**/*',r=>r.request().url().startsWith(origin+'/')?r.continue():r.abort());
 await page.goto(origin+'/lineuparr');
 await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length>0);
 assert.deepEqual(errors,[],'complete served startup script');
 const counts=()=>page.evaluate(async()=>{const r=await fetch('/fixture-counts');return r.json()});
 let before=await counts();assert.equal(before.scores,0);assert.equal(before.sideEffects,0);assert.equal(before.dirty,0);
 await page.evaluate(()=>loadWorkflowStatus());
 assert.equal((await counts()).reads,before.reads,'idle heartbeat requested full review');
 if(!await page.locator('#dispatch-panel').evaluate(el=>el.open)) await page.locator('#dispatch-panel > summary').click();
 const reloaded=page.waitForResponse(r=>r.url().includes('/dispatcharr/review')&&r.request().method()==='GET');
 await page.locator('#match-reload').click();await reloaded;
 const after=await counts();assert.ok(after.reads>before.reads);assert.equal(after.scores,0);assert.equal(after.sideEffects,0);assert.equal(after.dirty,0);
 assert.deepEqual(errors,[]);console.log('SERVED_STEP6_ENTRY_COMPLETE: real /lineuparr startup, heartbeat and Reload review were observational');
}finally{await browser.close()}})().catch(e=>{console.error(e);process.exitCode=1});
