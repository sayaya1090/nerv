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

test('CASE-NERV-783: test/package.json exposes test:e2e script wired to dock-stream.cjs and e2e-console-regressions.cjs', () => {
  const pkg = JSON.parse(read('package.json'));
  assert.ok(pkg.scripts && pkg.scripts['test:e2e'], 'package.json must define scripts["test:e2e"]');
  assert.match(pkg.scripts['test:e2e'], /dock-stream\.cjs/);
  assert.match(pkg.scripts['test:e2e'], /e2e-console-regressions\.cjs/);
});
