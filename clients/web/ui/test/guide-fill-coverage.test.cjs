'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const repoRoot = path.resolve(uiRoot, '..', '..', '..');

function extractFillFieldPriority(src) {
  const m = src.match(/function fillFieldPriority\(selector\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'fillFieldPriority must exist in 40-ui-guide-and-modals.js');
  const ctx = {};
  vm.runInNewContext(`${m[0]}; this.fn = fillFieldPriority;`, ctx);
  return ctx.fn;
}

test('fillFieldPriority orders runtime/role selectors before dependent model/workspace selectors', () => {
  const js = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/40-ui-guide-and-modals.js'), 'utf8');
  const prio = extractFillFieldPriority(js);

  assert.ok(prio('[data-seat-card="alpha"] .seat-switch-delegate') < prio('[data-seat-card="alpha"] .seat-model-select'));
  assert.ok(prio('[data-seat-card="alpha"] .seat-model-select') < prio('[data-seat-card="alpha"] .seat-custom-model-input'));

  assert.ok(prio('#judge-delegate') < prio('#judge-model-select'));
  assert.ok(prio('#judge-model-select') < prio('#judge-model'));

  assert.ok(prio('#new-seat-route') < prio('#new-seat-model-select'));
  assert.ok(prio('#new-seat-model-select') < prio('#new-seat-model'));

  assert.ok(prio('#user-role') < prio('#user-scope'));
  assert.ok(prio('#user-scope') < prio('#user-workspaces md-outlined-select[data-workspace="nerv"]'));

  assert.match(js, /\[data-seat-card=/, 'prepareFillContext must handle [data-seat-card=...] auto-navigation');
  assert.match(js, /details\.seat-switch-box/, 'prepareFillContext must auto-open details.seat-switch-box');
});

test('Seats.java exposes seat-switch selectors, ModelPicker rAF guard, and #team-roles-list data-guide-json', () => {
  const src = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  for (const token of [
    'seat-switch-delegate',
    'seat-switch-instructions',
    'seat-switch-reason',
    'listEl.id = "team-roles-list"',
    'listEl.setAttribute("data-guide-json", "true")',
    'listEl.addEventListener("nerv-guide-fill"',
    'modelSyncGen == gen && syncVal.equals(currentModVal)'
  ]) {
    assert.ok(src.includes(token), `Seats.java must include ${token}`);
  }
});

test('Cases, Releases, Inbox, and Hub expose canonical nerv_ui_guide fill selectors', () => {
  const pact = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseAdvancedOpsPanel.java'), 'utf8');
  for (const token of [
    'taskListWrap.id = "pact-tasks-list"',
    'taskListWrap.setAttribute("data-guide-json", "true")',
    'taskListWrap.addEventListener("nerv-guide-fill"',
    'pact-task-id', 'pact-task-seat', 'pact-task-class', 'pact-task-mode', 'pact-task-min', 'pact-task-runner', 'pact-task-non-goals'
  ]) {
    assert.ok(pact.includes(token), `CaseAdvancedOpsPanel.java must include ${token}`);
  }

  const triage = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java'), 'utf8');
  for (const token of ['issue-close-seat', 'issue-close-resolution', 'issue-close-comment']) {
    assert.ok(triage.includes(token), `IssueTriagePanel.java must include ${token}`);
  }

  const modal = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java'), 'utf8');
  for (const token of ['ms-modal-owner', 'ms-modal-due', 'ms-modal-label', 'ms-modal-att-title', 'ms-modal-att-url', 'ms-modal-comment', 'ms-modal-chk-add']) {
    assert.ok(modal.includes(token), `MilestoneDetailModal.java must include ${token}`);
  }

  const inbox = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  for (const token of ['decision-ask-seat', 'decision-ask-session', 'decision-ask-input']) {
    assert.ok(inbox.includes(token), `Inbox.java must include ${token}`);
  }

  const hub = fs.readFileSync(path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java'), 'utf8');
  for (const token of ['declass-case-input', 'declass-summary-input', 'submit-declass-btn']) {
    assert.ok(hub.includes(token), `Hub.java must include ${token}`);
  }

  const settingsAuth = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/20-settings-auth.js'), 'utf8');
  for (const token of [
    'select.className="user-workspace-role-select"',
    'select.dataset.workspace=ws.workspace_id',
    'role.addEventListener("input", setScope)',
    'role.addEventListener("change", setScope)'
  ]) {
    assert.ok(settingsAuth.includes(token), `20-settings-auth.js must include ${token}`);
  }

  const guideJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/40-ui-guide-and-modals.js'), 'utf8');
  assert.match(guideJs, /user-workspaces/, 'prepareFillContext must wait for #user-workspaces hydration on /settings');

  const guide = fs.readFileSync(path.join(repoRoot, 'docs/AGENT_GUIDE.md'), 'utf8');
  for (const token of [
    '.seat-switch-delegate',
    '#team-roles-list',
    '#pact-tasks-list',
    '.issue-close-seat',
    '.ms-modal-owner',
    '.decision-ask-input',
    '#user-workspaces md-outlined-select'
  ]) {
    assert.ok(guide.includes(token), `docs/AGENT_GUIDE.md must document ${token}`);
  }
});
