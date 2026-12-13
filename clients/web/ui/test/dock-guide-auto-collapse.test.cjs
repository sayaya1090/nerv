const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.js auto-collapses overlay/mobile dock before UI guide and restores after info-only tours', () => {
  const js = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
    'utf8'
  );
  assert.match(js, /function isDockOverlayCoveringViewport\(\)/);
  assert.match(js, /async function collapseOverlayDockForGuide\(\)/);
  assert.match(js, /setDockDrawerOpen\(false\)/);
  assert.match(js, /DOCK_CLOSE_ANIM_MS \+ 20/);
  assert.match(js, /function restoreDockAfterGuide\(\)/);
  assert.match(js, /dockAutoCollapsed = await collapseOverlayDockForGuide\(\);/);
  assert.match(js, /if \(dockAutoCollapsed && !hasFillCmd && totalFilled === 0\)\s*\{\s*restoreDockAfterGuide\(\);/);
});
