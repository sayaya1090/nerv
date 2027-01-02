'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const inboxDir = path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox');
const editorSrc = fs.readFileSync(path.join(inboxDir, 'InboxProposalEditor.java'), 'utf8');
const cardSrc = fs.readFileSync(path.join(inboxDir, 'InboxDecisionCard.java'), 'utf8');
const gatewaySrc = fs.readFileSync(path.join(inboxDir, 'InboxGateway.java'), 'utf8');
const actionsSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/09-manager-actions.js'), 'utf8');
const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/i18n/language.ko.json'), 'utf8'));
const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/i18n/language.en.json'), 'utf8'));

test('CASE-NERV-1599: InboxProposalEditor supports defect_create, defect_amend, case_propose, before/after view, and autofill without overwriting user edits', () => {
  assert.match(editorSrc, /"defect_create"/, 'must support defect_create mode');
  assert.match(editorSrc, /"defect_amend"/, 'must support defect_amend mode');
  assert.match(editorSrc, /proposal-before-after/, 'must render before/after comparison for existing case amendment');
  assert.match(editorSrc, /case-propose-fill-defaults-btn/, 'must expose fill defaults button');
  assert.match(editorSrc, /loadProposalDefaults\(/, 'must fetch defaults from single-source server endpoint');
  assert.match(editorSrc, /explicitRelCleared\s*=\s*edited\.contains\("target_release_id"\)/, 'autofill must never overwrite explicit release opt-out');
  assert.match(editorSrc, /explicitAutoMergeSet\s*=\s*edited\.contains\("auto_merge_on_verify"\)/, 'autofill must never overwrite explicit auto-merge opt-off');
  assert.match(editorSrc, /case-propose-edit-cancel/, 'must expose cancel edit button that resets without applying');
  assert.match(editorSrc, /proposal_target_changed/, 'must handle 409 concurrent target change diff and re-confirm');
  assert.match(editorSrc, /confirm_diff/, 'must pass confirm_diff on re-confirm approval');
  assert.match(editorSrc, /proposal_target_required/, 'must handle ambiguous/invalid target selection request');
});

test('CASE-NERV-1599: InboxDecisionCard enables edit-before-accept on both case_propose and approve_defect cards', () => {
  assert.match(cardSrc, /"approve_defect"/, 'must detect defect proposal approval option');
  assert.match(cardSrc, /inbox-edit-before-accept-btn/, 'must render Edit before accepting CTA');
  assert.match(cardSrc, /isEditableCaseProposal\s*=\s*\(kindEnum\.isCaseProposal\(\)\s*\|\|\s*isDefectProposal\)/, 'must enable proposal editor for both case_propose and defect proposals');
});

test('CASE-NERV-1599: Gateway and shell actions wire GET /api/inbox/proposal-defaults and structured resolveCaseProposalWithResult', () => {
  assert.match(gatewaySrc, /loadProposalDefaults\(/);
  assert.match(gatewaySrc, /resolveCaseProposalWithResult\(/);
  assert.match(actionsSrc, /\/api\/inbox\/proposal-defaults\?/);
  assert.match(actionsSrc, /preserveDirty:\s*true/);
  assert.match(actionsSrc, /proposal_already_resolved/);
});

test('CASE-NERV-1599: inbox-ui KO/EN proposal edit i18n keys are symmetric and non-empty', () => {
  const keys = [
    'inbox.caseProp.cancelEdit',
    'inbox.caseProp.acceptOriginal',
    'inbox.caseProp.editAndAccept',
    'inbox.caseProp.applyEditedAccept',
    'inbox.caseProp.fillDefaults',
    'inbox.caseProp.fillDefaultsApplied',
    'inbox.caseProp.fillDefaultsFailed',
    'inbox.caseProp.paths',
    'inbox.caseProp.criteria',
    'inbox.caseProp.checks',
    'inbox.caseProp.workspace',
    'inbox.caseProp.targetBranch',
    'inbox.caseProp.targetCase',
    'inbox.caseProp.targetCaseNone',
    'inbox.caseProp.targetAmbiguous',
    'inbox.caseProp.beforeAfterTitle',
    'inbox.caseProp.currentSaved',
    'inbox.caseProp.proposedAddition',
    'inbox.caseProp.conflictTitle',
    'inbox.caseProp.conflictDesc',
    'inbox.caseProp.confirmDiffApprove',
    'inbox.caseProp.scopeGuardNotice',
    'inbox.caseProp.recommendedSeat',
  ];
  for (const k of keys) {
    assert.ok(typeof ko[k] === 'string' && ko[k].trim().length > 0, `missing ko key: ${k}`);
    assert.ok(typeof en[k] === 'string' && en[k].trim().length > 0, `missing en key: ${k}`);
  }
});
