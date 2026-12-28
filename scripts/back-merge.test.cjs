const test=require('node:test');
const assert=require('node:assert/strict');
const sync=require('./back-merge.cjs');
function fixture(){
 const repo='sayaya1090/nerv', candidate='a'.repeat(40), base='b'.repeat(40), merge='c'.repeat(40);
 const input={candidate,branch:'release/v1',intent:'a'.repeat(32),release:'REL-1',pr:'0'};
 const x={prs:[],creates:0,merges:0,review:null,run:'in_progress',conclusion:'success',main:base,head:candidate};
 const api=async(path,body,method)=>{
 if(path.startsWith('/pulls?'))return x.prs;
 if(path==='/git/ref/heads/main')return {object:{sha:x.main}};
 if(path==='/git/ref/heads/release/v1')return {object:{sha:x.head}};
 if(path==='/pulls'){
 assert.equal(method,'POST');x.creates++;
 const p={number:1058,state:'open',head:{sha:x.head,ref:body.head,repo:{full_name:repo}},base:{sha:base,ref:body.base,repo:{full_name:repo}},body:body.body,mergeable:true,mergeable_state:'clean'};
 x.prs.push(p);
 if(x.lostCreate)throw Error('response lost after create');
 return p;
 }
 if(path==='/pulls/1058')return x.prs[0];
 if(path.startsWith('/actions/workflows/ci.yml/runs?')){
   const run={event:'pull_request',head_repository:{full_name:repo},head_sha:x.runHead||x.head,
     pull_requests:x.otherPR?[]:structuredClone(x.prs),id:42,run_attempt:2,status:x.run,conclusion:x.conclusion};
   if(x.oldBase)run.pull_requests[0].base.sha='f'.repeat(40);
   const runs=x.missing?[]:[run];
   if(x.newer)runs.push({...run,id:43,status:'queued'});
   return {workflow_runs:runs};
 }
 if(path==='/actions/runs/42/jobs?filter=latest')return {jobs:x.noGate?[]:[{
   name:'pr-gate',run_id:42,head_sha:x.head,run_attempt:2,status:'completed',conclusion:x.conclusion,...x.gate}]};
 if(path==='review'){if(x.drift)x.prs[0].head.sha='e'.repeat(40);return x.review}
 if(path.startsWith('/commits/'))return {check_runs:x.checks||[]};
 if(path.startsWith('/compare/')){
 const [from,to]=path.slice(9).split('...');
 return to===merge||to===x.head?{status:'ahead',behind_by:0,merge_base_commit:{sha:from}}:{status:'behind'};
 }
 if(path==='/pulls/1058/merge'){
 assert.equal(method,'PUT');assert.equal(body.sha,x.head);
 x.merges++;Object.assign(x.prs[0],{merged:true,merge_commit_sha:merge});
 if(!x.lag)x.main=merge;
 if(x.lostMerge)throw Error('response lost after merge');
 return {merged:true,sha:merge};
 }
 throw Error(path);
 };
 x.step=async want=>{
   const result=await sync(input,repo,api);
   assert.equal(result.status,want);
   if (want==='ready') Object.assign(input,{pr:String(result.number),expected_head:result.head,expected_base:result.base});
 };
 return x;
}
test('one-shot waits, retried CI, approval, conflict, updated head, duplicate delivery',async()=>{
 const x=fixture();x.missing=true;await x.step('ci_missing');
 x.missing=false;await x.step('ci_running');
 x.run='completed';x.conclusion='failure';await x.step('ci_failed');
 x.conclusion='success';x.review='REVIEW_REQUIRED';await x.step('approval');
 x.review='APPROVED';x.prs[0].mergeable=false;await x.step('conflict');
 x.prs[0].mergeable=true;x.prs[0].head.sha='d'.repeat(40);await x.step('candidate_missing');
 x.head=x.prs[0].head.sha;x.prs[0].mergeable_state='unstable';await x.step('ci_unknown');
 x.prs[0].mergeable_state='clean';await x.step('ready');await x.step('merged');await x.step('merged');
 assert.equal(x.creates,1);assert.equal(x.merges,1);
});
test('changed head, base, wrong release and ordinary PR cannot merge',async()=>{
 for(const kind of ['head','base','body','repo']){
 const x=fixture();await x.step('ci_running');x.run='completed';
 if(kind==='head'||kind==='base')await x.step('ready');
 if(kind==='head')x.drift=true;
 if(kind==='base')x.main='f'.repeat(40);
 if(kind==='body')x.prs[0].body='unrelated';
 if(kind==='repo')x.prs[0].head.repo.full_name='other/nerv';
 await x.step(['head','base'].includes(kind)?'changed':'binding_error');
 assert.equal(x.merges,0);
 }
});

test('a merge reservation cannot reuse old CI, an unrelated PR, a missing gate or revoked approval',async()=>{
 for(const [change,want] of [
   [{runHead:'f'.repeat(40)},'ci_missing'],
   [{otherPR:true},'ci_missing'],
   [{noGate:true},'ci_unknown'],
   [{oldBase:true},'behind'],
   [{newer:true},'ci_running'],
   [{gate:{run_attempt:1}},'ci_unknown'],
   [{gate:{run_id:41}},'ci_unknown'],
   [{gate:{head_sha:'e'.repeat(40)}},'ci_unknown'],
   [{gate:{status:'queued'}},'ci_running'],
   [{run:'in_progress'},'ci_running'],
   [{conclusion:'failure'},'ci_failed'],
   [{review:'CHANGES_REQUESTED'},'approval']
 ]){
   const x=fixture();
   x.run='completed';
   await x.step('ready');
   Object.assign(x,change);
   await x.step(want);
   assert.equal(x.merges,0);
 }
});

test('unstable distinguishes running, failed and unavailable checks',async()=>{
 const x=fixture();
 x.run='completed';
 await x.step('ready');
 x.prs[0].mergeable_state='unstable';
 x.checks=[{status:'in_progress'}];
 await x.step('ci_running');
 x.checks=[{status:'completed',conclusion:'failure'}];
 await x.step('ci_failed');
 x.checks=[];
 await x.step('ci_unknown');
 assert.equal(x.merges,0);
});

test('lost write responses reconnect to the same PR and verify both commits on main',async()=>{
 const x=fixture();
 x.lostCreate=true;
 await x.step('ci_unknown');
 await x.step('ci_running');
 assert.equal(x.creates,1);
 x.run='completed';
 await x.step('ready');
 x.lostMerge=true;
 x.lag=true;
 await x.step('ci_unknown');
 await x.step('verifying');
 x.main=x.prs[0].merge_commit_sha;
 await x.step('merged');
 assert.equal(x.creates,1);
 assert.equal(x.merges,1);
});
