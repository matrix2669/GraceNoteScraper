const fs=require('node:fs'),assert=require('node:assert/strict'),{spawnSync}=require('node:child_process');
let complete=false,failed=false;
const watchdog=setTimeout(()=>{console.error('REVIEW_PROGRESS_INCOMPLETE watchdog');process.exit(1)},process.env.REVIEW_PROGRESS_PROBE==='watchdog'?100:45000);watchdog.unref();
process.on('beforeExit',()=>{if(!complete&&!failed){console.error('REVIEW_PROGRESS_INCOMPLETE beforeExit');process.exitCode=1}});
if(process.env.REVIEW_PROGRESS_PROBE==='beforeExit'){}else if(process.env.REVIEW_PROGRESS_PROBE==='watchdog'){setInterval(()=>{},1000)}else{
const {chromium}=require('playwright');const html=fs.readFileSync('lineuparr.html','utf8');
const part=(a,b)=>{const i=html.indexOf(a),j=html.indexOf(b,i);assert.ok(i>=0&&j>i,a);return html.slice(i,j)};
const code=part('    async function loadMatchReview(', '    async function clearDecision(')+part('    async function clearDecision(', '    function setDispatchControls(')+part('    function setDispatchControls(', '    function showConfirmedMatches(')+part('    function invalidateDispatchReview(', '    async function loadDispatchConfig(')+part('    async function loadWorkflowStatus()', '    function renderGuidedWorkflow()')+part("    document.getElementById('match-reload').addEventListener(", "    els.dispatchRefresh.addEventListener(") +
 part('    let draftRequest =','    function renderAll(').replace('async function reloadDraft(', 'async function productionDraftReload(') +
 part('    let matchInputSignature =','    function renderSummary(');
(async()=>{const browser=await chromium.launch({headless:true,channel:process.env.PLAYWRIGHT_CHANNEL||undefined});try{
 const page=await browser.newPage();await page.route('**/*',r=>r.abort());page.on('pageerror',e=>{throw e});await page.setContent(html.replace(/<script>[\s\S]*?<\/script>/g,''));
 await page.evaluate(code=>{
 window.els={};for(const [key,id]of Object.entries({matchReview:'match-review',matchStreams:'match-streams',matchCandidates:'match-candidates',matchConfirmed:'match-confirmed',matchConfirmedJump:'match-confirmed-jump',matchDenied:'match-denied',matchList:'match-list',dispatchLoading:'dispatch-loading',matchStatus:'match-status',decisionList:'decision-list',decisionHistory:'decision-history',alternativeDialog:'match-alternative-dialog',alternativeList:'match-alternative-list',alternativeTitle:'match-alternative-title',alternativeHelp:'match-alternative-help',exportOpen:'export-open',dispatchURL:'dispatch-url',dispatchAuth:'dispatch-auth',dispatchUser:'dispatch-user',dispatchPassword:'dispatch-password',dispatchAPIKey:'dispatch-api-key',dispatchSave:'dispatch-save',dispatchRefresh:'dispatch-refresh',dispatchDisconnect:'dispatch-disconnect'}))els[key]=document.getElementById(id);
 Object.assign(window,{draft:{sourceFingerprint:'A',resetGeneration:0,channels:[{id:'channel',included:true}]},dispatchConfig:{configured:true},publishing:false,saving:false,pendingChannelSaves:0,pendingDecisions:new Set(),dispatchBusy:false,dispatchConnectionError:false,decisionRevision:0,dispatchReviewEpoch:0,matchReviewRequest:0,dispatchBusyRequest:0,workflowRemote:{dispatchConfig:{configured:true}},workflowProgress:{},workflowRefreshing:false,matchReviewLimit:100,decisionSaveQueue:Promise.resolve(),matchReconcileTimer:null,pendingAlternativeReviews:[],builderResetPending:false,localExportChanges:new Set(),messages:[],requests:[]});
 for(const name of ['renderGuidedWorkflow','scheduleWorkflowRefresh','renderSummary'])window[name]=()=>{};
 window.draftReloads=[];window.reloadDraft=async(...args)=>{draftReloads.push(args);return window.realDraftEnabled ? productionDraftReload(...args) : true};window.refreshResetRecovery=async()=>{};window.renderAll=(_,reconcile)=>invalidateChangedMatchInputs(reconcile);window.showMessage=(text,error)=>messages.push({text,error});window.emptyMessage=text=>{const p=document.createElement('p');p.textContent=text;return p};
 window.api=(path,options)=>new Promise((resolve,reject)=>requests.push({path,options,resolve,reject}));window.optionalAPI=async(path,options)=>{try{return await api(path,options)}catch{return null}};
 window.candidate=(key,origin)=>({key,origin,channelId:'channel',reviewKind:origin?'inclusion':'qualified',alias:key,streamNames:[key],streamCount:1,minimumScore:100,maximumScore:100,channelNumber:'1',channelName:'Fixture',reasons:[],alternatives:[]});
 window.review=(candidates=[],count=candidates.length,state='running')=>({operationScope:'scope',decisionTokens:Object.fromEntries(candidates.map(c=>[c.key,'op-'+c.key])),reviewStatus:'current',streamCount:10,candidateCount:count,candidateStreamCount:count,confirmedCount:0,deniedCount:0,candidates,decisions:[],supplemental:{complete:true,candidateCount:0,candidates:[]},supplementalMerged:true,supplementalImpact:{state,rows:[],unresolved:false}});
 window.matchReview=review();
 (0,eval)(code+`\nwindow.fixture={clearDecision,renderMatchReview,renderSupplementalImpact,loadMatchReview,refillResolvedPage,scheduleValidationPoll,loadWorkflowStatus,workflowStates,invalidateDispatchReview,retirePublicationView,publicationViewSnapshot,validationReadSnapshot,acceptSupplementalImpact,beginReviewProgress,finishReviewProgress,ownsReviewProgress,clearReviewProgress};window.setImpact=result=>{const accepted=acceptSupplementalImpact(result);matchReview.supplementalImpact=accepted;workflowRemote.dispatch=matchReview;workflowRemote.dispatchReady=true;renderSupplementalImpact(accepted);};window.stopTimers=()=>{clearTimeout(validationPollTimer);clearTimeout(matchReconcileTimer)};window.stopValidationPoll=()=>clearTimeout(validationPollTimer);window.beginDraftReconcile=()=>{matchInputSignature=null;invalidateChangedMatchInputs();window.realDraftEnabled=true;};`);
 window.reset=(candidates=[],count=candidates.length,state='running')=>{stopTimers();fixture.retirePublicationView();fixture.invalidateDispatchReview();pendingDecisions.clear();matchActionState.states?.clear();dispatchBusy=false;workflowRefreshing=false;matchReview=review(candidates,count,state);workflowRemote.dispatch=matchReview;workflowRemote.dispatchReady=true;setImpact(matchReview.supplementalImpact);fixture.renderMatchReview()};
 reset();
 },code);
 const bar=page.locator('#supplemental-impact-progress'),status=page.locator('#supplemental-impact-status');
 const take=async kind=>{await page.waitForFunction(kind=>requests.some(r=>kind==='impact'?r.path.endsWith('/supplemental-impact'):kind==='decision'?r.options?.method==='POST':r.path.includes('/dispatcharr/review')),kind);return kind};
 const respond=async(kind,payload,reject=false)=>page.evaluate(({kind,payload,reject})=>{const i=requests.findIndex(r=>kind==='impact'?r.path.endsWith('/supplemental-impact'):kind==='decision'?r.options?.method==='POST':r.path.includes('/dispatcharr/review'));if(i<0)throw Error('missing request '+kind);const r=requests.splice(i,1)[0];reject?r.reject(Error(payload)):r.resolve(payload)}, {kind,payload,reject});
 const model=async(candidates=[],count=candidates.length,state='complete')=>page.evaluate(({candidates,count,state})=>review(candidates,count,state),{candidates,count,state});
 const checkBar=async text=>{assert.equal(await bar.isVisible(),true);assert.equal(await status.textContent(),text);assert.equal(await bar.locator('progress').getAttribute('value'),null);assert.equal(await bar.locator('progress').getAttribute('aria-valuenow'),null);assert.doesNotMatch(await status.textContent(),/\d|%/)};
 const step=()=>page.evaluate(()=>fixture.workflowStates().find(s=>s.step===6).complete);
 for(const state of ['queued','preparing','running']){await page.evaluate(state=>setImpact({state,completed:100,total:100,rows:[]}),state);await checkBar({queued:'Waiting to check saved choices…',preparing:'Preparing review checks…',running:'Checking saved choices…'}[state]);assert.equal(await step(),false)}
 await page.locator('#export-open').focus();const focus=await page.evaluate(()=>document.activeElement.id);await page.evaluate(()=>{for(const completed of [3,1,2,3])setImpact({state:'running',completed,total:3,rows:[]})});assert.equal(await page.evaluate(()=>document.activeElement.id),focus);assert.equal(await bar.locator('progress').getAttribute('aria-describedby'),'supplemental-impact-status');assert.equal(await bar.locator('progress').getAttribute('aria-label'),'Review checks');assert.equal(await page.getByRole('progressbar',{name:'Review checks'}).count(),1);
 // Real primary and supplemental handlers, with pending acknowledgement separate.
 for(const origin of [undefined,'supplemental'])for(const decision of ['confirmed','denied']){
  await page.evaluate(origin=>reset([candidate('last',origin)],1,'idle'),origin);await page.locator(`#match-list .${decision==='confirmed'?'confirm':'deny'}-button`).click();await take('decision');assert.equal(await bar.isVisible(),false);assert.equal(await page.locator('#export-open').isDisabled(),true);await respond('decision',{saved:true});await page.waitForFunction(()=>pendingDecisions.size===0);await checkBar('Checking for remaining proposals…');assert.equal(await page.locator('#export-open').isEnabled(),true);assert.equal(await page.locator('dialog[open]').count(),0);await page.evaluate(()=>stopTimers());
 }
 // A visible card and off-page cards prevent a scan after an ACK and
 // prevent the explicit final check control from enabling prematurely.
 await page.evaluate(()=>reset([candidate('first'),candidate('second')],22,'idle'));
 await page.locator('#match-list .confirm-button').first().click();await take('decision');
 await respond('decision',{saved:true});await page.waitForFunction(()=>pendingDecisions.size===0);
 await take('impact');assert.equal(await bar.isVisible(),false);
 await respond('impact',{state:'waiting-cards',rows:[]});
 await page.waitForFunction(()=>matchReview.supplementalImpact.state==='waiting-cards');
 assert.equal(await step(),false);
 assert.equal(await page.locator('#match-final-check').isVisible(),false);
 assert.equal(await page.locator('#match-list .confirm-button').isEnabled(),true);
 await page.locator('.match-load-more').click();await take('review');
 assert.equal(await page.evaluate(()=>requests.some(r=>r.path.includes('refresh=true')||r.path.includes('recoverValidation')||r.options?.method==='POST')),false);
 await respond('review',await model([await page.evaluate(()=>candidate('second'))],21,'waiting-cards'));
 await page.waitForFunction(()=>!dispatchBusy);assert.equal(await step(),false);
 await page.evaluate(()=>stopTimers());
 // Ordinary cards and real controls remain available during background checks.
 await page.evaluate(()=>reset([candidate('one'),candidate('two')],2,'running'));assert.equal(await bar.isVisible(),false);assert.equal(await page.locator('#match-list .confirm-button').first().isEnabled(),true);assert.equal(await page.locator('#export-open').isEnabled(),true);
 // Terminal poll, held authoritative read, held refill, then actual cards.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');await checkBar('Loading review results…');assert.equal(await step(),false);
 await respond('review',await model([],2));await take('review');await checkBar('Loading review proposals…');assert.equal(await step(),false);
 const cards=await page.evaluate(()=>[candidate('late'),candidate('later','supplemental')]);await respond('review',await model(cards,2));await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length===2&&!dispatchBusy);assert.equal(await bar.isVisible(),false);assert.equal(await page.locator('#match-list .confirm-button').first().isEnabled(),true);assert.equal(await page.locator('#export-open').isEnabled(),true);assert.equal(await step(),false);
 // A terminal validation can retire an offered supplemental card and rotate
 // admission for the survivors. Keep their order, never obsolete tokens.
 await page.evaluate(()=>{reset([candidate('removed','supplemental'),candidate('keep-b'),candidate('keep-a')]);fixture.scheduleValidationPoll()});
 await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');
 const rotated=await page.evaluate(()=>({...review([candidate('keep-a'),candidate('keep-b')],2,'complete'),operationScope:'scope-next',decisionTokens:{'keep-a':'op-a-next','keep-b':'op-b-next'}}));
 await respond('review',rotated);await page.waitForFunction(()=>matchReview.operationScope==='scope-next');
 assert.deepEqual(await page.locator('#match-list>.match-card').evaluateAll(cards=>cards.map(card=>card.dataset.key)),['keep-b','keep-a']);
 assert.equal(await page.evaluate(()=>Object.hasOwn(matchReview.decisionTokens,'removed')),false);
 await page.locator('#match-list .confirm-button').first().click();await take('decision');
 assert.equal(await page.evaluate(()=>JSON.parse(requests.find(r=>r.options?.method==='POST').options.body).operation),'op-b-next');
 await respond('decision',{saved:true});await page.waitForFunction(()=>pendingDecisions.size===0);await page.evaluate(()=>stopTimers());
 // An off-prefix card is not refreshed by a token-only response. Do not let
 // a matching key submit different members the operator could not see.
 await page.evaluate(()=>{
  const keep={...candidate('stable-off-page'),alternatives:[candidate('rotated-alternate')]};
  reset([candidate('rotated-off-page'),keep]);matchReview.decisionTokens['rotated-alternate']='old-alternate';
  fixture.scheduleValidationPoll();
 });
 await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');
 const prefix=await page.evaluate(()=>({...review([candidate('fresh-prefix')],3,'complete'),
  decisionTokens:{'fresh-prefix':'fresh','stable-off-page':'op-stable-off-page','rotated-off-page':'new-members','rotated-alternate':'new-alternate'}}));
 await respond('review',prefix);
 await page.waitForFunction(()=>matchReview.decisionTokens['rotated-off-page']==='new-members');
 assert.deepEqual(await page.locator('#match-list>.match-card').evaluateAll(cards=>cards.map(card=>card.dataset.key)),['stable-off-page']);
 assert.equal(await page.evaluate(()=>matchReview.candidates[0].alternatives.length),0);
 await page.evaluate(()=>stopTimers());
 // Even if the user clicks during a scope change, the definite 409 causes one
 // cached review GET after the queue settles, never a duplicate decision POST.
 for (const [origin, error] of [
  ['supplemental', 'Supplemental proposal is no longer current; reload review'],
  [undefined, 'match candidate is no longer current; reload match review'],
  [undefined, 'review changed; preview affiliate exclusions again'],
 ]) {
 await page.evaluate(origin=>reset([candidate('stale-offer',origin)],1,'idle'),origin);
 await page.locator('#match-list .confirm-button').click();await take('decision');
 await page.evaluate(error=>{const request=requests.splice(requests.findIndex(r=>r.options?.method==='POST'),1)[0];request.reject(Object.assign(new Error(error),{status:409}));},error);
 await page.waitForFunction(()=>pendingDecisions.size===0);
 assert.equal(await page.locator('#match-list .confirm-button').isDisabled(),true);
 await take('review');
 assert.equal(await page.evaluate(()=>requests.find(r=>r.path.includes('/dispatcharr/review')).path.includes('refresh=true')),false);
 await respond('review',await model(await page.evaluate(()=>[candidate('fresh-offer','supplemental')]),1,'complete'));
 await page.waitForFunction(()=>!dispatchBusy&&document.querySelector('#match-list>.match-card')?.dataset.key==='fresh-offer');
 assert.equal(await page.evaluate(()=>requests.some(r=>r.options?.method==='POST')),false);
 await page.evaluate(()=>stopTimers());
 }
 // Successful terminal zero reconciliation; real conflicts remain incomplete.
 for(const conflict of [false,true]){await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',unresolved:conflict,rows:[]});await take('review');await checkBar('Loading review results…');const terminal=await model();terminal.supplementalImpact={state:'complete',unresolved:conflict,rows:conflict?[{channelNumber:'1',channelName:'Fixture',protectedConflicts:[{name:'Saved'}]}]:[]};await respond('review',terminal);await page.waitForFunction(()=>document.getElementById('supplemental-impact-progress').hidden);assert.equal(await step(),!conflict);if(conflict){assert.match(await page.locator('#supplemental-impact-results').textContent(),/Saved confirmation conflict/);assert.match(await status.textContent(),/No proposals left.*unresolved matching differences/);assert.equal(await page.locator('#match-reload').isVisible(),false)}}
 // Authoritative review can contain a newer active lifecycle, even with repeated opaque ID.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{id:'same-opaque',state:'complete',rows:[]});await take('review');const active=await model([],0,'running');active.supplementalImpact.id='same-opaque';await respond('review',active);await page.waitForFunction(()=>document.getElementById('supplemental-impact-status').textContent==='Checking saved choices…');await checkBar('Checking saved choices…');assert.equal(await step(),false);await page.evaluate(()=>stopTimers());
 // Read/refill failure and skipped refill stop animation and expose retry.
 for(const failure of ['read','refill','skipped']){await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');if(failure==='read')await respond('review','read unavailable',true);else {if(failure==='skipped')await page.evaluate(()=>pendingAlternativeReviews.push({key:'held'}));await respond('review',await model([],1));if(failure==='refill'){await take('review');await respond('review','refill unavailable',true)}}await page.waitForFunction(()=>document.getElementById('supplemental-impact-progress').hidden);assert.equal(await step(),false);assert.match(await status.textContent(),/Reload review|Load more/);assert.equal(await page.locator('#match-reload').isVisible(),true);await page.evaluate(()=>pendingAlternativeReviews.length=0)}
 for(const count of [undefined,null,-1,'0',NaN]){await page.evaluate(count=>{reset();matchReview.candidateCount=count;fixture.renderMatchReview()},count);assert.equal(await bar.isVisible(),false);assert.equal(await step(),false);assert.match(await status.textContent(),/unavailable/)}
 await page.evaluate(()=>{reset();delete matchReview.candidates;setImpact({state:'complete',rows:[]})});assert.equal(await step(),false);assert.equal(await bar.isVisible(),false);
 for(const state of [undefined,null,'','unknown','failed','stale','cancelled','refresh-required']){await page.evaluate(state=>{reset();setImpact(state===null?null:{state,rows:[]})},state);assert.equal(await bar.isVisible(),false);assert.equal(await step(),false);assert.match(await status.textContent(),/unavailable|Refresh streams/)}
 // Stale source A→B→A, reset generation, epoch, and old finally cannot affect a new owner.
 for(const change of ['source','reset','epoch','decision']){
  await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');
  await page.evaluate(change=>{window.oldRequest=requests.splice(requests.findIndex(r=>r.path.includes('/dispatcharr/review')),1)[0];if(change==='source'){draft={...draft,sourceFingerprint:'B'};fixture.retirePublicationView();draft={...draft,sourceFingerprint:'A'};fixture.retirePublicationView()}if(change==='reset'){draft.resetGeneration++;fixture.retirePublicationView()}if(change==='epoch')fixture.invalidateDispatchReview();if(change==='decision'){decisionRevision++;pendingDecisions.add('new-local')}matchReview=review();setImpact({state:'running',rows:[]});fixture.renderMatchReview();window.newToken=fixture.beginReviewProgress('results')},change);
  await page.evaluate(()=>oldRequest.resolve(review([],0,'complete')));await page.waitForTimeout(20);if(change!=='decision'){await checkBar('Loading review results…');assert.equal(await page.evaluate(()=>fixture.ownsReviewProgress(newToken)),true)}else assert.equal(await bar.isVisible(),false);
  await page.evaluate(()=>{pendingDecisions.clear();fixture.invalidateDispatchReview()});assert.equal(await bar.isVisible(),false);
 }
 // A real in-flight local decision owns the page over an older held terminal read.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');await page.evaluate(()=>{window.preDecisionRead=requests.splice(requests.findIndex(r=>r.path.includes('/dispatcharr/review')),1)[0];matchReview.candidates=[candidate('new-choice')];matchReview.candidateCount=1;matchReview.decisionTokens['new-choice']='op-new-choice';fixture.renderMatchReview()});await page.locator('#match-list .confirm-button').click();await take('decision');await page.evaluate(()=>preDecisionRead.resolve(review([],0,'complete')));await page.waitForTimeout(20);assert.equal(await page.evaluate(()=>pendingDecisions.size),1);assert.equal(await bar.isVisible(),false);assert.equal(await step(),false);await respond('decision',{saved:true});await page.waitForFunction(()=>pendingDecisions.size===0);await checkBar('Checking for remaining proposals…');await page.evaluate(()=>stopTimers());
 // A superseding poll cannot strand an older terminal GET handoff.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');
 await page.evaluate(()=>{window.abandoned=requests.splice(requests.findIndex(r=>r.path.includes('/dispatcharr/review')),1)[0];fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'running',rows:[]});await checkBar('Checking saved choices…');await page.evaluate(()=>abandoned.resolve(review([],0,'complete')));await page.waitForTimeout(20);await checkBar('Checking saved choices…');await page.evaluate(()=>stopTimers());
 // A local publication edit invalidates the final read's captured edit revision.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');await page.evaluate(()=>noteLocalExportEdit());await respond('review',await model());await page.waitForFunction(()=>document.getElementById('supplemental-impact-progress').hidden);assert.equal(await step(),false,'local edit must prevent stale terminal read from certifying completion');assert.match(await status.textContent(),/Reload review|Load more/);
 // A newer accepted terminal read prevents old queue metadata from certifying completion.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');await page.evaluate(()=>setImpact({state:'complete',rows:[]}));await respond('review',await model());await page.waitForFunction(()=>document.getElementById('supplemental-impact-progress').hidden);assert.equal(await step(),false);assert.match(await status.textContent(),/Reload review|Load more/);
 // A local edit during a direct queue reload also requires fresh reconciliation.
 await page.evaluate(()=>{reset([],1);window.editLoad=fixture.loadMatchReview(false,true)});await take('review');await page.evaluate(()=>noteLocalExportEdit());await respond('review',await model());await page.evaluate(()=>editLoad);assert.equal(await bar.isVisible(),false);assert.equal(await step(),false);assert.match(await status.textContent(),/Reload review|Load more/);await page.evaluate(()=>stopTimers());
 // Missing authoritative arrays stay unavailable, including through normalization.
 await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await respond('impact',{state:'complete',rows:[]});await take('review');const missing=await model();delete missing.candidates;delete missing.supplementalMerged;await respond('review',missing);await page.waitForFunction(()=>document.getElementById('supplemental-impact-progress').hidden);assert.equal(await step(),false);assert.match(await status.textContent(),/unavailable|Reload review/);
 // Repeated identical accepted renders keep the native node and status text stable.
 await page.evaluate(()=>{reset();window.progressNode=document.querySelector('#supplemental-impact-progress progress');window.statusChanges=0;window.statusObserver=new MutationObserver(records=>statusChanges+=records.length);statusObserver.observe(document.getElementById('supplemental-impact-status'),{childList:true,characterData:true,subtree:true});for(let i=0;i<5;i++)fixture.renderSupplementalImpact(matchReview.supplementalImpact)});await page.waitForTimeout(0);assert.equal(await page.evaluate(()=>statusChanges),0);assert.equal(await page.evaluate(()=>progressNode===document.querySelector('#supplemental-impact-progress progress')),true);await page.evaluate(()=>statusObserver.disconnect());
 // Actual workflow ingress accepts newer status without an old page render overriding it.
 await page.evaluate(()=>{reset();window.workflow=fixture.loadWorkflowStatus()});await page.waitForFunction(()=>requests.some(r=>r.path==='/api/lineuparr/workflow'));await page.evaluate(()=>{for(const r of requests.splice(0))r.resolve(r.path.includes('/dispatcharr/config')?{configured:true}:{})});await take('review');await respond('review',await model([],0,'preparing'));await page.evaluate(()=>workflow);await page.evaluate(()=>fixture.renderMatchReview());await checkBar('Preparing review checks…');await page.evaluate(()=>stopTimers());
 // Undo awaits only the write. Two ACKed undos share one cached reload,
 // and the final-check POST belongs solely to the visible explicit button.
 const final=page.locator('#match-final-check');
 await page.evaluate(()=>reset([],0,'idle'));
 assert.equal(await step(),false,'no proof is not a complete final check');
 assert.equal(await final.isVisible(),true);

 await page.evaluate(()=>{reset();window.undo=fixture.clearDecision('old-history')});
 assert.equal(await bar.isVisible(),false);
 const acknowledgeUndo=async()=>{await page.waitForFunction(()=>requests.some(r=>r.options?.method==='DELETE'));await page.evaluate(()=>requests.splice(requests.findIndex(r=>r.options?.method==='DELETE'),1)[0].resolve({saved:true}));};
 await acknowledgeUndo();
 await page.evaluate(()=>undo);
 assert.equal(await page.evaluate(()=>dispatchBusy),false);
 await page.evaluate(()=>{window.undo=fixture.clearDecision('other-history')});
 await acknowledgeUndo();
 await page.evaluate(()=>undo);
 await take('review');
 assert.equal(await page.evaluate(()=>requests.filter(r=>r.path.includes('/dispatcharr/review')).length),1);
 assert.equal(await page.evaluate(()=>requests.some(r=>r.path.includes('refresh=true')||r.options?.method==='POST')),false);
 assert.equal(await final.isVisible(),false);
 await respond('review',await model([],0,'check-needed'));
 await final.waitFor({state:'visible'});
 assert.equal(await step(),false);
 await final.click();
 await take('impact');
 assert.equal(await final.isDisabled(),true);
 assert.equal(await page.evaluate(()=>requests.find(r=>r.path.endsWith('/supplemental-impact')).options.method),'POST');
 await respond('impact',{state:'queued',rows:[]});
 await take('impact');
 assert.equal(await final.isVisible(),false);
 await respond('impact',{state:'complete',rows:[],unresolved:false});
 await take('review');
 await respond('review',await model([],0,'complete'));
 await page.waitForFunction(()=>fixture.workflowStates().find(s=>s.step===6).complete);
 assert.equal(await final.isVisible(),false);
 await page.evaluate(()=>{reset([candidate('still-needs-choice')],1,'check-needed')});
 assert.equal(await final.isVisible(),false);
 await page.evaluate(()=>{reset([],1,'check-needed')});
 assert.equal(await final.isVisible(),false,'off-page cards are not a zero queue');
 await page.evaluate(()=>{reset([],0,'refresh-required')});
 assert.equal(await final.isVisible(),false);
 await page.evaluate(()=>stopTimers());
 // Missing confirmations are removable directly from Coverage, by proof, without a scan.
 const warningDropdown=page.locator('#supplemental-impact-coverage');
 await page.evaluate(()=>{
   reset([],0,'complete');
   matchReview.coverage={missingConfirmations:[{channelId:'channel',channelName:'Fixture',channelNumber:'1',name:'Missing literal',proof:'exact-proof'}]};
   fixture.renderMatchReview();
 });
 await warningDropdown.locator('summary').click();
 await warningDropdown.getByRole('button',{name:/Remove missing confirmation/}).click();
 await page.waitForFunction(()=>requests.some(r=>r.options?.method==='DELETE'));
 assert.deepEqual(await page.evaluate(()=>JSON.parse(requests.find(r=>r.options?.method==='DELETE').options.body)),{missing:{channelId:'channel',name:'Missing literal',proof:'exact-proof'}});
 await acknowledgeUndo();
 await page.waitForFunction(()=>!dispatchBusy && matchReview.coverage.missingConfirmations.length===0);
 assert.equal(await warningDropdown.isVisible(),false);
 await take('review');
 assert.equal(await page.evaluate(()=>requests.some(r=>r.path.includes('refresh=true')||r.path.includes('recoverValidation')||r.options?.method==='POST')),false);
 assert.equal(await bar.isVisible(),false,'Remove must not show review-check progress while the cached read is held');
 assert.equal(await page.evaluate(()=>fixture.ownsReviewProgress()),false,'Remove must not create an interactive review progress token');
 assert.equal(await page.evaluate(()=>draftReloads.at(-1)[2]),false,'Remove draft refresh must not trigger a second immediate workflow read');
 await respond('review',await model([],0,'check-needed'));
 await final.waitFor({state:'visible'});
 await page.evaluate(()=>stopTimers());
 // A post-write draft can differ even when a cached scan still owns the
 // offers. Do not clear the page or cancel its own reselection on that signal.
 for (const write of ['undo','deny']) {
   await page.evaluate(write=>{
     const cards=[candidate('already-visible')];
     if(write==='deny') cards.push(candidate('first-denied'),candidate('second-denied'));
     reset(cards,cards.length,'check-needed');
     draft={...draft,channels:[{id:'channel',included:true,name:'Before',number:'1'}]};
     beginDraftReconcile();
     if(write==='undo') void fixture.clearDecision('just-reviewed');
   },write);
   if(write==='undo') await acknowledgeUndo();
   else {
     for(const key of ['first-denied','second-denied']) {
       await page.locator(`#match-list [data-key="${key}"] .deny-button`).click();
       await take('decision');
       await respond('decision',{saved:true});
     }
     await page.waitForFunction(()=>pendingDecisions.size===0);
     await page.evaluate(()=>stopValidationPoll());
   }
   await page.waitForFunction(()=>requests.some(r=>r.path.endsWith('/lineuparr/draft')));
   await page.evaluate(()=>{
     const index=requests.findIndex(r=>r.path.endsWith('/lineuparr/draft'));
     requests.splice(index,1)[0].resolve({...draft,channels:[{id:'channel',included:true,name:'After',number:'1'}]});
   });
   await page.waitForFunction(()=>draft.channels[0].name==='After');
   assert.equal(await page.locator('#match-list>.match-card').count(),1,'cached review in flight must retain the previous cards');
   await take('review');
   assert.equal(await page.evaluate(()=>requests.some(r=>r.path.includes('refresh=true')||r.options?.method==='POST')),false);
   const restored=await page.evaluate(()=>review([candidate('already-visible'),candidate('restored')],2,'check-needed'));
   await respond('review',restored);
   await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length===2);
   await page.evaluate(()=>{window.realDraftEnabled=false;stopTimers()});
 }
 // A normal draft update still invalidates stale offers without relying on
 // a decision reconciliation, including when an independent input changes.
 await page.evaluate(()=>{
   reset([candidate('old-offer')],1,'idle');
   beginDraftReconcile();
   draft={...draft,channels:[{id:'channel',included:true,name:'Independent edit',number:'1'}]};
   invalidateChangedMatchInputs();
   window.realDraftEnabled=false;stopTimers();
 });
 assert.equal(await page.locator('#match-list>.match-card').count(),0);
 assert.match(await page.locator('#match-list').textContent(),/review is not current/i);
 // A server-side waiting queue cannot be mistaken for a completed empty page.
 await page.evaluate(()=>{reset([],0,'idle');fixture.scheduleValidationPoll()});
 await take('impact'); await respond('impact',{state:'waiting-cards',rows:[]});
 await take('review');
 assert.equal(await final.isVisible(),false);
 assert.equal(await bar.isVisible(),false);
 assert.match(await page.locator('#match-list').textContent(),/Proposals are waiting/i);
 assert.equal(await page.locator('#match-reload').isVisible(),true);
 assert.equal(await page.evaluate(()=>requests.some(r=>r.path.includes('refresh=true')||r.options?.method==='POST')),false);
 const waiting=await page.evaluate(()=>review([candidate('server-was-waiting')],1,'waiting-cards'));
 await respond('review',waiting);
 await page.waitForFunction(()=>!!document.querySelector('#match-list [data-key="server-was-waiting"]'));
 assert.equal(await final.isVisible(),false);
 await page.evaluate(()=>stopTimers());
 // Explicit ownership of finally from a superseded interactive load.
 await page.evaluate(()=>{reset([],1);window.oldLoad=fixture.loadMatchReview(false,true)});await take('review');await page.evaluate(()=>{window.oldLoadRequest=requests.splice(requests.findIndex(r=>r.path.includes('/dispatcharr/review')),1)[0];fixture.invalidateDispatchReview();dispatchBusy=false;matchReview=review();setImpact({state:'running',rows:[]});window.newToken=fixture.beginReviewProgress('results')});await page.evaluate(()=>oldLoadRequest.resolve(review([],0,'complete')));await page.evaluate(()=>oldLoad);await checkBar('Loading review results…');assert.equal(await page.evaluate(()=>fixture.ownsReviewProgress(newToken)),true);
 await page.evaluate(()=>{fixture.retirePublicationView();matchReview=null;fixture.renderMatchReview();stopTimers()});assert.equal(await bar.isVisible(),false);

 // R2-F1: the actual workflow handler takes over an older held status read.
 const startWorkflow=async()=>{await page.evaluate(()=>{window.workflowCall=fixture.loadWorkflowStatus()});await page.waitForFunction(()=>requests.some(r=>r.path==='/api/lineuparr/workflow'));await page.evaluate(()=>{const initial=requests.filter(r=>!r.path.includes('/dispatcharr/review')&&!r.path.endsWith('/supplemental-impact')&&!r.options?.method);for(const r of initial){requests.splice(requests.indexOf(r),1);r.resolve(r.path.includes('/dispatcharr/config')?{configured:true}:{})}});await take('review')};
 for(const older of ['success','failure']){
  await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await page.evaluate(()=>{window.heldStatus=requests.splice(requests.findIndex(r=>r.path.endsWith('/supplemental-impact')),1)[0]});await startWorkflow();const discovered=await page.evaluate(()=>review([candidate('workflow-late')],1,'complete'));await respond('review',discovered);await take('review');await checkBar('Loading review proposals…');assert.equal(await page.evaluate(()=>matchReview.candidateCount),1);assert.equal(await step(),false);assert.equal(await page.locator('#export-open').isEnabled(),true);
  await page.evaluate(older=>older==='success'?heldStatus.resolve({state:'complete',rows:[]}):heldStatus.reject(Error('Synthetic older status failure')),older);await page.waitForTimeout(20);await checkBar('Loading review proposals…');assert.equal(await page.evaluate(()=>requests.filter(r=>r.path.includes('/dispatcharr/review')).length),1,'one owned refill survives the older status');await page.evaluate(()=>fixture.loadWorkflowStatus());assert.equal(await page.evaluate(()=>requests.filter(r=>r.path.includes('/dispatcharr/review')).length),1,'repeated workflow call coalesces while loading');await respond('review',discovered);await page.evaluate(()=>workflowCall);assert.equal(await page.locator('#match-list>.match-card').count(),1);assert.equal(await bar.isVisible(),false);assert.equal(await page.locator('#match-list .confirm-button').isEnabled(),true);assert.equal(await page.locator('#export-open').isEnabled(),true);
  await page.evaluate(()=>window.retainedCard=document.querySelector('#match-list>.match-card'));await startWorkflow();await respond('review',discovered);await page.evaluate(()=>workflowCall);assert.equal(await page.evaluate(()=>retainedCard===document.querySelector('#match-list>.match-card')),true,'terminal repeats keep nonempty page order/nodes');assert.equal(await page.evaluate(()=>requests.length),0,'terminal repeats do not start a refill loop');
 }
 // A low-limit workflow status read still carries full admission. Retire
 // a revoked visible offer even though a nonempty page has no progress token.
 await page.evaluate(()=>reset([candidate('workflow-revoked','supplemental'),candidate('workflow-keep')],2,'running'));
 await startWorkflow();
 await respond('review',await model(await page.evaluate(()=>[candidate('workflow-keep')]),1,'complete'));
 await page.evaluate(()=>workflowCall);
 assert.deepEqual(await page.locator('#match-list>.match-card').evaluateAll(cards=>cards.map(card=>card.dataset.key)),['workflow-keep']);
 assert.equal(await page.evaluate(()=>Object.hasOwn(matchReview.decisionTokens,'workflow-revoked')),false);
 assert.equal(await page.evaluate(()=>requests.length),0,'a surviving offer does not require another read');
 // Current offers also rotate before background validation has finished.
 await page.evaluate(()=>reset([candidate('preparing-revoked'),candidate('preparing-keep')],2,'running'));
 await startWorkflow();
 await respond('review',await model(await page.evaluate(()=>[candidate('preparing-keep')]),1,'preparing'));
 await page.evaluate(()=>workflowCall);
 assert.deepEqual(await page.locator('#match-list>.match-card').evaluateAll(cards=>cards.map(card=>card.dataset.key)),['preparing-keep']);
 assert.equal(await page.evaluate(()=>Object.hasOwn(matchReview.decisionTokens,'preparing-revoked')),false);
 await page.evaluate(()=>stopTimers());
 // Rotating the entire visible page during preparation must load its
 // replacement, not leave actionable proposals hidden until terminal status.
 await page.evaluate(()=>reset([candidate('old-first','supplemental'),candidate('old-second','supplemental')],2,'running'));
 await startWorkflow();
 const rotatingPrefix=await page.evaluate(()=>({...review([candidate('new-first','supplemental')],2,'preparing'),operationScope:'scope-rotated'}));
 await respond('review',rotatingPrefix);
 await take('review');
 assert.equal(await page.evaluate(()=>requests.filter(r=>r.path.includes('/dispatcharr/review')).length),1);
 assert.match(await page.evaluate(()=>requests.find(r=>r.path.includes('/dispatcharr/review')).path),/\?limit=100$/);
 await respond('review',await page.evaluate(()=>({...review([candidate('new-first','supplemental'),candidate('new-second','supplemental')],2,'preparing'),operationScope:'scope-rotated'})));
 await page.evaluate(()=>workflowCall);
 assert.deepEqual(await page.locator('#match-list>.match-card').evaluateAll(cards=>cards.map(card=>card.dataset.key)),['new-first','new-second']);
 assert.equal(await page.evaluate(()=>requests.some(r=>r.options?.method==='POST')),false);
 assert.equal(await step(),false);
 await page.evaluate(()=>stopTimers());
 // Authoritative terminal zero reconciles without another fetch; old status cannot revive it.
 for(const older of ['success','failure']){await page.evaluate(()=>{reset();fixture.scheduleValidationPoll()});await take('impact');await page.evaluate(()=>{window.heldStatus=requests.splice(requests.findIndex(r=>r.path.endsWith('/supplemental-impact')),1)[0]});await startWorkflow();await respond('review',await model([],0,'complete'));await page.evaluate(()=>workflowCall);assert.equal(await step(),true);assert.equal(await bar.isVisible(),false);await page.evaluate(older=>older==='success'?heldStatus.resolve({state:'running',rows:[]}):heldStatus.reject(Error('Old status unavailable')),older);await page.waitForTimeout(20);assert.equal(await step(),true);assert.equal(await bar.isVisible(),false);assert.equal(await page.evaluate(()=>requests.length),0)}
 // Failed/skipped workflow refills expose recovery; terminal repeats preserve it until explicit retry.
 for(const outcome of ['failed','skipped']){await page.evaluate(()=>reset());if(outcome==='skipped')await page.evaluate(()=>pendingAlternativeReviews.push({key:'held'}));await startWorkflow();const discovered=await page.evaluate(()=>review([candidate('retry-workflow')],1,'complete'));await respond('review',discovered);if(outcome==='failed'){await take('review');await respond('review','Workflow refill unavailable',true)}await page.evaluate(()=>workflowCall);assert.equal(await bar.isVisible(),false);assert.match(await status.textContent(),/Reload review|Load more/);assert.equal(await page.locator('#match-reload').isVisible(),true);assert.equal(await step(),false);await startWorkflow();await respond('review',discovered);await page.evaluate(()=>workflowCall);assert.equal(await page.evaluate(()=>requests.length),0,'terminal repeat leaves explicit retry rather than reissuing failed work');assert.equal(await page.locator('#match-reload').isVisible(),true);await page.evaluate(()=>pendingAlternativeReviews.length=0);await page.locator('#match-reload').click();await take('review');await checkBar('Loading review proposals…');await respond('review',discovered);await page.waitForFunction(()=>document.querySelectorAll('#match-list>.match-card').length===1&&!dispatchBusy);assert.equal(await bar.isVisible(),false)}
 // A later authoritative terminal zero resolves a prior failed refill without another fetch.
 await page.evaluate(()=>reset());await startWorkflow();await respond('review',await page.evaluate(()=>review([candidate('resolved-later')],1,'complete')));await take('review');await respond('review','Refill unavailable',true);await page.evaluate(()=>workflowCall);assert.equal(await step(),false);await startWorkflow();await respond('review',await model([],0,'complete'));await page.evaluate(()=>workflowCall);assert.equal(await step(),true);assert.equal(await bar.isVisible(),false);assert.equal(await page.locator('#match-reload').isVisible(),false);assert.equal(await page.evaluate(()=>requests.length),0);
 // Advisory findings take one collapsed line below actionable cards.
 await page.evaluate(()=>{reset([candidate('actionable')],1,'complete');setImpact({state:'complete',rows:[
  {channelNumber:'619',channelName:'AccuWeather NY',missed:['619 AccuWeather NY']},
  {channelNumber:'458',channelName:'Charge!',protectedConflicts:[{name:'Saved Charge!'}]},
  {channelNumber:'700',channelName:'Action only',extra:['handled by the cards']}
 ]})});
 const findings=page.locator('#supplemental-impact-findings');
 assert.equal(await findings.locator('summary').textContent(),'Review check findings (2)');
 assert.equal(await findings.locator('#supplemental-impact-results').isVisible(),false);
 assert.equal(await page.locator('#match-list .confirm-button').isVisible(),true);
 assert.equal(await page.evaluate(()=>!!(document.querySelector('#match-list').compareDocumentPosition(document.querySelector('#supplemental-impact-findings'))&Node.DOCUMENT_POSITION_FOLLOWING)),true);
 await findings.locator('summary').click();
 assert.match(await findings.locator('#supplemental-impact-results').innerText(),/Saved confirmation conflict/);
 assert.doesNotMatch(await findings.locator('#supplemental-impact-results').innerText(),/Action only/);
 await page.evaluate(()=>setImpact({state:'complete',rows:[]}));
 assert.equal(await findings.isVisible(),false);
 assert.equal(await findings.getAttribute('open'),null);
 // No-match and absent historical streams are coverage, not an incomplete
 // review, and real conflicts stay in the action queue.
 await page.evaluate(()=>{reset([],0,'complete');setImpact({state:'complete',rows:[
  {channelNumber:'528',channelName:'IN2TV',noMatch:true,unavailable:['528 IN2 TV HD']},
  {channelNumber:'570',channelName:'ESPN',unavailable:['570 ESPN HD']}
 ]})});
 assert.equal(await step(),true);
 assert.equal(await page.locator('#supplemental-impact-findings').isVisible(),false);
 const coverage=page.locator('#supplemental-impact-coverage');
 assert.equal(await coverage.locator('summary').textContent(),'Coverage warnings (2)');
 await coverage.locator('summary').click();
 assert.match(await coverage.innerText(),/528 IN2TV: No matched stream/);
 // Replacement sources/reset and old load finally cannot mutate a newer presentation.
 for(const change of ['source','reset']){await page.evaluate(()=>reset());await startWorkflow();const discovered=await page.evaluate(()=>review([candidate('obsolete-workflow')],1,'complete'));await respond('review',discovered);await take('review');await page.evaluate(change=>{window.heldRefill=requests.splice(requests.findIndex(r=>r.path.includes('/dispatcharr/review')),1)[0];if(change==='source'){draft={...draft,sourceFingerprint:'B'};fixture.retirePublicationView();fixture.invalidateDispatchReview();draft={...draft,sourceFingerprint:'A'};fixture.retirePublicationView()}else {draft.resetGeneration++;fixture.retirePublicationView()}fixture.invalidateDispatchReview();dispatchBusy=false;matchReview=review();setImpact({state:'running',rows:[]});window.newWorkflowToken=fixture.beginReviewProgress('results')},change);await page.evaluate(()=>heldRefill.resolve(review([candidate('obsolete-workflow')],1,'complete')));await page.evaluate(()=>workflowCall);await checkBar('Loading review results…');assert.equal(await page.locator('#match-list>.match-card').count(),0);assert.equal(await page.evaluate(()=>fixture.ownsReviewProgress(newWorkflowToken)),true);await page.evaluate(()=>fixture.invalidateDispatchReview())}
 // A real local choice while the workflow review is held keeps optimistic/save ownership.
 await page.evaluate(()=>reset([candidate('workflow-choice')],1,'running'));await startWorkflow();await page.locator('#match-list .confirm-button').click();await take('decision');await respond('review',await page.evaluate(()=>review([candidate('obsolete-discovery')],1,'complete')));await page.evaluate(()=>workflowCall);assert.equal(await page.evaluate(()=>pendingDecisions.size),1);assert.equal(await page.locator('#match-list>.match-card').count(),0);assert.equal(await bar.isVisible(),false);await respond('decision',{saved:true});await page.waitForFunction(()=>pendingDecisions.size===0);await checkBar('Checking for remaining proposals…');await page.evaluate(()=>stopTimers());
 // Local edits during a workflow-owned refill cannot certify an older zero queue.
 await page.evaluate(()=>reset());await startWorkflow();await respond('review',await page.evaluate(()=>review([candidate('edited-discovery')],1,'complete')));await take('review');await page.evaluate(()=>noteLocalExportEdit());await respond('review',await model([],0,'complete'));await page.evaluate(()=>workflowCall);assert.equal(await step(),false);assert.equal(await bar.isVisible(),false);assert.match(await status.textContent(),/Reload review|Load more/);await page.evaluate(()=>{fixture.invalidateDispatchReview();stopTimers()});
 console.log('WORKFLOW_TERMINAL_HANDOFF_COMPLETE: actual workflow/poll/refill delayed success/failure, zero/proposals, repeats/coalescing/retry, preserved cards, source/reset, real local choice and edit fences passed');
 for(const probe of ['beforeExit','watchdog']){const run=spawnSync(process.execPath,[__filename],{encoding:'utf8',env:{...process.env,REVIEW_PROGRESS_PROBE:probe},timeout:3000});assert.notEqual(run.status,0,probe+' incomplete probe must fail');assert.match(run.stderr,/REVIEW_PROGRESS_INCOMPLETE/)}
 complete=true;clearTimeout(watchdog);console.log('REVIEW_PROGRESS_COMPLETE: real renderer/primary+supplemental handlers/controls, held final GET+refill, zero/conflict completion, newer active ingress, errors, missing metadata, source/reset/epoch/decision ownership, local edit-revision fencing, stale finally, accessibility, focus, and negative completion probes passed');
 }finally{await browser.close()}})().catch(e=>{failed=true;clearTimeout(watchdog);console.error(e);process.exitCode=1});
}
