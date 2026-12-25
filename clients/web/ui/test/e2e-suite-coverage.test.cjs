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
