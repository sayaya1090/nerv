'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('Unified scheduler routines UI: /work/routines canonical editor + /agents compact summary + bridge + i18n parity', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8')
    + '\n' + workJs;
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const shellJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js'), 'utf8');

  // 1. /agents renders compact summary bar & redirects legacy routine deep links to /work/routines (#1074)
  assert.match(agentsJava, /scheduler-routines-section/, 'AgentsSchedulerPanel should render #scheduler-routines-section summary bar');
  assert.match(agentsJava, /scheduler-manage-routines-btn/, 'AgentsSchedulerPanel should link to /work/routines via #scheduler-manage-routines-btn');
  assert.doesNotMatch(agentsJava, /scheduler-routines-grid/, 'AgentsSchedulerPanel must not render duplicate #scheduler-routines-grid');
  assert.doesNotMatch(agentsJava, /routine-editor-form/, 'AgentsSchedulerPanel must not render duplicate #routine-editor-form');
  assert.match(agentsJava, /syncRoutineDeepLink/, 'Agents.java should redirect legacy ?seat=&new_routine=&edit_routine= deep links');
  assert.match(agentsJava, /\/work\/routines\?edit_routine=/, 'Agents.java should redirect legacy edit_routine links to /work/routines');
  assert.match(agentsJava, /\/work\/routines\?new_routine=1/, 'Agents.java should redirect legacy new_routine links to /work/routines');
  assert.match(agentsJava, /can_manage_workspace_agents/, 'Agents.java should check can_manage_workspace_agents alongside Host.canManage()');

  // 2. Canonical routine editor and actions live in /work/routines (16-work.js)
  assert.match(workJs, /form\.id = "routine-editor-form"/, '16-work.js should render canonical #routine-editor-form in /work/routines');
  assert.match(workJs, /saveSchedulerRoutine\(/, '16-work.js should call saveSchedulerRoutine');
  assert.match(workJs, /toggleSchedulerRoutine\(/, '16-work.js should call toggleSchedulerRoutine');
  assert.match(workJs, /deleteSchedulerRoutine\(/, '16-work.js should call deleteSchedulerRoutine');
  assert.match(workJs, /runSchedulerRoutine\(/, '16-work.js should call runSchedulerRoutine');

  // 3. Linked companion routines view in /companions/<id> points to /work/routines
  assert.match(seatsJava, /workRenderer/);
  assert.match(seatsJava, /\/work\/routines\?new_routine=1/);
  assert.match(seatsJava, /toggleSchedulerRoutine/);
  assert.match(seatsJava, /runSchedulerRoutine/);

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
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');

  assert.match(workJs, /const footer = add\(form,\s*"div",\s*"",\s*"routine-form-footer"\)/, '16-work.js should wrap checks and actions in .routine-form-footer');
  assert.match(workJs, /const checks = add\(footer,\s*"div",\s*"",\s*"routine-form-checks"\)/, '.routine-form-checks should be inside .routine-form-footer');
  assert.match(workJs, /const actions = add\(footer,\s*"div",\s*"",\s*"routine-form-actions"\)/, '.routine-form-actions should be inside .routine-form-footer');
  assert.match(workJs, /add\(lbl,\s*"md-checkbox",\s*""\)/, 'routine checkboxes should use MD3 md-checkbox');

  const cancelIdx = workJs.indexOf('cancelBtn.id = "routine-cancel-btn"');
  const saveIdx = workJs.indexOf('saveBtn.id = "routine-save-btn"');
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

test('CASE-NERV-1074: /agents collapses empty warn/down fleet lanes into compact pills and updates companion tab label', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const shellKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const shellEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));

  assert.match(agentsJava, /syncCollapsedFleetLanes\(board,\s*lanesByState,\s*counts\)/, 'Agents.java must call syncCollapsedFleetLanes on render');
  assert.match(agentsJava, /agent-board-collapsed-summary/, 'Agents.java must render .agent-board-collapsed-summary');
  assert.match(agentsJava, /data-lane-collapsed/, 'Agents.java must toggle data-lane-collapsed on 0-count warn/down lanes');
  assert.match(agentsJava, /data-visible-lanes/, 'Agents.java must expose data-visible-lanes on .agent-board');
  assert.match(css, /\.agent-board \.lane\[data-lane-collapsed="true"\]/, 'CSS must hide collapsed fleet lanes');
  assert.match(css, /\.agent-board-collapsed-summary/, 'CSS must style .agent-board-collapsed-summary');

  assert.equal(shellKo['shell.companionTabs.agents'], '런타임');
  assert.equal(shellEn['shell.companionTabs.agents'], 'Runtimes');
  for (const key of ['agents.routinesSummaryTotal', 'agents.routinesSummaryActive', 'agents.routinesSummaryWarn', 'agents.routinesSummaryPaused', 'agents.routinesMovedHint', 'agents.routinesManageLink', 'agents.collapsedLanesAria']) {
    assert.ok(agentsKo[key] && agentsEn[key], `agents-ui missing symmetric i18n key ${key}`);
  }
});
