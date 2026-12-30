const test=require('node:test');
const assert=require('node:assert/strict');
const sync=require('./back-merge.cjs');
const original={repo:'sayaya1090/nerv',base:'main',branch_prefix:'release/',workflow:'back-merge.yml',ci_workflow:'ci.yml',required_check:'pr-gate',merge_method:'merge'};
function fixture(policy=original,branch='release/v1'){
 const repo=policy.repo, candidate='a'.repeat(40), base='b'.repeat(40), merge='c'.repeat(40);
 const input={candidate,branch,target:JSON.stringify(policy),intent:'a'.repeat(32),release:'REL-1',pr:'0'};
 const x={prs:[],creates:0,merges:0,review:null,run:'in_progress',conclusion:'success',main:base,head:candidate};
 const api=async(path,body,method)=>{
 if(path==='' && x.beforeFinalRead)x.beforeFinalRead(x.prs[0]);
 if(path==='')return {full_name:repo,private:!x.public,permissions:{push:true},allow_merge_commit:true};
 if(path==='/branches/'+policy.base)return {name:policy.base,protected:x.protected??(policy.verification!=='nerv_ci'),protection:{required_status_checks:{contexts:[policy.required_check]}}};
 if(path.startsWith('/contents/'))return {type:'file',path:'.github/workflows/'+policy.ci_workflow,sha:x.changedCI&&path.endsWith(x.head)?merge:base};
 if(path.startsWith('/pulls?'))return x.prs;
 if(path==='/git/ref/heads/'+policy.base)return {object:{sha:x.main}};
 if(path==='/git/ref/heads/'+branch)return {object:{sha:x.head}};
 if(path==='/pulls'){
 assert.equal(method,'POST');x.creates++;
 const p={number:1058,state:'open',head:{sha:x.head,ref:body.head,repo:{full_name:repo}},base:{sha:base,ref:body.base,repo:{full_name:repo}},body:body.body,mergeable:true,mergeable_state:'clean'};
 x.prs.push(p);
 if(x.lostCreate)throw Error('response lost after create');
 return p;
 }
 if(path==='/pulls/1058')return structuredClone(x.prs[0]);
 if(path.startsWith('/actions/workflows/'+policy.ci_workflow+'/runs?')){
   if(x.denied)throw Object.assign(Error(),{status:403});
   const run={path:'.github/workflows/'+policy.ci_workflow,event:'pull_request',head_repository:{full_name:repo},head_sha:x.runHead||x.head,
     pull_requests:x.otherPR?[]:structuredClone(x.prs),id:42,run_attempt:2,status:x.run,conclusion:x.conclusion};
   if(x.oldBase)run.pull_requests[0].base.sha='f'.repeat(40);
   const runs=x.missing?[]:[run];
   if(x.newer)runs.push({...run,id:43,status:'queued'});
   return {total_count:runs.length,workflow_runs:runs};
 }
 if(path==='/actions/runs/42/jobs?filter=latest&per_page=100')return {total_count:x.noGate?0:1,jobs:x.noGate?[]:[{
   name:policy.required_check,run_id:42,head_sha:x.head,run_attempt:2,status:'completed',conclusion:x.conclusion,...x.gate}]};
 if(path==='review'){if(x.afterReview)x.afterReview(x.prs[0]);if(x.drift)x.prs[0].head.sha='e'.repeat(40);return x.review}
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
   const result=await sync(input,repo,api,policy);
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

test('authorize emits only the policy code and sync rechecks before token use', t => {
  const fs = require('node:fs');
  const path = require('node:path');
  const {spawnSync} = require('node:child_process');
  const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'back-policy-'));
  t.after(() => fs.rmSync(dir, {recursive:true, force:true}));
  const env = {
    TRUSTED_POLICY:JSON.stringify(original), GITHUB_WORKFLOW_REF:"sayaya1090/nerv/.github/workflows/back-merge.yml@refs/heads/main",
    GITHUB_OUTPUT:path.join(dir,'result'), GITHUB_ACTOR:'robot', GITHUB_TRIGGERING_ACTOR:'robot',
    GITHUB_REPOSITORY:'sayaya1090/nerv', GITHUB_REF:'refs/heads/main',
    GITHUB_EVENT_NAME:'workflow_dispatch', GITHUB_RUN_ATTEMPT:'1', TRUSTED_LOGINS:'primary,robot',
    REQUEST:JSON.stringify({target:JSON.stringify(original),branch:'release/v1',attempt:'2',dispatch_actor:'robot',requested_at:String(Math.floor(Date.now()/1000))})
  };
  const run = (...args) => spawnSync(process.execPath, [require.resolve('./back-merge.cjs'), ...args], {env,encoding:'utf8'});
  assert.equal(run('--authorize').status,0);
  assert.equal(fs.readFileSync(env.GITHUB_OUTPUT,'utf8'),'policy=allowed\n');
  assert.match(run().stderr,/back-merge environment token required/);
  env.GITHUB_RUN_ATTEMPT='2';
  assert.equal(run('--authorize').status,0);
  assert.equal(fs.readFileSync(env.GITHUB_OUTPUT,'utf8'),'policy=allowed\npolicy=actor_denied\n');
  const denied = run();
  assert.notEqual(denied.status,0);
  assert.match(denied.stderr,/Error: actor_denied/);
  assert.doesNotMatch(denied.stderr,/primary|environment token required/);
});

