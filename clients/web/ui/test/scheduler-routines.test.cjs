'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('Unified scheduler routines UI: /agents canonical editor + /companions linked view + bridge + i18n parity', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8')
    + '\n' + fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatRoutinesPanel.java'), 'utf8');
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const shellJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js'), 'utf8');

  // 1. Canonical unified scheduler in /agents
  assert.match(agentsJava, /scheduler-routines-section/, 'Agents.java should render #scheduler-routines-section');
  assert.match(agentsJava, /routine-editor-form/, 'Agents.java should render #routine-editor-form');
  assert.match(agentsJava, /syncRoutineDeepLink/, 'Agents.java should parse ?seat=&new_routine=&edit_routine= deep links');
  assert.match(agentsJava, /can_manage_workspace_agents/, 'Agents.java should check can_manage_workspace_agents alongside Host.canManage()');
  assert.match(agentsJava, /pendingRoutineScroll[\s\S]*scrollIntoView\(\)/, 'Agents.java should auto-scroll #routine-editor-form into view on deep-link open');
  assert.match(agentsJava, /Host\.saveSchedulerRoutine/, 'Agents.java should call Host.saveSchedulerRoutine');
  assert.match(agentsJava, /Host\.toggleSchedulerRoutine/, 'Agents.java should call Host.toggleSchedulerRoutine');
  assert.match(agentsJava, /Host\.deleteSchedulerRoutine/, 'Agents.java should call Host.deleteSchedulerRoutine');
  assert.match(agentsJava, /Host\.runSchedulerRoutine/, 'Agents.java should call Host.runSchedulerRoutine');

  // 2. Linked companion routines view in /companions/<id> (Pattern B: no duplicate editor form, deep-link to /agents)
  assert.match(seatsJava, /renderSeatRoutinesPanel/, 'Seats.java should render assigned routines panel');
  assert.match(seatsJava, /seat-routines-panel/, 'Seats.java should include #seat-routines-panel');
  assert.match(seatsJava, /\/agents\?seat=/, 'Seats.java should deep-link to /agents?seat= for adding/editing routines');
  assert.match(seatsJava, /Host\.toggleSchedulerRoutine/, 'Seats.java should allow inline routine pause/enable toggle');
  assert.match(seatsJava, /Host\.runSchedulerRoutine/, 'Seats.java should allow inline routine immediate run');

  // 3. Bridge & JS API wiring
  for (const fn of ['saveSchedulerRoutine', 'toggleSchedulerRoutine', 'deleteSchedulerRoutine', 'runSchedulerRoutine']) {
    assert.ok(hostJava.includes(fn), `Host.java missing ${fn}`);
    assert.ok(shellJs.includes(`function ${fn}`), `10-workspace-and-releases.js missing ${fn}`);
  }
  assert.ok(shellJs.includes('/api/scheduler/routines'), 'shell JS should call /api/scheduler/routines');

  // 4. KO/EN i18n symmetry for agents-ui, seats-ui, shell-ui
  for (const mod of ['agents-ui', 'seats-ui', 'shell-ui']) {
    const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.ko.json`), 'utf8'));
    const en = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.en.json`), 'utf8'));
    assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), `${mod} KO/EN i18n keys must match`);
  }
});

test('CASE-NERV-508: #routine-editor-form aligns MD3 checkboxes on left and cancel/save actions on right in a single footer row', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');

  assert.match(agentsJava, /footer\.className\s*=\s*"routine-form-footer"/, 'Agents.java should wrap checks and actions in .routine-form-footer');
  assert.match(agentsJava, /HTMLElement checks\s*=\s*add\(footer,\s*"div",\s*""\)/, '.routine-form-checks should be inside .routine-form-footer');
  assert.match(agentsJava, /HTMLElement actions\s*=\s*add\(footer,\s*"div",\s*""\)/, '.routine-form-actions should be inside .routine-form-footer');
  assert.match(agentsJava, /add\(enabledWrap,\s*"md-checkbox",\s*""\)/, '#routine-enabled should use MD3 md-checkbox');
  assert.match(agentsJava, /add\(notifyWrap,\s*"md-checkbox",\s*""\)/, '#routine-notify should use MD3 md-checkbox');

  const cancelIdx = agentsJava.indexOf('cancelBtn.id = "routine-cancel-btn"');
  const saveIdx = agentsJava.indexOf('saveBtn.id = "routine-save-btn"');
  assert.ok(cancelIdx > 0 && saveIdx > cancelIdx, 'cancel button should precede primary save button in right-aligned footer');

  assert.match(
    css,
    /\.routine-form-footer\s*\{[^}]*display:\s*flex;[^}]*flex-wrap:\s*wrap;[^}]*align-items:\s*center;[^}]*justify-content:\s*space-between;/s,
    '.routine-form-footer must align checkboxes and actions on one wrapping horizontal line'
  );
  assert.match(
    css,
    /\.routine-form-actions\s*\{[^}]*justify-content:\s*flex-end;[^}]*margin-left:\s*auto;/s,
    '.routine-form-actions must stay right-aligned even when wrapped on narrow viewports'
  );
});

