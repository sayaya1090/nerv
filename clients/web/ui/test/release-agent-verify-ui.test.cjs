const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('ReleaseProjects exposes agent_auto milestone mode option, hint, and stage summary badge', () => {
  const src = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java'),
    'utf8'
  ) + '\n' + fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java'),
    'utf8'
  ) + '\n' + fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/StageMilestoneEditor.java'),
    'utf8'
  );
  assert.match(src, /Arrays\.asList\("ci_auto",\s*"script",\s*"agent_auto",\s*"manual"\)/);
  assert.match(src, /releases\.proj\.modeAgentAuto/);
  assert.match(src, /releases\.proj\.agentAutoHint/);
  assert.match(src, /MilestoneMode\.AGENT_AUTO\.matches\(mode\)/);
});

test('MilestoneKanban and MilestoneDetailModal link verification_case_id and show agent_auto badge', () => {
  const kanban = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java'),
    'utf8'
  );
  const modal = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java'),
    'utf8'
  );
  assert.match(kanban, /str\(m,\s*"verification_case_id"\)/);
  assert.match(kanban, /ms-verify-case-link/);
  assert.match(kanban, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/cases\/"\s*\+\s*URL\.encodePathSegment\(verificationCaseId\)\)/);
  assert.match(modal, /str\(m,\s*"verification_case_id"\)/);
  assert.match(modal, /ms-verify-case-link/);
  assert.match(modal, /MilestoneKanban\.renderVerification\(subMeta, m, mRel\)/);
  assert.match(kanban, /renderVerification\(stRow, m, mRel\)/);
  assert.match(modal, /workflowName \+ " SHA-256"/);
  assert.doesNotMatch(modal, /console-demo-pages|실제 Pages/);
  assert.match(modal, /bool\(report, "external"\)/);
  assert.match(modal, /num\(report, "samples"\) > 0 && !str\(report, "errors"\).isEmpty/);
  assert.match(kanban, /recoveryOnly\(m\) \? "recovery_only" : offline\(m\) \? "offline_call" : method/);
  for (const key of ["agentAutoBadge", "manualCompletion", "agentCompletion", "waivedCompletion", "unknownCompletion", "remaining"]) {
    assert.ok(kanban.includes("releases.ms." + key), key);
  }
  for (const key of ["completion_actor", "completion_reason", "remaining_todos", "remaining_checks", "waive_decision_id"]) {
    assert.ok(kanban.includes(key), key);
  }
});

test('Cases displays verification_target badge/link and ReleasePlanForm excludes verification cases', () => {
  const casesSrc = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
  const planSrc = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'),
    'utf8'
  );
  assert.match(casesSrc, /obj\(row,\s*"verification_target"\)/);
  assert.match(casesSrc, /case-verify-banner/);
  assert.match(casesSrc, /cases\.verifyTargetOpenRelease/);
  assert.match(planSrc, /obj\(c,\s*"verification_target"\)/);
  assert.match(planSrc, /if \(isVerificationCase\) continue;/);
});

test('manual closure requires a reason before optimistic update and preserves waiver approval', () => {
  const source = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/12-releases-and-peers.js'), 'utf8');
  const ms = {milestone_id: 'soak', mode: 'agent_auto', status: 'running'};
  const calls = [];
  let reason = null;
  const context = {
    mountedReleases: {body: {releases: [{release: {release_id: 'r', test_schedule: [ms]}}]}},
    workspaceID: 'nerv', workspaceRole: 'operator', t: (_, fallback) => fallback,
    submitting: false, window: {prompt: () => reason},
    postManagerAction: (_, body) => calls.push(body),
  };
  require('node:vm').runInNewContext(source, context);
  context.optimisticUpdateReleaseMilestone = () => calls.push('optimistic');
  context.updateReleaseMilestone('r', 'soak', 'passed');
  assert.deepEqual(calls, []);
  reason = 'maintenance';
  context.updateReleaseMilestone('r', 'soak', 'passed');
  context.updateReleaseMilestone('r', 'soak', 'waived', '', 'dec_1');
  assert.equal(calls[1].add_comment, reason);
  assert.equal(calls.length, 3, 'waiver must not move the card optimistically');
  assert.equal(calls[2].add_comment, reason);
  assert.equal(calls[2].waive_decision_id, 'dec_1');
});

