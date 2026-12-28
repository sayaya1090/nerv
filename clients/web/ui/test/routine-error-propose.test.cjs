'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-559: Work routines editor wires #routine-propose-on-error and Inbox/Cases display routine source badges', () => {
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const inboxJava = fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java'), 'utf8')
    + '\n' + fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java'), 'utf8');
  const caseDetailJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java'), 'utf8');

  assert.match(workJs, /"routine-propose-on-error"/, '16-work.js must render #routine-propose-on-error checkbox');
  assert.match(workJs, /propose_case_on_error:/, '16-work.js must submit propose_case_on_error in routine save payload');
  assert.match(inboxJava, /str\(propSpec,\s*"source_routine_id"\)/, 'InboxDecisionCard must read source_routine_id from case_proposal');
  assert.match(inboxJava, /routine-source-badge/, 'InboxDecisionCard must render .routine-source-badge');
  assert.match(caseDetailJava, /str\(row,\s*"source_routine_id"\)/, 'CaseDetailPanel must read source_routine_id from case row');
  assert.match(caseDetailJava, /id\s*=\s*"case-source-routine-badge"/, 'CaseDetailPanel must render #case-source-routine-badge');

  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  const inboxKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const inboxEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/i18n/language.en.json'), 'utf8'));
  const casesKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const casesEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/i18n/language.en.json'), 'utf8'));

  assert.ok(agentsKo['agents.routineProposeOnErrorLabel'] && agentsEn['agents.routineProposeOnErrorLabel']);
  assert.ok(inboxKo['inbox.caseProp.sourceRoutineBadge'] && inboxEn['inbox.caseProp.sourceRoutineBadge']);
  assert.ok(casesKo['cases.sourceRoutineLabel'] && casesEn['cases.sourceRoutineLabel']);
});
