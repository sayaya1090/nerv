'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-1223: Inbox.java excludes snapshot_token/global runtime states/selection from decision card keys and reconciles drawer in-place', () => {
  const inbox = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  assert.match(inbox, /String currentSnapshotToken\(\)/);
  assert.match(inbox, /buildDecisionPanelSignature\(/);
  assert.match(inbox, /syncBatchCheckboxInPlace\(/);
  assert.match(inbox, /syncAgentRuntimeBadgeInPlace\(/);
  assert.match(inbox, /reconcileDrawerItem\(/);
  assert.doesNotMatch(inbox, /container\.innerHTML\s*=\s*""/, 'drawer refresh must not wipe container.innerHTML');
  assert.doesNotMatch(inbox, /panel\("decision\/" \+ cardKey,[^;]*selectedBatchKeys\.contains\(cardKey\)/, 'decision card panel key must not include selection state');
  assert.doesNotMatch(inbox, /panel\("inbox-triage-toolbar",[\s\S]{0,250}selectedBatchKeys\.size\(\)/, 'triage toolbar panel key must not include selectedBatchKeys.size()');
});

test('CASE-NERV-1223: InboxDecisionCard and InboxDecisionActions read latest snapshot token dynamically on click', () => {
  const card = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  const actions = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionActions.java');
  assert.match(card, /host\.currentSnapshotToken\(\)/);
  assert.match(actions, /host\.currentSnapshotToken\(\)/);
});

test('CASE-NERV-1223: 07-inbox-drawer.js reconciles drawer cards by signature without wiping unchanged DOM', () => {
  const drawer = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  assert.match(drawer, /dataset\.drawerSig/);
  assert.match(drawer, /existingByKey/);
  assert.match(drawer, /body\.dataset\.inboxSnapshot/);
});
