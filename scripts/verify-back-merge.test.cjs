'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const verify = require('./verify-back-merge.cjs');

function fixture() {
  const candidate='a'.repeat(40), head='b'.repeat(40), base='c'.repeat(40);
  const merge='d'.repeat(40), tip='e'.repeat(40), intent='1'.repeat(32);
  const args={release:'REL-1',candidate,branch:'release/v1',pr:12,created:20,merged:25,reviewer:'qa'};
  const repo={full_name:'sayaya1090/nerv'};
  const time = n => new Date(n*1000).toISOString();
  const pull={number:12,body:'NERV back-merge REL-1 '+candidate+' '+intent,
    user:{login:'writer'},merged_by:{login:'writer'},created_at:time(2),merged_at:time(12),merged:true,
    head:{repo,ref:args.branch,sha:head},base:{repo,ref:'main',sha:base},merge_commit_sha:merge};
  const data={
    '/pulls/12':pull,
    '/pulls/12/reviews?per_page=100':[{id:8,user:{login:'qa'},state:'APPROVED',commit_id:head,submitted_at:time(8)}],
    ['/git/commits/'+merge]:{sha:merge,parents:[{sha:base},{sha:head}]},
    '/git/ref/heads/main':{object:{sha:tip}},
    ['/compare/'+candidate+'...'+head]:{status:'ahead',behind_by:0,merge_base_commit:{sha:candidate}},
    ['/compare/'+merge+'...'+tip]:{status:'ahead',behind_by:0,merge_base_commit:{sha:merge}}
  };
  for (const [id,start,end] of [[20,1,3],[21,3,7],[25,10,13]]) {
    const path='/actions/runs/'+id, ci=id===21;
    const run=data[path]={id,repository:repo,head_repository:repo,status:'completed',conclusion:'success',
      path:'.github/workflows/'+(ci?'ci':'back-merge')+'.yml',event:ci?'pull_request':'workflow_dispatch',
      actor:{login:'dispatch'},triggering_actor:{login:'dispatch'},run_attempt:1,
      created_at:time(start),head_branch:ci?args.branch:'main',head_sha:ci?head:base,
      pull_requests:[structuredClone(pull)],display_title:'bm-'+intent+'-'+id};
    const job={id:id*10,name:ci?'pr-gate':'sync',run_id:id,run_attempt:1,head_sha:run.head_sha,
      started_at:time(start),completed_at:time(end),conclusion:'success'};
    const jobs=[job];
    if (!ci) jobs.push({...job,id:job.id+1,name:'bm-result '+(id===20?
      'ci_missing 12 created '+head+' '+base+' - 0':'merged 12 reuse '+head+' '+base+' '+merge+' 21')});
    data[path+'/jobs?filter=latest&per_page=100']={jobs};
  }
  return {data,check:()=>verify(async path=>data[path],args)};
}

test('audit binds creation, CI, approval, merge parents and main readback',async()=>{
  const result=await fixture().check();
  assert.deepEqual([result.create_job,result.gate,result.approval,result.merge_job],[200,210,8,250]);
});

test('audit rejects unrelated, incomplete, stale or superseded evidence',async()=>{
  for (const change of [
    d=>d['/pulls/12'].body='old merger',
    d=>d['/pulls/12'].merged_by.login='manual',
    d=>d['/actions/runs/20'].display_title='other',
    d=>d['/actions/runs/21'].event='push',
    d=>d['/actions/runs/21'].pull_requests[0].base.sha='f'.repeat(40),
    d=>d['/actions/runs/21'].run_attempt++,
    d=>d['/actions/runs/21/jobs?filter=latest&per_page=100'].jobs[0].conclusion='failure',
    d=>d['/pulls/12/reviews?per_page=100'].push({...d['/pulls/12/reviews?per_page=100'][0],state:'CHANGES_REQUESTED'}),
    d=>d['/pulls/12'].merged_at=new Date(30000).toISOString(),
    d=>d['/git/commits/'+'d'.repeat(40)].parents.reverse(),
    d=>d['/compare/'+'d'.repeat(40)+'...'+'e'.repeat(40)].behind_by++
  ]) {
    const {data,check}=fixture();
    change(data);
    await assert.rejects(check);
  }
});

test('audit requires both actor checks for connector rotation',async()=>{
  const {data,check}=fixture();
  const run=data['/actions/runs/25'];
  run.actor.login=run.triggering_actor.login='replacement';
  await assert.rejects(check);
  for(const id of [20,25]){
    const {jobs}=data['/actions/runs/'+id+'/jobs?filter=latest&per_page=100'];
    jobs.push({...jobs[0],id:id*10+2,name:'authorize'});
  }
  assert.equal((await check()).merge_actor,'replacement');
  run.run_attempt=2;
  await assert.rejects(check);
});
