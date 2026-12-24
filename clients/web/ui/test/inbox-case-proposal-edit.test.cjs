const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const ROOT = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(ROOT, rel), 'utf8');

test('CASE-NERV-360: Inbox.java renders inline editable proposal form for case_propose and wires resolveCaseProposal', () => {
  const inboxJava = readModuleJava(ROOT, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  assert.match(inboxJava, /case-proposal-edit-details/, 'Inbox.java must render collapsible .case-proposal-edit-details');
  assert.match(inboxJava, /case-propose-edit-goal/, 'Inbox.java must provide editable goal field');
  assert.match(inboxJava, /case-propose-edit-details/, 'Inbox.java must provide editable details textarea');
  assert.match(inboxJava, /case-propose-edit-seat/, 'Inbox.java must provide editable assigned_seat md-outlined-select');
  assert.match(inboxJava, /case-propose-edit-minutes/, 'Inbox.java must provide editable max_minutes field');
  assert.match(inboxJava, /Host\.resolveCaseProposal\(caseId, id, key, snapshot, ov\.toString\(\)\)/, 'Inbox.java must invoke Host.resolveCaseProposal when edited');
  assert.match(inboxJava, /Host\.resolveQuick\(caseId, id, key, snapshot, ""\)/, 'Inbox.java must preserve 1-click Host.resolveQuick when unedited');

  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  assert.match(hostJava, /resolveCaseProposal\(String caseId, String decisionId, String option, String snapshot, String overrideJson\)/, 'Host.java must declare resolveCaseProposal native bridge');

  const apiJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  assert.match(apiJs, /async function resolveCaseProposal\(/, '05-core-routing-nav.js must implement resolveCaseProposal');
  assert.match(apiJs, /proposal_override:\s*proposalOverride\|\|undefined/, 'resolveDirective must pass proposal_override to /api/decisions/resolve');

  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.match(bootJs, /resolveQuick,\s*resolveCaseProposal,\s*resolveDirective/, 'NervConsole must export resolveCaseProposal');

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.case-proposal-edit-details\s*\{/, 'console.css must style .case-proposal-edit-details');
  assert.match(css, /\.case-proposal-edit-row\s*\{/, 'console.css must style .case-proposal-edit-row');

  const ko = JSON.parse(read('inbox-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('inbox-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'inbox-ui KO/EN i18n keys must be symmetric');
  for (const k of [
    'inbox.caseProp.editSummary',
    'inbox.caseProp.editedBadge',
    'inbox.caseProp.goal',
    'inbox.caseProp.details',
    'inbox.caseProp.seat',
    'inbox.caseProp.seatAuto',
    'inbox.caseProp.maxMinutes',
    'inbox.caseProp.reset',
  ]) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});
