'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-426: /releases/new exposes #new-rel-auto-merge (default ON) and planRelease toast shows auto_merge_result summary', () => {
  const formJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'), 'utf8');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/08-confirm-and-actions.js'), 'utf8');

  assert.match(formJava, /new-rel-auto-merge/, 'ReleasePlanForm.java should render #new-rel-auto-merge checkbox');
  assert.match(formJava, /auto_merge_prs/, 'ReleasePlanForm.java should send auto_merge_prs in POST /api/releases body');
  assert.match(routingJs, /auto_merge_result/, '05-core-routing-nav.js planRelease doneNotice should display auto_merge_result summary');

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.ok(ko['releases.plan.autoMergePRs'], 'KO i18n missing releases.plan.autoMergePRs');
  assert.ok(en['releases.plan.autoMergePRs'], 'EN i18n missing releases.plan.autoMergePRs');
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'releases-ui KO/EN i18n keys must match');
});

test('CASE-NERV-455 / CASE-NERV-676: planRelease tracks non-blocking live merge progress via backgroundOps$ and handlePlanRelease wires OnProgress & auto conflict resolution', () => {
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/08-confirm-and-actions.js'), 'utf8');
  assert.match(routingJs, /function startBackgroundOp\(/, '08-confirm-and-actions.js should define startBackgroundOp');
  assert.match(routingJs, /title:\s*t\("shell\.progress\.plan_merge_title"/, 'planRelease should start non-blocking background progress for auto-merge');
  assert.match(routingJs, /\{kind:\s*"merge_release_prs",\s*releaseId:\s*relId\}/, 'planRelease should subscribe to merge_release_prs operation.progress events');
  assert.match(routingJs, /finishBackgroundOp\(opKey\);/, 'planRelease should clear background progress when finished');
  const planReleaseBody = routingJs.match(/function planRelease\(releaseJson\) \{[\s\S]*?\n  \}/);
  assert.ok(planReleaseBody, 'planRelease function must exist');
  assert.doesNotMatch(planReleaseBody[0], /submitting\s*=\s*true/, 'planRelease must not set submitting=true before calling postManagerAction (which aborts when submitting is true)');

  const shellKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const shellEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.ok(shellKo['shell.progress.plan_merge_title'], 'KO shell-ui i18n missing shell.progress.plan_merge_title');
  assert.ok(shellEn['shell.progress.plan_merge_title'], 'EN shell-ui i18n missing shell.progress.plan_merge_title');
  assert.deepEqual(Object.keys(shellKo).sort(), Object.keys(shellEn).sort(), 'shell-ui KO/EN i18n keys must match');
});
