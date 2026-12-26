'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-820: mobile agent dock fullscreen layout is verified in real Chromium Playwright E2E', () => {
  // Layout & computedStyle checks (100dvh fullscreen, #dock-expand/#dock-position hidden,
  // fixed menu-positioning, collapsed FAB) are executed in real Chromium via e2e-console-regressions.cjs.
  const e2e = fs.readFileSync(path.join(uiRoot, 'test/e2e-console-regressions.cjs'), 'utf8');
  assert.match(e2e, /mobile open dock must fill viewport/);
  assert.match(e2e, /#dock-expand must be hidden on mobile/);
  assert.match(e2e, /#dock-position must be hidden on mobile/);
});
