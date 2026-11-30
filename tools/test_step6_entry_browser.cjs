const assert=require('node:assert/strict');
const {spawnSync}=require('node:child_process');
if(!process.env.STEP6_ENTRY_URL){
 const run=spawnSync('go',['test','.','-run','^TestStep6(Entry|LastChoice)BrowserIntegration$','-count=1','-timeout=90s','-v'],{encoding:'utf8',env:{...process.env,REVIEW_BROWSER_NODE:process.execPath},timeout:100000});
 process.stdout.write(run.stdout||'');process.stderr.write(run.stderr||'');process.exit(run.status===0?0:run.status||1);
}
const {chromium}=require('playwright');
(async()=>{const browser=await chromium.launch({headless:true});try{
 const page=await browser.newPage(),origin=process.env.STEP6_ENTRY_URL,errors=[];
 page.on('pageerror',e=>errors.push(e.message));
 const scenario=process.env.STEP6_ENTRY_SCENARIO;
 let choiceSent=false, acceptedComplete=false, outages=0;
 await page.route('**/*',async route=>{
  const request=route.request(), url=request.url();
  if(!url.startsWith(origin+'/')) return route.abort();
  if(request.method()==='POST' && url.endsWith('/dispatcharr/decision')) choiceSent=true;
  if(scenario==='off-page' && request.method()==='GET' && url.includes('/dispatcharr/review?')){
   const page=new URL(url);
   page.searchParams.set('limit',1);
   return route.continue({url:page.toString()});
  }
  if(!scenario || !choiceSent || request.method()!=='GET') return route.continue();
  if(url.endsWith('/dispatcharr/supplemental-impact')){
   if(scenario==='status-read' && !outages){
    outages++;
    return route.fulfill({status:503,body:'Temporary status error'});
   }
   const response=await route.fetch();
   if(response.ok() && (await response.json()).state==='complete') acceptedComplete=true;
   return route.fulfill({response});
  }
  if(acceptedComplete && url.includes('/dispatcharr/review?') &&
      (scenario==='result-read' && outages===0 || scenario==='result-read-unavailable' && outages<2)){
   outages++;
   return route.fulfill({status:503,body:'Temporary cached result error'});
  }
  return route.continue();
 });
 await page.goto(origin+'/lineuparr');
 await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length>0);
 assert.deepEqual(errors,[],'complete served startup script');
 const counts=()=>page.evaluate(async()=>{const r=await fetch('/fixture-counts');return r.json()});
 const waitCounts=async predicate=>{
  const deadline=Date.now()+6500;
  let actual;
  do {
   actual=await counts();
   if(predicate(actual)) return actual;
   await new Promise(resolve=>setTimeout(resolve,100));
  } while(Date.now()<deadline);
  assert.fail('Fixture counters did not settle: '+JSON.stringify(actual));
 };
 let before=await counts();assert.equal(before.scores,0);
 if(scenario){
  if(!await page.locator('#dispatch-panel').evaluate(el=>el.open)) await page.locator('#dispatch-panel > summary').click();
  const firstCard=page.locator('#match-list>.match-card');
  const firstKey=await firstCard.getAttribute('data-key');
  const decision=page.waitForResponse(r=>r.url().endsWith('/dispatcharr/decision') && r.request().method()==='POST');
  await firstCard.locator('.confirm-button').click();
  assert.equal((await decision).status(),200);
  const badge=page.locator('[data-step-state="6"]');
  const status=page.locator('#supplemental-impact-status');
  let serverStatus='complete', starts=1;
  if(scenario==='result-read-unavailable'){
   await page.waitForFunction(()=>document.querySelector('#supplemental-impact-status').textContent.includes('Review results could not be loaded'));
   assert.equal(await badge.textContent(),'Incomplete');
   assert.equal(await page.locator('#match-final-check').evaluate(el=>el.hidden),true);
   assert.equal(await page.locator('#match-reload').evaluate(el=>el.hidden),false);
  }else if(scenario==='off-page'){
   await waitCounts(state=>state.serverStatus==='waiting-cards');
   await page.waitForFunction(firstKey=>{
    const cards=document.querySelectorAll('#match-list>.match-card');
    return cards.length===1 && cards[0].dataset.key!==firstKey;
   },firstKey);
   serverStatus='waiting-cards'; starts=0;
  }else if(scenario==='undo'){
   await waitCounts(state=>state.starts===1);
   const history=page.locator('#decision-history');
   const panel=page.locator('#dispatch-panel');
   if(!await panel.evaluate(el=>el.open)) await panel.locator(':scope > summary').click();
   if(!await history.evaluate(el=>el.open)) await history.locator(':scope > summary').click();
   const undone=page.waitForResponse(r=>r.url().endsWith('/dispatcharr/decision') && r.request().method()==='DELETE');
   await history.getByRole('button',{name:'Undo',exact:true}).click();
   assert.equal((await undone).status(),200);
   await waitCounts(state=>state.serverStatus==='check-needed');
   await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length===1);
   serverStatus='check-needed';
  }else if(scenario==='inventory'){
   await page.waitForFunction(()=>document.querySelector('#supplemental-impact-status').textContent.includes('Refresh streams to rebuild'));
   assert.match(await status.textContent(),/Refresh streams/);
   serverStatus='refresh-required'; starts=0;
  }else{
   await page.waitForFunction(()=>document.querySelector('[data-step-state="6"]').textContent==='Complete',null,{timeout:6500});
   if(scenario==='workflow') starts=2;
  }
  if(serverStatus!=='complete'){
   assert.equal(await badge.textContent(),'Incomplete');
   assert.equal(await page.locator('#match-final-check').evaluate(el=>el.hidden),true);
  }
  const after=await counts();
  assert.equal(after.serverStatus,serverStatus);
  assert.equal(after.unresolved,false);
  assert.equal(after.decisions,1);
  assert.equal(after.finalPosts,0);
  assert.equal(after.fetches,before.fetches);
  assert.equal(after.scores,0);
  assert.equal(after.workflow,scenario==='workflow'?1:0);
  assert.equal(after.starts,starts);
  assert.equal(outages,scenario==='result-read-unavailable'?2:['status-read','result-read'].includes(scenario)?1:0);
  assert.deepEqual(errors,[]);
  console.log('SERVED_STEP6_LAST_CHOICE',scenario,JSON.stringify({...after,outages,extraFetches:after.fetches-before.fetches}));
  return;
 }
 assert.equal(before.scores,0);assert.equal(before.sideEffects,0);assert.equal(before.dirty,0);
 await page.evaluate(()=>loadWorkflowStatus());
 assert.equal((await counts()).reads,before.reads,'idle heartbeat requested full review');
 if(!await page.locator('#dispatch-panel').evaluate(el=>el.open)) await page.locator('#dispatch-panel > summary').click();
 const reloaded=page.waitForResponse(r=>r.url().includes('/dispatcharr/review')&&r.request().method()==='GET');
 await page.locator('#match-reload').click();await reloaded;
 const after=await counts();assert.ok(after.reads>before.reads);assert.equal(after.scores,0);assert.equal(after.sideEffects,0);assert.equal(after.dirty,0);
 assert.deepEqual(errors,[]);console.log('SERVED_STEP6_ENTRY_COMPLETE: real /lineuparr startup, heartbeat and Reload review were observational');
}finally{await browser.close()}})().catch(e=>{console.error(e);process.exitCode=1});
