'use strict';
// One observation per dispatch. Only the trusted main workflow supplies the token.
const sha = /^[0-9a-f]{40}$/;
async function sync(input, repo, api) {
  const {candidate, branch, release, intent, pr} = input;
  if (repo !== 'sayaya1090/nerv' || !sha.test(candidate) ||
      !/^release\/[a-zA-Z0-9_.-]+$/.test(branch) || !/^[a-zA-Z0-9_.-]+$/.test(release) ||
      !/^[a-f0-9]{32}$/.test(intent) || !/^\d+$/.test(pr)) throw Error('invalid binding');
  const marker = 'NERV back-merge ' + [release, candidate, intent].join(' ');
  const result = {status:'checking', number:Number(pr), origin:'reuse'};
  const stop = status => ({...result, status});
  const contains = async (tip, commit) => {
    if (!sha.test(tip) || !sha.test(commit)) return false;
    if (tip === commit) return true;
    const diff = await api('/compare/' + commit + '...' + tip);
    return diff.status === 'ahead' && diff.behind_by === 0 && diff.merge_base_commit?.sha === commit;
  };
  const main = async () => (await api('/git/ref/heads/main')).object.sha;
  const bound = p => p.number === result.number && p.head.repo?.full_name === repo &&
    p.base.repo?.full_name === repo && p.base.ref === 'main' && p.head.ref === branch &&
    p.body === marker && sha.test(p.head.sha) && sha.test(p.base.sha);
  const verify = async merge => {
    if (!sha.test(merge)) return stop('verifying');
    result.merge = merge;
    console.log('Verifying main',merge);
    const tip = await main();
    return stop(await contains(tip, merge) && await contains(tip, candidate) ? 'merged' : 'verifying');
  };
  try {
    if (!result.number) {
      const matches = await api('/pulls?state=all&base=main&head=' + encodeURIComponent(repo.split('/')[0]+':'+branch));
      let p = matches.find(p => p.body === marker);
      if (!p) {
        if (matches.some(p => p.state === 'open')) return stop('binding_error');
        if (await contains(await main(),candidate)) return stop('contained');
        const head = (await api('/git/ref/heads/'+branch)).object.sha;
        if (!await contains(head,candidate)) return stop('candidate_missing');
        p = await api('/pulls', {title:'Back-merge '+release, body:marker, head:branch, base:'main'}, 'POST');
        result.origin = 'created';
      }
      result.number = p.number;
    }
    console.log(result.origin,'PR',result.number,'checking conflicts and CI');
    const path = '/pulls/'+result.number;
    const inspect = async () => {
      const p = await api(path);
      if (!bound(p)) return 'binding_error';
      if (result.head && (result.head !== p.head.sha || result.base !== p.base.sha)) return 'changed';
      result.head=p.head.sha;
      result.base=p.base.sha;
      if (p.merged) return verify(p.merge_commit_sha);
      if (input.expected_head && input.expected_head !== '-' &&
          (input.expected_head !== result.head || input.expected_base !== result.base)) return 'changed';
      if (p.state !== 'open') return 'closed';
      if (!await contains(result.head,candidate)) return 'candidate_missing';
      if (p.mergeable === false || p.mergeable_state === 'dirty') return 'conflict';
      // A green aggregate alone is insufficient. Require an actual PR run of
      // ci.yml on this head and a successful pr-gate for its latest attempt.
      const runs = await api('/actions/workflows/ci.yml/runs?event=pull_request&head_sha='+result.head);
      const run = runs.workflow_runs.filter(r => r.head_sha === result.head &&
        r.event === 'pull_request' && r.head_repository?.full_name === repo &&
        r.pull_requests.some(x => x.number === p.number))
        .sort((a,b) => b.id - a.id)[0];
      if (!run) return 'ci_missing';
      // Validate after selecting the newest run. Never fall back to older green CI.
      if (!Number.isSafeInteger(run.id) || run.id <= 0 ||
          !Number.isSafeInteger(run.run_attempt) || run.run_attempt <= 0) return 'ci_unknown';
      result.ci=run.id;
      const link = run.pull_requests.find(x => x.number === p.number);
      if (link.head.sha !== result.head || link.base.ref !== 'main') return 'ci_missing';
      if (!sha.test(link.base.sha)) return 'ci_unknown';
      if (link.base.sha !== result.base) return 'behind';
      if (run.status !== 'completed') return 'ci_running';
      const jobs = await api('/actions/runs/'+run.id+'/jobs?filter=latest');
      const gates = jobs.jobs.filter(j => j.name === 'pr-gate');
      if (gates.length !== 1) return 'ci_unknown';
      const [gate] = gates;
      if (gate.run_id !== run.id || gate.run_attempt !== run.run_attempt ||
          gate.head_sha !== result.head) return 'ci_unknown';
      if (gate.status !== 'completed') return 'ci_running';
      if (gate.conclusion !== 'success' || run.conclusion !== 'success') return 'ci_failed';
      const review = await api('review', p.number);
      if (review === 'REVIEW_REQUIRED' || review === 'CHANGES_REQUESTED') return 'approval';
      if (review !== 'APPROVED' && review !== null) return 'ci_unknown';
      if (p.mergeable_state === 'unstable') {
        const checks = await api('/commits/'+result.head+'/check-runs?per_page=100');
        if (checks.check_runs.some(j => ['failure','timed_out','cancelled','action_required'].includes(j.conclusion))) return 'ci_failed';
        if (checks.check_runs.some(j => j.status !== 'completed')) return 'ci_running';
        return 'ci_unknown';
      }
      if (p.mergeable_state === 'behind') return 'behind';
      if (p.mergeable_state === 'blocked' || p.draft) return 'protected';
      if (!p.mergeable || p.mergeable_state !== 'clean') return 'checking';
      return '';
    };
    for (let i=0;i<2;i++) {
      const verdict = await inspect();
      if (verdict) return typeof verdict === 'string' ? stop(verdict) : verdict;
      // A separate, ledger-reserved merge dispatch binds the inspected pair.
      if (!input.expected_head || input.expected_head === '-' || !Number(pr)) return stop('ready');
    }
    if (await main() !== result.base) return stop('changed');
    console.log('Merging verified PR',result.number,result.head,result.base);
    const merged = await api(path+'/merge',{sha:result.head,merge_method:'merge'},'PUT');
    if (!merged.merged) return stop('protected');
    return await verify(merged.sha);
  } catch (err) {
    console.log('GitHub request failed',err.status || 'unavailable');
    if (err.status === 409) return stop('changed');
    if (err.status === 405) return stop('protected');
    return stop(result.merge ? 'verifying' : 'ci_unknown');
  }
}

