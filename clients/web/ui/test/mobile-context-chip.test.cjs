'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-780: index.html renders #mobile-context-chip and #mobile-context-popover while preserving #active-workspace and #zone', () => {
  const html = read('shell-ui/src/main/webapp/index.html');
  assert.match(html, /id="active-workspace"/);
  assert.match(html, /id="zone"/);
  assert.match(html, /id="mobile-context-chip"/);
  assert.match(html, /id="mobile-context-popover"/);
  assert.match(html, /id="mobile-context-ws-list"/);
  assert.match(html, /id="mobile-context-zone-list"/);
  assert.match(html, /data-zone-value="secure"/);
  assert.match(html, /data-zone-value="open"/);
});

test('CASE-NERV-780: shell-ui JS syncs workspace/zone into #mobile-context-chip and enforces mutual exclusion with inbox drawer and bg-ops popover', () => {
  const navJs = read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  const inboxJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const actionsJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  const assembledJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(navJs, /function syncMobileContextChip\(data\)/);
  assert.match(navJs, /function openMobileContextPopover\(\)/);
  assert.match(navJs, /function closeMobileContextPopover\(\)/);
  assert.match(navJs, /closeBgOpsPopover\(\)/);
  assert.match(navJs, /closeInboxDrawer\(\{skipDockRestore:\s*true\}\)/);
  assert.match(navJs, /evt\.key === "Escape" && DrawerStore\.isMobileContextOpen\(\)/);
  assert.match(inboxJs, /closeMobileContextPopover\(\)/);
  assert.match(actionsJs, /closeMobileContextPopover\(\)/);
  assert.match(assembledJs, /function syncMobileContextChip\(data\)/);
});

test('CASE-NERV-780 / CASE-NERV-813: mobile context chip exposes data-zone, data-workspace-id, data-popover-state and delegates real layout checks to Playwright E2E', () => {
  const navJs = read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  const e2e = read('test/e2e-console-regressions.cjs');

  assert.match(navJs, /setAttribute\("data-zone",\s*activeZone\)/);
  assert.match(navJs, /setAttribute\("data-workspace-id",/);
  assert.match(navJs, /setAttribute\("data-popover-state",\s*NERV_ENUMS\.POPOVER_STATE\.OPEN\)/);
  assert.match(navJs, /setAttribute\("data-popover-state",\s*NERV_ENUMS\.POPOVER_STATE\.CLOSED\)/);

  // Actual computed visibility, boundingBox height/width, and horizontal overflow are verified in real Chromium:
  assert.match(e2e, /getComputedStyle\(anchor\)\.display/);
  assert.match(e2e, /data-popover-state="open"/);
  assert.match(e2e, /assertNoHorizontalOverflow/);
});

test('CASE-NERV-780: shell-ui KO/EN i18n bundles define symmetric mobile context keys', () => {
  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const k of [
    'shell.mobileContext.toggle',
    'shell.mobileContext.title',
    'shell.mobileContext.newWorkspace',
  ]) {
    assert.ok(ko[k], `missing KO key: ${k}`);
    assert.ok(en[k], `missing EN key: ${k}`);
  }
});