test('CASE-NERV-530: apiRequest uses showNotice() instead of undefined notice() for routine actions', () => {
  const shellJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js'), 'utf8');
  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');

  const apiReqMatch = shellJs.match(/async function apiRequest\([\s\S]*?\n  \}/);
  assert.ok(apiReqMatch, '10-workspace-and-releases.js should define apiRequest()');
  const apiReqBody = apiReqMatch[0];

  assert.doesNotMatch(apiReqBody, /\bnotice\s*\(/, 'apiRequest must not call undefined notice()');
  assert.match(apiReqBody, /showNotice\(opts\.pendingNotice,\s*false,\s*false\)/, 'apiRequest should show pendingNotice via showNotice()');
  assert.match(apiReqBody, /showNotice\(msg,\s*false,\s*true,\s*"success"\)/, 'apiRequest should show function doneNotice via showNotice()');
  assert.match(apiReqBody, /showNotice\(opts\.doneNotice,\s*false,\s*true,\s*"success"\)/, 'apiRequest should show string doneNotice via showNotice()');

  assert.doesNotMatch(shellJs, /(?<![.\w$])notice\s*\(/, '10-workspace-and-releases.js must not contain bare notice() calls');
  assert.doesNotMatch(consoleJs, /(?<![.\w$])notice\s*\(/, 'assembled console.js must not contain bare notice() calls');
});

test('CASE-NERV-533: system background scheduler lives in /settings diagnostics tab while /agents focuses on runtime activity and routines', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const settingsJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  const doctorJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsDoctorPanel.java'), 'utf8');

  // 1. /agents no longer renders system background scheduler jobs grid
  assert.doesNotMatch(agentsJava, /scheduler-jobs-grid/, 'Agents.java must not render system #scheduler-jobs-grid');
  assert.doesNotMatch(agentsJava, /"BACKGROUND SCHEDULER"/, 'Agents.java must not render system BACKGROUND SCHEDULER section');
  assert.doesNotMatch(agentsJava, /Host\.runSchedulerJob/, 'Agents.java must not trigger system Host.runSchedulerJob');
  assert.match(agentsJava, /scheduler-routines-section/, 'Agents.java must keep #scheduler-routines-section for companion autonomous routines');

  // 2. /settings renders system background scheduler in core/diagnostics tab and workspace settings
  assert.match(settingsJava, /panel\("settings-scheduler",\s*\(\)\s*->\s*doctorPanel\.renderBackgroundSchedulerPanel/, 'Settings.java must register settings-scheduler panel');
  assert.match(settingsJava, /"settings-scheduler":\s*\["core"\]/, 'settings-scheduler panel must belong to core/diagnostics tab');
  assert.match(settingsJava, /panel\("settings-ws-scheduler",\s*\(\)\s*->\s*doctorPanel\.renderBackgroundSchedulerPanel/, 'Settings.java must render settings-ws-scheduler in workspace scope');
  assert.match(doctorJava, /sec\.id\s*=\s*"settings-scheduler-panel"/, 'SettingsDoctorPanel.java must render #settings-scheduler-panel');
  assert.match(doctorJava, /grid\.id\s*=\s*"settings-scheduler-jobs-grid"/, 'SettingsDoctorPanel.java must render #settings-scheduler-jobs-grid');
  assert.match(doctorJava, /Host\.runSchedulerJob\(name\)/, 'SettingsDoctorPanel.java must wire Host.runSchedulerJob for immediate trigger');

  // 3. Symmetric KO/EN i18n keys for settings-ui background scheduler
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'settings-ui KO/EN i18n keys must match');
  for (const key of ['settings.schedulerTitle', 'settings.schedulerActive', 'settings.schedulerManual', 'settings.schedulerRunNow']) {
    assert.ok(ko[key] && en[key], `settings-ui missing symmetric i18n key ${key}`);
  }
});
