'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '..');
const inboxJava = fs.readFileSync(
  path.join(root, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java'),
  'utf8',
);
const cardJava = fs.readFileSync(
  path.join(root, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java'),
  'utf8',
) + '\n' + fs.readFileSync(
  path.join(root, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java'),
  'utf8',
);
const koI18n = JSON.parse(
  fs.readFileSync(path.join(root, 'inbox-ui/src/main/i18n/language.ko.json'), 'utf8'),
);
const enI18n = JSON.parse(
  fs.readFileSync(path.join(root, 'inbox-ui/src/main/i18n/language.en.json'), 'utf8'),
);

test('InboxDecisionCard renders target release, MD3 auto-merge md-switch, project select, and minute presets', () => {
  assert.match(cardJava, /className\s*=\s*"case-propose-edit-release"/, 'should render target release select');
  assert.match(cardJava, /values\(payload,\s*"active_releases"\)/, 'should populate target release select from active_releases');

  assert.match(cardJava, /add\(autoMergeWrap,\s*"md-switch",\s*""\)/, 'should use MD3 md-switch for auto-merge');
  assert.match(cardJava, /autoMergeSwitch\.className\s*=\s*"case-propose-edit-auto-merge"/, 'should tag auto-merge md-switch');
  assert.match(cardJava, /autoMergeSwitch\.setAttribute\("icons",\s*""\)/, 'md-switch should include icons attribute');
  assert.doesNotMatch(cardJava, /input.*checkbox/i, 'should not use native checkbox for auto-merge');

  assert.match(cardJava, /className\s*=\s*"case-propose-edit-project"/, 'should render workspace project select');
  assert.match(cardJava, /values\(payload,\s*"workspace_projects"\)/, 'should populate project select from workspace_projects');

  assert.match(cardJava, /case-propose-edit-minutes-presets/, 'should render minute presets bar');
  for (const mins of ['"45"', '"120"', '"240"', '"480"']) {
    assert.ok(cardJava.includes(mins), `should include ${mins} minute preset`);
  }
});

test('InboxDecisionCard wires new override fields into proposal_override payload and Inbox draft maps', () => {
  assert.match(inboxJava, /draftProposalReleases/, 'Inbox should track draftProposalReleases');
  assert.match(inboxJava, /draftProposalAutoMerge/, 'Inbox should track draftProposalAutoMerge');
  assert.match(inboxJava, /draftProposalProjects/, 'Inbox should track draftProposalProjects');

  assert.match(cardJava, /ov\.put\("target_release_id"/, 'should send target_release_id in proposal_override');
  assert.match(cardJava, /ov\.put\("auto_merge_on_verify"/, 'should send auto_merge_on_verify in proposal_override');
  assert.match(cardJava, /ov\.put\("project_id"/, 'should send project_id in proposal_override');
});

test('inbox-ui KO and EN i18n keys for caseProp extensions are symmetric', () => {
  const keys = [
    'inbox.caseProp.budgetPreset45m',
    'inbox.caseProp.budgetPreset2h',
    'inbox.caseProp.budgetPreset4h',
    'inbox.caseProp.budgetPreset8h',
    'inbox.caseProp.project',
    'inbox.caseProp.projectNone',
    'inbox.caseProp.targetRelease',
    'inbox.caseProp.targetReleaseNone',
    'inbox.caseProp.autoMergeLabel',
    'inbox.caseProp.autoMergeHint',
  ];
  for (const k of keys) {
    assert.ok(typeof koI18n[k] === 'string' && koI18n[k].length > 0, `missing ko i18n key: ${k}`);
    assert.ok(typeof enI18n[k] === 'string' && enI18n[k].length > 0, `missing en i18n key: ${k}`);
  }
});
