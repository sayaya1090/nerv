'use strict';

// Consolidated static source/CSS regression guards for /cases UI.
// Consolidates:
//   - case-budget-presets-and-extend.test.cjs
//   - case-detail-cta-tab-sync.test.cjs
//   - case-output-kinds.test.cjs
//   - cases-no-duplicate-pipeline.test.cjs

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-242: Cases.java exposes #new-case-minutes with one-click presets outside advanced details and detail extend bar', () => {
  const src = readModuleJava(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const minIdx = src.indexOf('minInput.id = "new-case-minutes";');
  const advIdx = src.indexOf('HTMLDetailsElement advPanel =');
  assert.ok(minIdx > 0 && advIdx > 0, 'both #new-case-minutes and advPanel must exist');
  assert.ok(minIdx < advIdx, '#new-case-minutes must be rendered in the primary form before collapsed advPanel');

  assert.match(src, /presetBar\.id = "new-case-minutes-presets";/);
  for (const val of ['"45"', '"120"', '"240"', '"480"']) {
    assert.ok(src.includes(val), `expected time preset ${val} in Cases.java`);
  }

  assert.match(src, /extBar\.className = "case-budget-extend-bar";/);
  assert.match(src, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.extendCaseBudget\(cid, addMin\)/);
});

test('CASE-242: Host.java and console.js wire extendCaseBudget to POST /api/cases/{id}/extend-budget', () => {
  const hostSrc = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  const jsSrc = read('shell-ui/src/main/webapp/console.js');

  assert.match(hostSrc, /public static native void extendCaseBudget\(String caseId, int addMinutes\);/);
  assert.match(jsSrc, /function extendCaseBudget\(caseId, addMinutes\)/);
  assert.match(jsSrc, /\/extend-budget/);
});

test('CASE-NERV-655: CaseDetailPanel CTA buttons sync md-tabs activeTabIndex when switching to runs tab', () => {
  const src = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  assert.match(
    src,
    /cases\.cta\.viewRuns",\s*"실시간 실행 보기"\),\s*\(\)\s*->\s*selectTab\(id,\s*"runs",\s*true,\s*true\)/s,
    'cases.cta.viewRuns must call selectTab(id, "runs", true, true) so md-tabs activeTabIndex syncs'
  );
  assert.match(
    src,
    /cases\.cta\.startRun",\s*"수행 탭 열기"\),\s*\(\)\s*->\s*selectTab\(id,\s*"runs",\s*true,\s*true\)/s,
    'cases.cta.startRun must call selectTab(id, "runs", true, true) so md-tabs activeTabIndex syncs'
  );
  assert.doesNotMatch(
    src,
    /selectTab\(id,\s*"runs",\s*false,\s*true\)/,
    'no CTA handler should switch to runs tab with syncTabBar=false'
  );
});

test('Cases.java distinguishes auto_pr and assessment outputs from agent execution turns', () => {
  const src = readModuleJava(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  for (const token of [
    '"auto_pr".equals(mode)',
    '"assessment".equals(mode)',
    'item.setAttribute("data-output-kind"',
    'Labels.t("cases.autoPrActor"',
    'Labels.t("cases.autoPrBadge"',
    'Labels.t("cases.assessmentActor"',
    'Labels.t("cases.assessmentBadge"',
    'if (!isAutoPR && !isAssessment)'
  ]) {
    assert.ok(src.includes(token), `Cases.java must include ${token}`);
  }
});

test('console.css styles auto_pr and assessment output items distinctly', () => {
  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.agent-output-item\[data-output-kind="auto_pr"\]/);
  assert.match(css, /\.agent-output-item\[data-output-kind="assessment"\]/);
});

test('CASE-NERV-680: /cases omits redundant dynamicCasePipeline while retaining kanbanBoard', () => {
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const demoSmoke = read('demo/demo-smoke.cjs');
  const consoleE2E = read('test/console.cjs');

  assert.doesNotMatch(casesJava, /dynamicCasePipeline\s*\(/, 'Cases.java must not render duplicate dynamicCasePipeline');
  assert.doesNotMatch(casesJava, /panel\("pipeline"/, 'Cases.java must not register redundant pipeline panel');
  assert.doesNotMatch(casesJava, /SquadMatrix[.]render/);
  assert.match(casesJava, /kanbanBoard\(/, 'Cases.java must retain kanbanBoard');
  assert.doesNotMatch(demoSmoke, /\.stage-pipeline\s+\.pipeline-chip/, 'demo-smoke.cjs must not wait for removed .stage-pipeline');
  assert.doesNotMatch(consoleE2E, /\.stage-pipeline\s+\.pipeline-chip/, 'console.cjs must not wait for removed .stage-pipeline');
});
