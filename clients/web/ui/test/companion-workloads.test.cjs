'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-558 / CASE-NERV-577: Agents.java renders companion workloads as per-companion Kanban lanes with card deck stack', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(agentsJava, /values\(payload,\s*"companion_workloads"\)/, 'Agents.java must read companion_workloads from payload');
  assert.match(agentsJava, /boardSec\.id\s*=\s*"companion-workloads-panel"/, 'Agents.java must render #companion-workloads-panel');
  assert.match(agentsJava, /lanes\.id\s*=\s*"companion-workloads-grid"/, 'Agents.java must render #companion-workloads-grid');
  assert.match(agentsJava, /kanbanBoard\(/, 'Agents.java must use View.kanbanBoard for companion workloads');
  assert.match(agentsJava, /kanbanLaneWithIcon\(lanes,\s*seatId/, 'each companion must render as a Kanban lane');
  assert.match(agentsJava, /finishKanban\(lanes,\s*laneCounts\)/, 'workload Kanban must invoke finishKanban');
  assert.match(agentsJava, /workload-kcard/, 'work items must render as individual Kanban cards');
  assert.match(agentsJava, /workload-deck-trigger/, 'queued items >= 2 must render collapsible card deck trigger');
  assert.match(agentsJava, /workload-deck-layer layer-2/, 'card deck must render stacked back layers');
  assert.match(agentsJava, /aria-expanded/, 'card deck toggle must expose aria-expanded');
  assert.match(agentsJava, /data-workload-range/, 'Agents.java must render 24h/7d range switcher');
  assert.match(agentsJava, /workload-bar-cases/, 'Agents.java must render case activity bar segment');
  assert.match(agentsJava, /workload-bar-routines/, 'Agents.java must render routine activity bar segment');
  assert.match(agentsJava, /Host\.go\("\/cases\/"/, 'workload case card must navigate to case detail');

  for (const key of [
    'agents.workloadTitle',
    'agents.workloadSubtitle',
    'agents.workloadRange24h',
    'agents.workloadRange7d',
    'agents.workloadStatusRunning',
    'agents.workloadStatusScheduled',
    'agents.workloadStatusIdle',
    'agents.workloadSectionRunning',
    'agents.workloadSectionRecentDone',
    'agents.workloadSectionUpcoming',
    'agents.workloadDeckMore',
    'agents.workloadDeckExpand',
    'agents.workloadDeckCollapse',
    'agents.workloadOutcomeDone',
    'agents.workloadOutcomeError',
    'agents.workloadOutcomeQueued',
    'agents.workloadMetricsSummary',
  ]) {
    assert.ok(agentsKo[key], `missing ko i18n key: ${key}`);
    assert.ok(agentsEn[key], `missing en i18n key: ${key}`);
  }
  assert.deepEqual(Object.keys(agentsKo).sort(), Object.keys(agentsEn).sort());

  assert.match(css, /\.kanban-board\.workload-board\s*>\s*\.lanes\s*\{/, 'workload Kanban board must define lane min-width');
  assert.match(css, /\.workload-deck-layer\.layer-2\s*\{/, 'card deck CSS must style stacked back layers');
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)/, 'card deck animations must respect prefers-reduced-motion');
  assert.ok(consoleCss.includes('.workload-deck-layer'), 'assembled console.css must include card deck styles');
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
