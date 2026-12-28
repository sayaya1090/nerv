'use strict';

// Post-merge audit for Release QA. No checkout, dispatch or write requests.
const legacy = {repo:'sayaya1090/nerv',base:'main',branch_prefix:'release/',workflow:'back-merge.yml',ci_workflow:'ci.yml',required_check:'pr-gate'};
const sha = /^[a-f0-9]{40}$/;
function requireProof(ok, reason) {
  if (!ok) throw Error(reason);
}

async function verify(get, {release, candidate, branch, pr, created, merged, reviewer}, policy = legacy) {
  const {repo,base:baseRef,branch_prefix,workflow,ci_workflow,required_check}=policy;
  requireProof(/^[\w.-]+\/[\w.-]+$/.test(repo) && !repo.includes('..') && baseRef && branch_prefix &&
    branch.startsWith(branch_prefix) && branch !== baseRef && required_check && workflow && ci_workflow, 'invalid audit policy');
  requireProof(sha.test(candidate) && /^[\w./-]+$/.test(branch) && !branch.includes('..') &&
    /^[\w.-]+$/.test(release) && reviewer && [pr,created,merged].every(n =>
      Number.isSafeInteger(n) && n > 0) && created !== merged, 'invalid audit inputs');
  const pull = await get('/pulls/'+pr);
  const marker = 'NERV back-merge '+release+' '+candidate+' ';
  const intent = pull.body?.slice(marker.length);
  requireProof(pull.number === pr && pull.body === marker+intent && /^[a-f0-9]{32}$/.test(intent) &&
    pull.head.repo.full_name === repo && pull.base.repo.full_name === repo &&
    pull.head.ref === branch && pull.base.ref === baseRef && pull.merged === true &&
    pull.user.login && pull.merged_by.login === pull.user.login &&
    sha.test(pull.merge_commit_sha), 'release PR binding or merge missing');

  async function runProof(id, workflow, event) {
    const path = '/actions/runs/'+id;
    const run = await get(path);
    requireProof(run.id === id && run.repository.full_name === repo &&
      run.path === '.github/workflows/'+workflow && run.event === event &&
      run.status === 'completed' && run.conclusion === 'success' &&
      Number.isSafeInteger(run.run_attempt) && run.run_attempt > 0, 'unconfirmed '+workflow+' run');
    const {jobs} = await get(path+'/jobs?filter=latest&per_page=100');
    const job = prefix => {
      const matches = jobs.filter(j => prefix.endsWith(' ') ? j.name.startsWith(prefix) : j.name === prefix);
      const j = matches[0];
      requireProof(matches.length === 1 && j.run_id === id && j.run_attempt === run.run_attempt &&
        j.head_sha === run.head_sha && j.conclusion === 'success', 'missing or stale '+prefix+' job');
      return j;
    };
    return {run,job,hasAuth:jobs.some(j => j.name === 'authorize')};
  }
  async function dispatch(id, origin) {
    const {run,job,hasAuth} = await runProof(id,workflow,'workflow_dispatch');
    const title = 'bm-'+intent+'-';
    requireProof(run.head_branch === baseRef && run.display_title.startsWith(title) &&
      /^[1-9]\d*$/.test(run.display_title.slice(title.length)), 'dispatch identity mismatch');
    const sync = job('sync');
    const fields = job('bm-result ').name.split(' ');
    requireProof(fields.length === 8 && fields[2] === String(pr) && fields[3] === origin &&
      run.run_attempt === 1 && run.actor.login && run.actor.login === run.triggering_actor.login && sync.id > 0,
      'missing '+origin+' evidence');
    // Legacy evidence requires a single actor. Rotation requires both workflows' authorization jobs.
    const authorized = hasAuth && job('authorize').conclusion === 'success';
    return {fields,sync,authorized,actor:run.actor.login,attempt:Number(run.display_title.slice(title.length))};
  }
  const first = await dispatch(created,'created');
  const last = await dispatch(merged,'reuse');
  const [,status,,,head,base,merge,ciID] = last.fields;
  const ci = Number(ciID);
  const at = Date.parse(pull.merged_at);
  requireProof((first.actor === last.actor || (first.authorized && last.authorized)) && first.attempt < last.attempt && status === 'merged' &&
    head === pull.head.sha && sha.test(head) && sha.test(base) && merge === pull.merge_commit_sha &&
    Number.isSafeInteger(ci) && ci > 0 &&
    Date.parse(first.sync.started_at) <= Date.parse(pull.created_at) &&
    Date.parse(pull.created_at) <= Date.parse(first.sync.completed_at) &&
    Date.parse(last.sync.started_at) <= at && at <= Date.parse(last.sync.completed_at),
    'creation or merge outside its dispatch');
  const {run,job} = await runProof(ci,ci_workflow,'pull_request');
  const gate = job(required_check);
  requireProof(gate.id > 0 && run.head_sha === head && run.head_repository.full_name === repo &&
    Date.parse(pull.created_at) <= Date.parse(run.created_at) &&
    Date.parse(run.created_at) <= Date.parse(gate.completed_at) &&
    run.pull_requests.some(p => p.number === pr && p.head.sha === head &&
      p.base.ref === baseRef && p.base.sha === base) && Date.parse(gate.completed_at) <= at,
    'PR CI does not cover the merged revisions');
  const reviews = await get('/pulls/'+pr+'/reviews?per_page=100');
  requireProof(reviews.length < 100, 'review history may be incomplete');
  const approval = reviews.filter(r => ['APPROVED','CHANGES_REQUESTED','DISMISSED'].includes(r.state) &&
    r.user.login === reviewer && reviewer !== pull.user.login && Date.parse(r.submitted_at) <= at).at(-1);
  requireProof(approval?.state === 'APPROVED' && approval.commit_id === head && approval.id > 0 &&
    Date.parse(approval.submitted_at) >= Date.parse(pull.created_at),
    'independent approval missing for merged head');
  const commit = await get('/git/commits/'+merge);
  requireProof(commit.sha === merge && commit.parents.length === 2 &&
    commit.parents[0].sha === base && commit.parents[1].sha === head, 'merge parents changed');
  const tip = (await get('/git/ref/heads/'+encodeURIComponent(baseRef))).object.sha;
  for (const [from,to] of [[candidate,head],[merge,tip]]) {
    requireProof(sha.test(to), 'invalid revision');
    if (from === to) continue;
    const diff = await get('/compare/'+from+'...'+to);
    requireProof(diff.status === 'ahead' && diff.behind_by === 0 &&
      diff.merge_base_commit.sha === from, 'missing candidate or main ancestry');
  }
  return {repo,release,candidate,branch,pr,created,merged,head,base,merge,tip,ci,
    create_actor:first.actor,merge_actor:last.actor,create_job:first.sync.id,merge_job:last.sync.id,ci_attempt:run.run_attempt,
    gate:gate.id,approval:approval.id,merged_at:pull.merged_at,
    checked_at:new Date().toISOString()};
}

module.exports = verify;
if (require.main === module) {
  const [release,candidate,branch,pr,created,merged,reviewer] = process.argv.slice(2);
  const policy=JSON.parse(process.env.NERV_BACK_MERGE_POLICY || 'null') || legacy;
  const repo=policy.repo;
  const get = async path => {
    const token = process.env.GITHUB_TOKEN;
    requireProof(token, 'read-only GITHUB_TOKEN required');
    const response = await fetch('https://api.github.com/repos/'+repo+path, {
      method:'GET',redirect:'error',signal:AbortSignal.timeout(15000),
      headers:{Authorization:'Bearer '+token}
    });
    requireProof(response.ok, 'GitHub HTTP '+response.status);
    return response.json();
  };
  verify(get,{release,candidate,branch,pr:Number(pr),created:Number(created),merged:Number(merged),reviewer},policy)
    .then(result => console.log(JSON.stringify(result)))
    .catch(err => { console.error('UNVERIFIED',err.message); process.exitCode=1; });
}
