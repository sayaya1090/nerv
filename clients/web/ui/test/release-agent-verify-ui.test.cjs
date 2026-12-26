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
  assert.match(modal, /releases\.ms\.agentAutoBadge/);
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
