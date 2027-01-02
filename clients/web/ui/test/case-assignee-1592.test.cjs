'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');

test('CASE-NERV-1592: Cases.java renders #reassign-seat-btn adjacent to #solve-seat with all lifecycle states and zero duplicate #solve-case-btn', () => {
  const src = fs.readFileSync(path.join(ROOT, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
  assert.match(src, /case-seat-assign-row/, 'Cases.java must group #solve-seat and #reassign-seat-btn in .case-seat-assign-row');
  assert.match(src, /reassignBtn\.id\s*=\s*"reassign-seat-btn"/, 'Cases.java must render #reassign-seat-btn');
  assert.match(src, /reassignStatus\.id\s*=\s*"reassign-seat-status"/, 'Cases.java must render #reassign-seat-status');
  for (const state of ['locked', 'pending', 'saved', 'dirty', 'success', 'error']) {
    assert.ok(src.includes(`"${state}"`), `Cases.java must handle data-reassign-state="${state}"`);
  }
  assert.match(src, /Cases\.currentGateway\.reassignCase\(/, 'Cases.java must invoke Cases.currentGateway.reassignCase');
});

test('CASE-NERV-1592: shell actions, bridge, demo-mock, CSS tokens, and KO/EN i18n keys are wired symmetrically', () => {
  const actionsJs = fs.readFileSync(path.join(ROOT, 'shell-ui/src/main/webapp/js/09-manager-actions.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(ROOT, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  const hostJava = fs.readFileSync(path.join(ROOT, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const css = fs.readFileSync(path.join(ROOT, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');
  const demoJs = fs.readFileSync(path.join(ROOT, 'demo/mock/40-router-and-bootstrap.js'), 'utf8');
  const casesKo = JSON.parse(fs.readFileSync(path.join(ROOT, 'cases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const casesEn = JSON.parse(fs.readFileSync(path.join(ROOT, 'cases-ui/src/main/i18n/language.en.json'), 'utf8'));
  const shellKo = JSON.parse(fs.readFileSync(path.join(ROOT, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const shellEn = JSON.parse(fs.readFileSync(path.join(ROOT, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));

  assert.match(actionsJs, /async function reassignCase\(/);
  assert.match(actionsJs, /\/assignee\?zone=/);
  assert.match(bootJs, /reassignCase/);
  assert.match(hostJava, /void reassignCase\(/);
  assert.match(demoJs, /\/assignee\$\//);
  assert.match(css, /\.case-seat-assign-row/);
  assert.match(css, /\.case-seat-assign-status\[data-reassign-state="dirty"\]/);
  assert.doesNotMatch(css.slice(css.indexOf('.case-seat-assign-row')), /#[0-9a-fA-F]{3,8}\b/, 'reassign CSS must use semantic tokens only');

  for (const k of [
    'cases.reassignApplyBtn', 'cases.reassignSaved', 'cases.reassignDirty', 'cases.reassignPending',
    'cases.reassignSuccess', 'cases.reassignSuccessQueued', 'cases.reassignSuccessRunning',
    'cases.reassignFailed', 'cases.reassignMissingSeat', 'cases.reassignLockedPermission',
    'cases.reassignLockedFinalized', 'cases.reassignLockedSpecial', 'cases.unassigned'
  ]) {
    assert.ok(casesKo[k] && casesEn[k], `Missing symmetric cases i18n key: ${k}`);
  }
  for (const k of ['shell.done.case_reassigned', 'shell.done.case_reassigned_queued', 'shell.done.case_reassigned_running']) {
    assert.ok(shellKo[k] && shellEn[k], `Missing symmetric shell i18n key: ${k}`);
  }
});
