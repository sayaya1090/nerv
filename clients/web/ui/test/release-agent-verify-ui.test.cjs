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
  assert.match(kanban, /Host\.go\("\/cases\/"\s*\+\s*URL\.encodePathSegment\(verificationCaseId\)\)/);
  assert.match(modal, /str\(m,\s*"verification_case_id"\)/);
  assert.match(modal, /ms-verify-case-link/);
  assert.match(modal, /MilestoneKanban\.renderVerification\(subMeta, m\)/);
  assert.match(kanban, /renderVerification\(stRow, m\)/);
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
    window: {prompt: () => reason},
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
  assert.equal(calls[3].add_comment, reason);
  assert.equal(calls[3].waive_decision_id, 'dec_1');
});
