const fs=require('node:fs'),assert=require('node:assert/strict'),{spawnSync}=require('node:child_process');
let complete=false,failed=false;
const watchdog=setTimeout(()=>{console.error('REVIEW_DISPLAY_INCOMPLETE watchdog');process.exit(1)},process.env.REVIEW_DISPLAY_PROBE==='watchdog'?100:30000);watchdog.unref();
process.on('beforeExit',()=>{if(!complete&&!failed){console.error('REVIEW_DISPLAY_INCOMPLETE beforeExit');process.exitCode=1}});
if(process.env.REVIEW_DISPLAY_PROBE==='beforeExit'){}else if(process.env.REVIEW_DISPLAY_PROBE==='watchdog'){setInterval(()=>{},1000)}else{
const {chromium}=require('playwright');const html=fs.readFileSync('lineuparr.html','utf8');const cases=JSON.parse(fs.readFileSync('tools/fixtures/review_display_names.json','utf8')).cases;assert.equal(cases.length,23);
const part=(a,b)=>{const i=html.indexOf(a),j=html.indexOf(b,i);assert.ok(i>=0&&j>i,a);return html.slice(i,j)};
const code=part('    const categoryReviewSelection','    function renderCategoryReviewReport()')+part('    function equivalentChannelNames(', '    function filteredChannels()')+part('    function channelCard(', '    async function setAlias(')+part('    function badge(', '    function toggleBatchMode(')+require('./review_fixture_helpers.cjs')(html)+part('    function matchCard(', '    function decisionRow(');
(async()=>{const browser=await chromium.launch({headless:true,channel:process.env.PLAYWRIGHT_CHANNEL||undefined});try{
 const page=await browser.newPage();await page.route('**/*',r=>r.abort());page.on('pageerror',e=>{throw e});await page.setContent(html.replace(/<script>[\s\S]*?<\/script>/g,''));
 await page.evaluate(code=>{window.draft={sourceFingerprint:'display-fixture',channels:[]};window.selectedChannels=new Set();window.saving=false;window.pendingChannelSaves=0;window.pendingDecisions=new Set();window.dispatchBusy=false;window.builderResetPending=false;window.categories=()=>['Entertainment','Local & Public','Movies'];window.sourceLabel=x=>x||'';window.showMessage=()=>{};window.noteLocalExportEdit=()=>{};window.lineuparrOpenChannelPrograms=()=>{};(0,eval)(code+'\nwindow.renderNames={descriptiveChannelName,canonicalChannelDisplayName,renderCategoryReview,channelCard,matchCard};window.getDisplayEdits=()=>[...categoryReviewEdits];');},code);
 // The Go fixture tests resolve labels. The browser receives that API shape
 // and verifies the fields are used without recomputing or mutating evidence.
 const withExportNames=test=>{
  const suffix=` (${test.channel.callSign})`;
  const name=test.canonical.endsWith(suffix)?test.canonical.slice(0,-suffix.length):test.canonical;
  return {...test,channel:{...test.channel,defaultExportName:name,effectiveExportName:name}};
 };
 for(const test of cases.map(withExportNames)){const result=await page.evaluate(test=>{
  const original=JSON.stringify(test.channel);const ui={...test.channel,included:true,needsCategoryReview:true,categoryPriority:4};const before=JSON.stringify(ui);draft.channels=[ui];const category=document.getElementById('category-review-panel');category.open=true;renderNames.renderCategoryReview();
  const editor=document.createElement('div');editor.id='display-editor';document.getElementById('display-editor')?.remove();editor.append(renderNames.channelCard(ui));document.body.append(editor);
  const stream=document.createElement('div');stream.id='display-stream';document.getElementById('display-stream')?.remove();const candidate={key:'display-row',channelId:ui.id,channelNumber:ui.number,channelName:ui.name,channelCallSign:ui.callSign,channelDisplayName:test.expected,targetFeed:{region:test.targetRegion},alias:'Fixture raw',streamNames:['Fixture raw'],streamCount:1,minimumScore:100,maximumScore:100,reasons:[]};stream.append(renderNames.matchCard(candidate));document.body.append(stream);
  return {name:renderNames.descriptiveChannelName(test.channel),canonical:renderNames.canonicalChannelDisplayName(test.channel),category:document.querySelector('.category-review-channel-link').textContent,editor:editor.querySelector('.channel-name').textContent,nameInput:editor.querySelector('.channel-custom-name input').value,stream:stream.querySelectorAll('.match-name')[1].textContent,unchanged:JSON.stringify(test.channel)===original&&JSON.stringify(ui)===before,images:editor.querySelectorAll('img').length+stream.querySelectorAll('img').length+category.querySelectorAll('img').length};
 },test);assert.equal(result.name,test.channel.defaultExportName,test.name);assert.equal(result.canonical,test.canonical,test.name);assert.equal(result.editor,test.canonical,test.name);const callSuffix=` (${test.channel.callSign})`;const editable=test.canonical.endsWith(callSuffix)?test.canonical.slice(0,-callSuffix.length):test.canonical;assert.equal(result.nameInput,editable,test.name+' editable name');assert.ok(result.category.includes(test.canonical),test.name);let target=test.expected;if(test.targetRegion==='east')target=target.replace(/\s+(?:[-–—]\s*East|\(East\))\s*$/i,'').trim();if(test.targetRegion==='west'&&!/\b(east|west|eastern|western|pacific)\b/i.test(target))target+=' West';const call=test.channel.callSign;assert.equal(result.stream,`${test.channel.number} · ${target}${call&&call!==target?' ('+call+')':''}`,test.name);assert.equal(result.images,0,test.name+' escaped text');assert.equal(result.unchanged,true,test.name+' immutable inputs');}
 // Catalog labels can carry a feed qualifier without structured feed evidence.
 const eastCases=[
  {raw:'Discovery - East',expected:'Discovery'},
  {raw:'truTV (East)',expected:'truTV'},
  {raw:'Food Network – East',expected:'Food Network'},
  {raw:'BBC America — East',expected:'BBC America'},
  {raw:'News East',expected:'News East'},
  {raw:'East Coast News',expected:'East Coast News'},
  {raw:'Showtime 2 West',expected:'Showtime 2 West'},
  {raw:'Discovery - East',override:'Discovery (East)',expected:'Discovery (East)'},
  {raw:'Discovery - East',regions:['east'],expected:'Discovery'},
  {raw:'Discovery - East',regions:['west'],expected:'Discovery - East'},
  {raw:'Discovery - East',regions:['east','west'],expected:'Discovery - East'},
 ];
 for (const fixture of eastCases) {
  const result=await page.evaluate(fixture=>{
   const {raw,override,regions=[]}=fixture;
   const aliasEvidence=[{value:raw,sources:['prismcast-network-catalog'],methods:['exact station ID']}];
   const serviceEvidence=regions.map(feed=>({rootStationId:'56905',serviceFamily:raw,value:raw,sourceId:'prismcast-network-catalog',sourceRowId:'discovery:stationId',sourceRevision:'fixture',feed}));
   const channel={id:'row-east',stationId:'56905',number:'620',name:'DSCHD',callSign:'DSCHD',included:true,category:'Entertainment',customName:override,defaultExportName:fixture.expected,effectiveExportName:fixture.expected,aliasEvidence,serviceEvidence};
   const before=JSON.stringify(channel);
   const card=renderNames.channelCard(channel);
   return {input:card.querySelector('.channel-custom-name input').value,heading:card.querySelector('.channel-name').textContent,unchanged:before===JSON.stringify(channel)};
  },fixture);
  assert.equal(result.input,fixture.expected,JSON.stringify(fixture));
  assert.equal(result.heading,`${fixture.expected} (DSCHD)`,JSON.stringify(fixture));
  assert.equal(result.unchanged,true,'keep draft, aliases, feed evidence and saved choice unchanged');
 }
 // Use the actual card and CSS in the compact layout at desktop and mobile widths.
 for (const width of [1200, 900, 390]) {
  await page.setViewportSize({width,height:800});
  const fits=await page.evaluate(channel=>{
   const panel=document.createElement('section');panel.className='builder-panel compact';panel.id='name-layout-fixture';
   panel.style.width='calc(100% - 32px)';document.getElementById(panel.id)?.remove();
   panel.append(renderNames.channelCard({...channel,included:true}));document.body.append(panel);
   const field=panel.querySelector('.channel-custom-name');
   const [input,save,reset]=[...field.children].map(e=>e.getBoundingClientRect());
   const align=(a,b)=>Math.abs((a.top+a.height/2)-(b.top+b.height/2))<2;
   return align(input,save)&&align(save,reset)&&input.right<=save.left&&save.right<=reset.left&&reset.right<=field.getBoundingClientRect().right+1;
  },{...cases[0].channel,name:'HLN',callSign:'HLN',affiliate:'HLN Headline News Network',supplementalEvidence:[],serviceEvidence:[],aliasEvidence:[]});
  assert.ok(fits,`name controls fit on one line at ${width}px`);
 }
 const captured=withExportNames(cases[0]);await page.evaluate(test=>{draft.channels=[{...test.channel,needsCategoryReview:true}];renderNames.renderCategoryReview()},captured);await page.getByLabel('Category for 509 My9 (WWOR) (WWORDT)').selectOption('Entertainment');assert.deepEqual(await page.evaluate(()=>getDisplayEdits()),[['26566274','Entertainment']],'category choices keep the actual placement ID');
 for(const probe of ['beforeExit','watchdog']){const r=spawnSync(process.execPath,[__filename],{encoding:'utf8',env:{...process.env,REVIEW_DISPLAY_PROBE:probe},timeout:3000});assert.notEqual(r.status,0);assert.match(r.stderr,/REVIEW_DISPLAY_INCOMPLETE/)}
 complete=true;clearTimeout(watchdog);console.log('REVIEW_DISPLAY_COMPLETE: 23 shared captured509/merged-method/value/provenance/stable-order/descriptor/family/primary/West/Pacific/fallback cases passed rendering of authoritative API labels and category/customization/stream renderers; editable full names, East suffix fixtures, single-row controls, immutable identities, escaping and negative completion probes verified');
 }finally{await browser.close()}})().catch(e=>{failed=true;clearTimeout(watchdog);console.error(e);process.exitCode=1});
}
