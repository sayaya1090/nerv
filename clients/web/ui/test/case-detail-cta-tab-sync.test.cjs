const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-655: CaseDetailPanel CTA buttons sync md-tabs activeTabIndex when switching to runs tab', () => {
  const src = fs.readFileSync(
    path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java'),
    'utf8'
  );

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