test('waiver tracks non-submission and only confirms matching ledger state after refresh', () => {
  const source = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/12-releases-and-peers.js'), 'utf8');
  const gate = {milestone_id:'gate',mode:'agent_auto',status:'failed'};
  const notices = [], posts = [];
  let reason = null;
  const ctx = {
    mountedReleases:{body:{releases:[{release:{release_id:'rel',test_schedule:[gate]}}]}},
    workspaceID:'ws',workspaceRole:'operator',submitting:false,
    t: key => key, window:{prompt:()=>reason},
    postManagerAction: (_, body, options) => posts.push({body,options}),
    showNotice: msg => notices.push(msg),
  };
  require('node:vm').runInNewContext(source,ctx);
  const apply = () => ctx.updateReleaseMilestone('rel','gate','waived','','dec');
  apply();
  assert.equal(posts.length,0);
  reason = '  ';
  apply();
  assert.equal(notices.pop(),'shell.waiver.reason');
  reason = '  reviewed  ';
  ctx.submitting = true;
  apply();
  assert.equal(notices.pop(),'shell.waiver.busy');
  assert.equal(posts.length,0);
  ctx.submitting = false;
  apply();
  assert.equal(posts.length,1);
  assert.equal(posts[0].body.add_comment,'reviewed');
  const opts = posts[0].options;
  assert.equal(opts.queueable,false);
  assert.equal(opts.nonBlockingRefresh,false);
  assert.equal(opts.doneNotice,'');
  ctx.refresh = () => {};
  opts.onResult();
  assert.equal(notices.pop(),'shell.waiver.delayed');
  for (const [error, key] of [[{name:'TimeoutError'}, 'timeout'], [{status:403}, 'rejected'], [{message:'forbidden'}, 'forbidden']]) {
    assert.equal(opts.onError(error), true);
    assert.equal(notices.pop(), 'shell.waiver.' + key);
  }
  for (const [decision, savedReason] of [['other','reviewed'], ['dec','wrong'], ['dec','reviewed']]) {
    Object.assign(gate,{status:'waived',waive_decision_id:decision,completion_reason:savedReason});
    opts.afterRefresh();
  }
  assert.deepEqual(notices,['shell.waiver.unknown','shell.waiver.unknown','shell.waiver.saved']);
});

test('Publication approval is candidate-bound and cannot be queued offline', () => {
  const shell = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/12-releases-and-peers.js'), 'utf8');
  const update = shell.slice(shell.indexOf('function updateMilestoneMeta('), shell.indexOf('function uploadMilestoneAttachment('));
  const send = new Function('postManagerAction', 'workspaceID', update + '; return updateMilestoneMeta;')(
    (url, body, options) => ({url, body, options}), 'nerv');
  const scope = {kind:'offline_call', candidate_sha:'a'.repeat(40)};
  const result = send('rel', 'out-of-band-deploy', JSON.stringify({publication_scope:scope}));
  assert.deepEqual(result.body.publication_scope, scope);
  assert.equal(result.options.queueable, false);
  assert.equal(send('rel', 'other', '{}').options.queueable, true);
});

test('release retrospective is on demand, fresh and scoped to the initiating workspace', async () => {
  const shell = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/09-manager-actions.js'), 'utf8');
  const src = shell.slice(shell.indexOf('async function loadReleaseRetrospective'), shell.indexOf('async function loadConnectorCI'));
  const calls = [], results = [];
  const [load, switchWorkspace] = new Function('request', 'zone', 'workspaceID',
    src + '; return [loadReleaseRetrospective, () => { workspaceID = "other"; }];'
  )(async (url, opts) => { calls.push([url, opts]); return {release_id:'rel &'}; }, 'secure', 'nerv');
  assert.equal(calls.length, 0);
  await load('rel &', data => results.push(JSON.parse(data)));
  assert.deepEqual(calls[0], ['/api/releases?zone=secure&retrospective=rel%20%26', {skipEtag:true}]);
  const pending = load('rel &', data => results.push(JSON.parse(data)));
  switchWorkspace();
  await pending;
  assert.deepEqual(results, [{release_id:'rel &'}]);
});