// Only GitHub sets the actor fields. Dispatch inputs cannot grant authority.
function actorPolicy(env, input, now = Math.floor(Date.now()/1000)) {
  if (env.GITHUB_REPOSITORY !== 'sayaya1090/nerv' || env.GITHUB_REF !== 'refs/heads/main' ||
      env.GITHUB_EVENT_NAME !== 'workflow_dispatch' || env.GITHUB_RUN_ATTEMPT !== '1' ||
      !env.GITHUB_ACTOR || env.GITHUB_TRIGGERING_ACTOR !== env.GITHUB_ACTOR) return 'actor_denied';
  if (!env.TRUSTED_LOGINS?.trim()) return 'actor_missing';
  const logins = env.TRUSTED_LOGINS.split(',').map(v => v.trim().toLowerCase());
  if (!logins.every(v => /^[a-z0-9][a-z0-9-]*(?:\[bot\])?$/.test(v))) return 'actor_invalid';
  const actor = env.GITHUB_ACTOR.toLowerCase();
  if (!logins.includes(actor) || input.dispatch_actor?.toLowerCase() !== actor) return 'actor_mismatch';
  const age = now - Number(input.requested_at);
  if (!Number.isSafeInteger(age) || age < -60 || age > 900) return 'actor_expired';
  if (!/^[1-9]\d*$/.test(input.attempt)) return 'actor_denied';
  return 'allowed';
}

module.exports = sync;
module.exports.actorPolicy = actorPolicy;
if (require.main === module) {
  const {BACK_MERGE_TOKEN:token,GITHUB_REPOSITORY:repo,REQUEST,GITHUB_OUTPUT} = process.env;
  const policy = actorPolicy(process.env, JSON.parse(REQUEST));
  if (process.argv[2] === '--authorize') {
    require('node:fs').appendFileSync(GITHUB_OUTPUT, 'policy=' + policy + '\n');
    return;
  }
  if (policy !== 'allowed') throw Error(policy);
  if (!token) throw Error('back-merge environment token required');
  async function api(path,body,method='GET') {
    const gql = path === 'review';
    const res = await fetch('https://api.github.com'+(gql?'/graphql':'/repos/'+repo+path),{
      method:gql?'POST':method,redirect:'error',signal:AbortSignal.timeout(15000),
      headers:{Authorization:'Bearer '+token, 'Content-Type':'application/json'},
      body:JSON.stringify(gql?{query:'query($n:Int!){repository(owner:"sayaya1090",name:"nerv"){pullRequest(number:$n){reviewDecision}}}',variables:{n:body}}:body)
    });
    if (!res.ok) throw Object.assign(Error('github'),{status:res.status});
    const data=await res.json();
    if (data.errors) throw Error('graphql');
    return gql?data.data.repository.pullRequest.reviewDecision:data;
  }
  sync(JSON.parse(REQUEST),repo,api).then(r=>{
    const line=[r.status,r.number,r.origin,r.head||'-',r.base||'-',r.merge||'-',r.ci||0].join(' ');
    if (!/^[a-z0-9_ -]+$/.test(line)) throw Error('invalid result');
    console.log(line);
    require('node:fs').appendFileSync(GITHUB_OUTPUT,'result='+line+'\n');
  });
}
