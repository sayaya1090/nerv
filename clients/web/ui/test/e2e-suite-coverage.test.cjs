'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const testDir = __dirname;
const read = name => fs.readFileSync(path.join(testDir, name), 'utf8');

test('CASE-NERV-783: e2e-console-regressions.cjs covers inbox drawer, batch resolve, releases, mobile viewports, dock stream, and shortcut guards', () => {
  const src = read('e2e-console-regressions.cjs');
  assert.match(src, /testInboxDrawerAndBatchResolve/);
  assert.match(src, /testReleasesMultiActiveAndPlanForm/);
  assert.match(src, /testMobileResponsiveAndSwimboard/);
  assert.match(src, /testDockStreamActivityReconnectAndShortcuts/);
  assert.match(src, /assertNoHorizontalOverflow/);
  assert.match(src, /page\.on\('pageerror'/);
  assert.match(src, /#inbox-drawer-toggle/);
  assert.match(src, /#companion-workloads-panel/);
  assert.match(src, /Control\+c/);
  assert.match(src, /routeWebSocket/);
});

test('CASE-NERV-783 / CASE-NERV-805: test/package.json exposes test:e2e script wired to dock-stream.cjs, e2e-console-regressions.cjs, and inbox-drawer-layout.cjs', () => {
  const pkg = JSON.parse(read('package.json'));
  assert.ok(pkg.scripts && pkg.scripts['test:e2e'], 'package.json must define scripts["test:e2e"]');
  assert.match(pkg.scripts['test:e2e'], /dock-stream\.cjs/);
  assert.match(pkg.scripts['test:e2e'], /e2e-console-regressions\.cjs/);
  assert.match(pkg.scripts['test:e2e'], /inbox-drawer-layout\.cjs/);
  assert.match(pkg.scripts.test, /inbox-drawer-layout\.cjs/);

  const src = read('e2e-console-regressions.cjs');
  assert.match(src, /#release-predecessor-gap-banner/, 'E2E must verify #793 predecessor gap banner');
  assert.match(src, /#merge-predecessor-release-btn/, 'E2E must verify #793 one-click merge-predecessor button');
  assert.match(src, /workload-kcard-todo-step/, 'E2E must verify #790 todo step progress rendering');
  assert.match(src, /CASE-DUP-792/, 'E2E must verify #792 per-row done/queued deduplication');
  assert.match(src, /#mobile-context-chip/, 'E2E must verify #780/#804 mobile context chip');
});

test('CASE-NERV-805: .github/workflows/ci.yml runs scoped PR and complete release E2E checks', () => {
  const ciYml = fs.readFileSync(path.resolve(testDir, '../../../../.github/workflows/ci.yml'), 'utf8');
  const prUiIdx = ciYml.indexOf('  pr-ui-test:');
  const prGateIdx = ciYml.indexOf('  pr-gate:');
  const consoleSmokeIdx = ciYml.indexOf('  console-smoke:');
  assert.ok(prUiIdx >= 0 && prGateIdx > prUiIdx, 'pr-ui-test job must exist in ci.yml');
  assert.ok(consoleSmokeIdx > prGateIdx, 'console-smoke job must exist in ci.yml');

  const prUiSection = ciYml.slice(prUiIdx, prGateIdx);
  const consoleSmokeSection = ciYml.slice(consoleSmokeIdx);
  const smoke = read('../demo/ci-smoke.py');
  for (const section of [prUiSection, consoleSmokeSection]) {
    assert.match(section, /working-directory:\s*clients\/web\/ui\s/);
    assert.match(section, /node demo\/build-demo\.mjs build\/console demo\/dist \/[\s\S]+run: python3 demo\/ci-smoke\.py --with-e2e/);
  }
  assert.match(prUiSection, /UI_AREAS: .*needs\.changes\.outputs\.ui_areas/);
  assert.match(consoleSmokeSection, /UI_AREAS: all\s+run: python3 demo\/ci-smoke\.py --with-e2e/);
  assert.match(smoke, /TEST = UI \/ "test"/);
  assert.match(smoke, /runner = UI\.parents\[2\] \/ "scripts\/ci-e2e\.py"/);
  assert.match(smoke, /routes = pool\.submit\(subprocess\.run, \[sys\.executable, str\(runner\)\], cwd=TEST, check=True\)/);
  assert.match(smoke, /routes\.result\(\)/);
});
