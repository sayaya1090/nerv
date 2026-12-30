const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const dashJsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js');
const agentsJavaPath = path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java');
const cssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css');
const mobileCssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css');
const demoMockPath = path.join(uiRoot, 'demo/mock/10-views-and-projections.js');
const koPath = path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json');
const enPath = path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json');

test('CASE-NERV-1396: dashboard JS, AgentsWorkloadMatrix.java, CSS, demo mock, and KO/EN i18n implement companion description and ratio legend/states consistently', () => {
  const dashJs = fs.readFileSync(dashJsPath, 'utf8');
  const agentsJava = fs.readFileSync(agentsJavaPath, 'utf8');
  const css = fs.readFileSync(cssPath, 'utf8');
  const mobileCss = fs.readFileSync(mobileCssPath, 'utf8');
  const demoMock = fs.readFileSync(demoMockPath, 'utf8');
  const ko = JSON.parse(fs.readFileSync(koPath, 'utf8'));
  const en = JSON.parse(fs.readFileSync(enPath, 'utf8'));

  for (const [name, src] of [['16-dashboard.js', dashJs], ['AgentsWorkloadMatrix.java', agentsJava]]) {
    assert.match(src, /workload-role-desc/, `${name} must render .workload-role-desc`);
    assert.match(src, /workload-ratio-block/, `${name} must render .workload-ratio-block`);
    assert.match(src, /workload-ratio-head/, `${name} must render .workload-ratio-head`);
    assert.match(src, /workload-ratio-title/, `${name} must render .workload-ratio-title`);
    assert.match(src, /workload-ratio-minutes/, `${name} must render .workload-ratio-minutes`);
    assert.match(src, /workload-ratio-legend/, `${name} must render .workload-ratio-legend`);
    assert.match(src, /workload-ratio-empty/, `${name} must render .workload-ratio-empty`);
    assert.match(src, /data-ratio-state/, `${name} must set data-ratio-state on ratio block/bar`);
    assert.match(src, /cases-only/, `${name} must handle cases-only ratio state`);
    assert.match(src, /routines-only/, `${name} must handle routines-only ratio state`);
    assert.match(src, /role",\s*"img"|setAttribute\("role",\s*"img"\)/, `${name} must expose accessible role="img" on .workload-bar`);
    assert.match(src, /agents\.workloadRatioLabel/, `${name} must use agents.workloadRatioLabel i18n key`);
    assert.match(src, /agents\.workloadRatioCaseItem/, `${name} must use agents.workloadRatioCaseItem i18n key`);
    assert.match(src, /agents\.workloadRatioRoutineItem/, `${name} must use agents.workloadRatioRoutineItem i18n key`);
    assert.match(src, /agents\.workloadRatioEmpty/, `${name} must use agents.workloadRatioEmpty i18n key`);
    assert.match(src, /agents\.workloadRatioAria/, `${name} must use agents.workloadRatioAria i18n key`);
    assert.match(src, /agents\.workloadContextRunning/, `${name} must support running work context fallback`);
    assert.match(src, /agents\.workloadContextRoutines/, `${name} must support active routines context fallback`);
    assert.match(src, /agents\.workloadContextScheduled/, `${name} must support scheduled context fallback`);
    assert.match(src, /agents\.workloadContextRole/, `${name} must support archetype role context fallback`);
    assert.match(src, /agents\.workloadContextIdle/, `${name} must support idle context fallback`);
  }

  for (const key of [
    'agents.workloadRatioLabel',
    'agents.workloadRatioCaseItem',
    'agents.workloadRatioRoutineItem',
    'agents.workloadRatioEmpty',
    'agents.workloadRatioAria',
    'agents.workloadContextRunning',
    'agents.workloadContextRoutines',
    'agents.workloadContextScheduled',
    'agents.workloadContextRole',
    'agents.workloadContextIdle'
  ]) {
    assert.ok(ko[key], `Missing KO i18n key: ${key}`);
    assert.ok(en[key], `Missing EN i18n key: ${key}`);
  }

  assert.match(demoMock, /responsibility:\s*s\.responsibility/, 'demo mock companionWorkloadsFor must pass seat responsibility');
  assert.match(css, /\.workload-role-desc\s*\{[^}]*-webkit-line-clamp:\s*2;/s, 'CSS must clamp .workload-role-desc to 2 lines');
  assert.match(css, /\.workload-ratio-block\s*\{/, 'CSS must style .workload-ratio-block');
  assert.match(css, /\.workload-ratio-legend\s*\{/, 'CSS must style .workload-ratio-legend');
  assert.match(css, /\.workload-bar\[data-ratio-state="empty"\]/, 'CSS must style empty ratio bar track');
  assert.match(mobileCss, /th\.workload-row-head\s+\.workload-ratio-block/, 'Mobile CSS must adjust .workload-ratio-block spacing');
});
