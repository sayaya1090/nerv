'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-558: Agents.java renders companion workload summary cards with 24h/7d toggle, activity bar, recent & upcoming work', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(agentsJava, /values\(payload,\s*"companion_workloads"\)/, 'Agents.java must read companion_workloads from payload');
  assert.match(agentsJava, /sec\.id\s*=\s*"companion-workloads-panel"/, 'Agents.java must render #companion-workloads-panel');
  assert.match(agentsJava, /grid\.id\s*=\s*"companion-workloads-grid"/, 'Agents.java must render #companion-workloads-grid');
  assert.match(agentsJava, /data-workload-range/, 'Agents.java must render 24h/7d range switcher');
  assert.match(agentsJava, /workload-bar-cases/, 'Agents.java must render case activity bar segment');
  assert.match(agentsJava, /workload-bar-routines/, 'Agents.java must render routine activity bar segment');
  assert.match(agentsJava, /Host\.go\("\/cases\/"/, 'workload case item must navigate to case detail');

  for (const key of [
    'agents.workloadTitle',
    'agents.workloadSubtitle',
    'agents.workloadRange24h',
    'agents.workloadRange7d',
    'agents.workloadStatusRunning',
    'agents.workloadStatusScheduled',
    'agents.workloadStatusIdle',
    'agents.workloadSectionRecent',
    'agents.workloadSectionUpcoming',
    'agents.workloadMetricsSummary',
  ]) {
    assert.ok(agentsKo[key], `missing ko i18n key: ${key}`);
    assert.ok(agentsEn[key], `missing en i18n key: ${key}`);
  }

  assert.match(css, /\.workload-grid\s*\{[^}]*minmax\(min\(100%,\s*320px\),\s*1fr\)/s, 'workload-grid must prevent mobile horizontal overflow');
  assert.ok(consoleCss.includes('.companion-workloads-panel'), 'assembled console.css must include companion workload styles');
});

test('CASE-NERV-558: SquadMatrix.java surfaces active/running autonomous routine badges linked to /agents', () => {
  const matrixJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/SquadMatrix.java'), 'utf8');
  const compKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/i18n/language.ko.json'), 'utf8'));
  const compEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/i18n/language.en.json'), 'utf8'));
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(matrixJava, /\(int\)\s*num\(tm,\s*"active_routines"\)/, 'SquadMatrix must cast num() to int for active_routines');
  assert.match(matrixJava, /\(int\)\s*num\(tm,\s*"running_routines"\)/, 'SquadMatrix must cast num() to int for running_routines');
  assert.match(matrixJava, /rtBadge\.className\s*=\s*"team-routine-badge"/, 'SquadMatrix must render .team-routine-badge');
  assert.match(matrixJava, /Host\.go\("\/agents"\)/, 'clicking .team-routine-badge must navigate to /agents');

  for (const key of ['matrix.routineActive', 'matrix.routineRunning', 'matrix.routineBusy', 'matrix.routineNextHint']) {
    assert.ok(compKo[key], `missing ko i18n key: ${key}`);
    assert.ok(compEn[key], `missing en i18n key: ${key}`);
  }
  assert.ok(consoleCss.includes('.team-routine-badge'), 'assembled console.css must include .team-routine-badge');
});
