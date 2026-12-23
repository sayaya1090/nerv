'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-426: /releases/new exposes #new-rel-auto-merge (default ON) and planRelease toast shows auto_merge_result summary', () => {
  const formJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java'), 'utf8');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-routing-api.js'), 'utf8');

  assert.match(formJava, /new-rel-auto-merge/, 'ReleasePlanForm.java should render #new-rel-auto-merge checkbox');
  assert.match(formJava, /auto_merge_prs/, 'ReleasePlanForm.java should send auto_merge_prs in POST /api/releases body');
  assert.match(routingJs, /auto_merge_result/, '00-core-routing-api.js planRelease doneNotice should display auto_merge_result summary');

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.ok(ko['releases.plan.autoMergePRs'], 'KO i18n missing releases.plan.autoMergePRs');
  assert.ok(en['releases.plan.autoMergePRs'], 'EN i18n missing releases.plan.autoMergePRs');
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'releases-ui KO/EN i18n keys must match');
});
