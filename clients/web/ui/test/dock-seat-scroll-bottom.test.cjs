'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const JS_DIR = path.resolve(__dirname, '..', 'shell-ui', 'src', 'main', 'webapp', 'js');
const read = name => fs.readFileSync(path.join(JS_DIR, name), 'utf8');

test('CASE-NERV-1225: #dock-seat change resets pin-to-bottom and renders with forceBottom', () => {
  const boot = read('50-agent-dock-ui-and-boot.js');
  assert.match(
    boot,
    /seatSel\.addEventListener\("change",\s*\(\)\s*=>\s*\{[\s\S]*?dockSeatId = seatSel\.value;[\s\S]*?dockPinnedToBottom = true;[\s\S]*?renderDockMessages\(\{forceBottom:\s*true\}\);/
  );
});

test('CASE-NERV-1225: renderDockMessages tracks rendered seat, snaps to bottom on seat switch, and preserves scroll when scrolled up on same seat', () => {
  const render = read('48-agent-dock-render.js');
  assert.match(render, /function renderDockMessages\(\{forceBottom = false\} = \{\}\)/);
  assert.match(render, /const seatChanged = dockRenderedSeatId !== dockSeatId;/);
  assert.match(render, /const shouldStickToBottom = forceBottom \|\| seatChanged \|\| dockPinnedToBottom;/);
  assert.match(render, /if \(shouldStickToBottom\) \{\s*box\.scrollTop = box\.scrollHeight;\s*\} else \{\s*box\.scrollTop = prevScrollTop;\s*\}/);
  assert.match(render, /if \(shouldStickToBottom && messages\.length > 0\) \{\s*scrollDockToBottom\(true\);/);
});

test('CASE-NERV-1225: scrollDockToBottom(true) snaps synchronously and guards against stale scrollTop=0 events during replaceChildren', () => {
  const core = read('30-agent-dock-core.js');
  assert.match(core, /let dockForceScrollPending = false;/);
  assert.match(core, /if \(dockSuppressScrollSync > 0 \|\| dockForceScrollPending\) return;/);
  assert.match(core, /if \(force\) dockForceScrollPending = true;/);
  assert.match(core, /if \(force\) apply\(\);/);
  assert.match(core, /dockForceScrollPending = false;/);

  const sync = read('31-agent-dock-sync.js');
  assert.match(sync, /dockRenderedSeatId = "";\s*dockPinnedToBottom = true;\s*dockForceScrollPending = false;/);
});