test('actor policy requires a trusted dispatch on main, never a GitHub rerun',()=>{
 const env={TRUSTED_POLICY:JSON.stringify(original),GITHUB_WORKFLOW_REF:'sayaya1090/nerv/.github/workflows/back-merge.yml@refs/heads/main',GITHUB_ACTOR:'robot[bot]',GITHUB_TRIGGERING_ACTOR:'robot[bot]',GITHUB_REF:'refs/heads/main',
   GITHUB_REPOSITORY:'sayaya1090/nerv',GITHUB_EVENT_NAME:'workflow_dispatch',GITHUB_RUN_ATTEMPT:'1',
   TRUSTED_LOGINS:'previous, Robot[bot]'};
 const req={target:JSON.stringify(original),branch:'release/v1',dispatch_actor:'robot[bot]',requested_at:'1000',attempt:'2'};
 const check=(changes,inputs={})=>sync.actorPolicy({...env,...changes},{...req,...inputs},1100);
 assert.equal(check({}),'allowed');
 assert.equal(check({},{target:''}),'allowed');
 assert.equal(check({TRUSTED_POLICY:JSON.stringify({...original,required_check:'changed'})},{target:''}),'actor_denied');
 assert.equal(check({TRUSTED_POLICY:''}),'actor_denied');
 assert.equal(check({},{branch:'other/v1'}),'actor_denied');
 assert.equal(check({},{target:JSON.stringify({...original,required_check:'other'})}),'actor_denied');
 assert.equal(check({GITHUB_WORKFLOW_REF:'unrelated'}),'actor_denied');
 assert.equal(check({TRUSTED_LOGINS:'robot[bot]'}),'allowed');
 assert.equal(check({TRUSTED_LOGINS:''}),'actor_missing');
 assert.equal(check({TRUSTED_LOGINS:'robot[bot],*'}),'actor_invalid');
 assert.equal(check({TRUSTED_LOGINS:'robot[bot]x'}),'actor_invalid');
 assert.equal(check({TRUSTED_LOGINS:'robot'}),'actor_mismatch');
 assert.equal(check({},{dispatch_actor:'previous'}),'actor_mismatch');
 assert.equal(check({},{requested_at:'1'}),'actor_expired');
 for (const changes of [{GITHUB_ACTOR:'other',GITHUB_TRIGGERING_ACTOR:'other'},
   {GITHUB_TRIGGERING_ACTOR:'admin'},{GITHUB_RUN_ATTEMPT:'2'},{GITHUB_REPOSITORY:'other/repo'},
   {GITHUB_REF:'refs/heads/release/v1'},{GITHUB_EVENT_NAME:'push'}]) {
   assert.notEqual(check(changes),'allowed');
 }
});

test('alternate repository, branch, workflows and check stay bound through readback', async()=>{
 const policy={repo:'example/widget',base:'develop',branch_prefix:'ship/',workflow:'sync.yml',ci_workflow:'verify.yml',required_check:'quality-check',merge_method:'merge'};
 const x=fixture(policy,'ship/v2');
 await x.step('ci_running');
 x.run='completed';
 await x.step('ready');
 await x.step('merged');
 await x.step('merged');
 assert.equal(x.creates,1);
 assert.equal(x.merges,1);
});

test('explicit NERV CI binds private unprotected repository, exact latest run and final PR pair', async()=>{
 const policy={...original,verification:'nerv_ci'};
 for(const [flag,status] of Object.entries({public:'protected',protected:'protected',denied:'ci_unknown',
     changedCI:'binding_error',newer:'ci_running',missing:'ci_missing',noGate:'ci_unknown',oldBase:'behind'})){
   const x=fixture(policy);x.run='completed';x[flag]=true;
   await x.step(status);assert.equal(x.merges,0);
 }
 for(const change of [p=>p.base.sha='d'.repeat(40),p=>p.head.sha='e'.repeat(40),p=>p.draft=true,p=>p.state='closed']){
   const x=fixture(policy);x.run='completed';await x.step('ready');
   let n=0;x.beforeFinalRead=p=>{if(++n===2)change(p)};
   await x.step('changed');assert.equal(x.merges,0);
 }
 const changed=fixture(policy);changed.run='completed';await changed.step('ready');
 changed.afterReview=()=>{changed.newer=true};
 await changed.step('ci_unknown');assert.equal(changed.merges,0);
 const x=fixture(policy);
 await x.step('ci_running');x.run='completed';x.conclusion='cancelled';await x.step('ci_failed');
 x.conclusion='success';x.runHead='d'.repeat(40);await x.step('ci_unknown');
 x.runHead=null;await x.step('ready');await x.step('merged');await x.step('merged');
 assert.equal(x.creates,1);assert.equal(x.merges,1);
});
test('verification must be explicitly authorized on both sides',async()=>{
 for(const [policy,target] of [[original,'nerv_ci'],[{...original,verification:'nerv_ci'},'github']]){
   await assert.rejects(sync({target:JSON.stringify({...original,verification:target}),branch:'release/v1',
     candidate:'a'.repeat(40),release:'REL-1',intent:'b'.repeat(32),pr:'0'},original.repo,()=>assert.fail(),policy),/invalid binding/);
 }
});

test('default verification stops when GitHub protection disappears',async()=>{
 const x=fixture();x.run='completed';await x.step('ready');
 x.protected=false;await x.step('protected');assert.equal(x.merges,0);
});
