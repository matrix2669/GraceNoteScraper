const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const html = fs.readFileSync('lineuparr.html','utf8');
function section(start,end) {
  const from=html.indexOf(start), to=html.indexOf(end,from);
  assert.ok(from>=0&&to>from,start);
  return html.slice(from,to);
}
async function main() {
  let polls=0, reloads=0;
  const initial = {state:'complete',id:'existing-proof'};
  const state = {
    pendingDecisions:new Set(), decisionRevision:0, dispatchReviewEpoch:1,
    matchReview:{supplementalImpact:initial}, supplementalImpactResult:initial,
    workflowRemote:{}, matchReconcileTimer:null, clearTimeout(){},
    clearReviewProgress(){}, renderMatchReview(){}, setDispatchControls(){},
    renderGuidedWorkflow(){}, refillResolvedPage:async()=>{},
    scheduleValidationPoll(){polls++}
  };
  vm.createContext(state);
  vm.runInContext(section('    function beginMatchDecision(', '    function scheduleDecisionDraftRefresh(')+
    section('    async function finishMatchDecision(', '    function offerMatchAlternatives('),state);
  state.scheduleDecisionDraftRefresh=()=>reloads++;
  state.beginMatchDecision('first');
  assert.equal(state.supplementalImpactResult,initial);
  assert.equal(polls,0);
  await state.finishMatchDecision('first',1,false);
  assert.equal(state.supplementalImpactResult,initial);
  assert.equal(polls,0);
  assert.equal(reloads,1,'cached UI recovery is still available');
  state.beginMatchDecision('next');
  assert.equal(polls,0);
  await state.finishMatchDecision('next',1,true);
  assert.equal(state.supplementalImpactResult.state,'checking-queue');
  assert.equal(polls,1);
  state.beginMatchDecision('obsolete');
  await state.finishMatchDecision('obsolete',0,true);
  assert.equal(polls,1,'old page ACK cannot launch a poll on the new page');
  console.log('No validation status advanced before a current durable confirmation.');
}
main().catch(error=>{console.error(error);process.exitCode=1});
