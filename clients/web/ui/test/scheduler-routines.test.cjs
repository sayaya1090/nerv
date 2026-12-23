'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('Unified scheduler routines UI: /agents canonical editor + /companions linked view + bridge + i18n parity', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8')
    + '\n' + fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatRoutinesPanel.java'), 'utf8');
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const shellJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-and-releases.js'), 'utf8');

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
