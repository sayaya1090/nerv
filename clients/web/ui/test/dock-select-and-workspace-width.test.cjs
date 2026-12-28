'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-319: index.html has no native <select> and uses md-outlined-select popover for dock pickers', () => {
  const html = read('shell-ui/src/main/webapp/index.html');
  assert.doesNotMatch(html, /<select\b/i, 'index.html must not contain any native <select> element');
  assert.match(html, /<md-outlined-select\b[^>]*id="dock-seat"[^>]*menu-positioning="popover"/, '#dock-seat must be an md-outlined-select with menu-positioning="popover"');
  assert.match(html, /<md-outlined-select\b[^>]*id="dock-destination"[^>]*menu-positioning="popover"/, '#dock-destination must be an md-outlined-select with menu-positioning="popover"');
});

test('CASE-NERV-319: dock pickers populate md-select-option and sync selected attribute in console.js', () => {
  for (const rel of [
    'shell-ui/src/main/webapp/js/31-agent-dock-sync.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = read(rel);
    assert.match(js, /function makeDockMdSelectOption\(/, `${rel} must define makeDockMdSelectOption`);
    assert.match(js, /function syncDockMdSelectValue\(/, `${rel} must define syncDockMdSelectValue`);
  }
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.doesNotMatch(bootJs, /new Option\(/, 'syncDockDestination must use md-select-option instead of native Option');
  assert.doesNotMatch(bootJs, /selectedOptions/, 'syncDockDestination must not rely on native select.selectedOptions');
  assert.match(bootJs, /destination\.addEventListener\("change"/, 'dock-destination must bind change listener via addEventListener');
  assert.match(bootJs, /seatSel\.addEventListener\("change"/, 'dock-seat must bind change listener via addEventListener');
});

test('CASE-NERV-319: computeWorkspacePickerWidthPx scales cleanly for short, long, and CJK workspace names', () => {
  const src = read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  const m = src.match(/function computeWorkspacePickerWidthPx\(label\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'computeWorkspacePickerWidthPx must exist in 06-mobile-context-and-workspace.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__fn = computeWorkspacePickerWidthPx;`, ctx);
  const fn = ctx.__fn;

  assert.equal(fn(''), 160);
  assert.equal(fn('nerv'), 160);
  const medium = fn('커머스 백엔드 플랫폼');
  assert.ok(medium > 180 && medium < 380, `expected medium CJK name width between 180 and 380, got ${medium}`);
  assert.equal(fn('아주아주아주긴엔터프라이즈통합플랫폼워크스페이스이름입니다'), 380);
});

test('CASE-NERV-785: opening agent dock auto-syncs default companion (#dock-seat) and virtual session (#dock-destination) displayText', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js') + '\n' + read('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const bundledJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(coreJs, /function ensureDockSelectionSynced\(\)/, 'must define ensureDockSelectionSynced helper');
  assert.match(coreJs, /if \(dockOpen\) \{[\s\S]*?ensureDockSelectionSynced\(\);/, 'setDockDrawerOpen(true) must sync seat and destination selection');
  assert.match(coreJs, /sel\.updateComplete\.then\(/, 'syncDockMdSelectValue must re-sync selection after md-outlined-select updateComplete');
  assert.match(coreJs, /sel\.displayText !== labelText/, 'syncDockMdSelectValue must sync displayText so visible label is never blank');

  const resolveDefaultIdx = coreJs.indexOf('dockSeatId = dockSeats[0]?.seat_id || "";');
  const replaceChildrenIdx = coreJs.indexOf('sel.replaceChildren();', coreJs.indexOf('function applyDockSeatsRefreshResult'));
  assert.ok(resolveDefaultIdx > 0 && replaceChildrenIdx > resolveDefaultIdx, 'applyDockSeatsRefreshResult must resolve default dockSeatId before populating #dock-seat options');
  assert.ok(bundledJs.includes('function ensureDockSelectionSynced()'), 'assembled console.js must include ensureDockSelectionSynced');
});

test('CASE-NERV-820: workspace picker width, dock-seat 36px height, overflow, and mobile fixed menu-positioning are verified in real Chromium E2E', () => {
  const e2e = read('test/e2e-console-regressions.cjs');
  assert.match(e2e, /desktop #active-workspace width out of bounds/);
  assert.match(e2e, /desktop #dock-seat height must be ~36px/);
  assert.match(e2e, /desktop #dock-seat must not overflow/);
  assert.match(e2e, /#dock-seat must switch menu-positioning to fixed on mobile/);
  assert.match(e2e, /#dock-destination must switch menu-positioning to fixed on mobile/);
});

test('CASE-NERV-824: #dock-destination keeps right padding, 2-line supporting-text options, title tooltip, and flexible mobile layout', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js') + '\n' + read('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const e2e = read('test/e2e-console-regressions.cjs');

  assert.match(dockCss, /md-outlined-select#dock-destination\s*\{[\s\S]*?max-width:\s*min\(240px,\s*100%\)/);
  assert.match(dockCss, /--md-menu-item-leading-space:\s*14px;/);
  assert.match(dockCss, /--md-menu-item-trailing-space:\s*16px;/);
  assert.doesNotMatch(dockCss, /max-width:\s*136px;/, 'mobile .dock-seat must not be cramped to 136px');
  assert.match(guardJs, /:host\(\.dock-seat\)\s+#label\s*\{[^}]*padding-inline-end:\s*8px\s*!important;/s);
  assert.match(guardJs, /:host\(\.dock-seat\)\s+md-menu\s*\{[^}]*max-width:\s*min\(360px,\s*calc\(100vw - 24px\)\)\s*!important;/s);
  assert.match(coreJs, /function makeDockMdSelectOption\(value, label, selected = false, supportingText = ""\)/);
  assert.match(coreJs, /sup\.setAttribute\("slot", "supporting-text"\)/);
  assert.match(e2e, /Suite4 mobile 375px: #dock-destination must expand beyond cramped 136px cap/);
});

test('CASE-NERV-1093: mobile dock pickers sync menu width/max-width to trigger geometry, clear .is-opening transform, align 44px field height, and reposition on viewport changes', () => {
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const mobileCss = read('shell-ui/src/main/webapp/css/60-mobile-actions.css');
  const bundleJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(bootJs, /const syncDockPickerMenuGeometry = picker => \{/);
  assert.match(bootJs, /dockEl\?\.classList\.contains\("is-opening"\)/);
  assert.match(bootJs, /--__menu-min-width/);
  assert.match(bootJs, /--__menu-max-width/);
  assert.match(bootJs, /const repositionOpenDockPickers = \(\) => \{/);
  assert.match(bootJs, /window\.visualViewport\?\.addEventListener\?\.\("resize", repositionOpenDockPickers\)/);
  assert.match(guardJs, /@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?:host\(\.dock-seat\)\s+\.field\s*\{[^}]*height:\s*var\(--nerv-touch-size,\s*44px\)\s*!important;/s);
  assert.match(guardJs, /min-width:\s*var\(--__menu-min-width,\s*100%\)\s*!important;/);
  assert.match(guardJs, /max-width:\s*var\(--__menu-max-width,\s*min\(360px,\s*calc\(100vw - 24px\)\)\)\s*!important;/);
  assert.match(mobileCss, /\.dock-bar\s+\.dock-seat\s*\{[^}]*height:\s*var\(--nerv-touch-size\);/s);
  assert.ok(bundleJs.includes('const syncDockPickerMenuGeometry = picker =>'), 'assembled console.js must include syncDockPickerMenuGeometry');
});
