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
    'shell-ui/src/main/webapp/js/30-agent-dock-core.js',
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

test('CASE-NERV-319: workspace-picker CSS uses dynamic --ws-picker-width, mobile clamp, and removes dead select rules', () => {
  const css = read('shell-ui/src/main/webapp/console.css');
  assert.doesNotMatch(css, /\.toolbar\s+select\.workspace-picker\b/, 'dead .toolbar select.workspace-picker rules must be removed');
  assert.match(css, /md-outlined-select\.workspace-picker\s*\{[^}]*width:\s*var\(--ws-picker-width/s, 'workspace-picker must bind width to --ws-picker-width');
  assert.match(css, /md-outlined-select\.workspace-picker\s*\{[^}]*max-width:\s*min\(44vw,\s*380px\)/s, 'workspace-picker must allow up to min(44vw, 380px) on desktop');
  assert.match(css, /md-outlined-select\.workspace-picker\s*\{[^}]*max-width:\s*min\(48vw,\s*220px\)/s, 'workspace-picker must clamp to min(48vw, 220px) on mobile');
  assert.match(css, /md-outlined-select\.dock-seat/, 'compact md-outlined-select.dock-seat styles must exist');
});

test('CASE-NERV-329: dock-seat md-outlined-select fixes 36px height, 18px pill shape, and Shadow DOM min-width override', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  assert.doesNotMatch(dockCss, /--md-outlined-select-text-field-container-shape:\s*9999px/, '9999px shape distorts 3-part outlined-field corners; use 18px');
  assert.match(dockCss, /md-outlined-select\.dock-seat[\s\S]*?height:\s*36px;/, 'dock-seat must pin 36px height');
  assert.match(dockCss, /--md-outlined-field-top-space:\s*6px;/, 'dock-seat must set real md-outlined-field top space token');
  assert.match(dockCss, /--md-outlined-field-bottom-space:\s*6px;/, 'dock-seat must set real md-outlined-field bottom space token');
  assert.match(dockCss, /--md-outlined-field-container-shape:\s*18px;/, 'dock-seat must set 18px pill corner shape');

  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  assert.match(guardJs, /:host\(\.dock-seat\)\s*\.field[\s\S]*?height:\s*36px\s*!important/, 'Shadow DOM guard must enforce 36px height on dock-seat field');
  assert.match(guardJs, /:host\(\.dock-seat\)[\s\S]*?:host\(\.workspace-picker\)[\s\S]*?min-width:\s*0\s*!important/, 'Shadow DOM guard must override 210px default min-width');
});

test('CASE-NERV-336: md-outlined-field and dock-seat prevent long session labels from overflowing select bounds', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  assert.match(dockCss, /md-outlined-select\.dock-seat[\s\S]*?overflow:\s*hidden;/, 'dock-seat host must clip overflow');

  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  assert.match(guardJs, /\.middle,\s*\.content,\s*\.content-slot\s*\{[^}]*overflow:\s*hidden\s*!important/s, 'md-outlined-field middle/content flex wrappers must clip overflow');
  assert.match(guardJs, /\.field,\s*\.container-overflow,\s*\.container,\s*\.middle,\s*\.content,\s*\.content-slot\s*\{[^}]*min-width:\s*0\s*!important/s, 'md-outlined-field flex wrappers must allow shrinking via min-width: 0');
  assert.match(guardJs, /#label\s*\{[^}]*max-width:\s*100%\s*!important[^}]*min-width:\s*0\s*!important/s, '#label must stay within 100% width for ellipsis truncation');
});

test('CASE-NERV-415: mobile dock switches #dock-seat/#dock-destination menu-positioning to fixed and caps menu height', () => {
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const bundledJs = read('shell-ui/src/main/webapp/console.js');
  const bundledCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(bootJs, /const mobileDockMQ = window\.matchMedia\?\.\("\(max-width: 960px\)"\);/, 'must observe <=960px mobile dock breakpoint');
  assert.match(bootJs, /const mode = mobileDockMQ\?\.matches \? "fixed" : "popover";/, 'must use fixed menu positioning on mobile and popover on desktop');
  assert.match(bootJs, /picker\.setAttribute\("menu-positioning", mode\);/, 'must update menu-positioning attribute on #dock-seat and #dock-destination');
  assert.match(bootJs, /mobileDockMQ\?\.addEventListener\?\.\("change", syncDockPickerPositioning\);/, 'must re-sync menu positioning on viewport resize');

  assert.match(guardJs, /@media \(max-width: 960px\)\s*\{\s*:host\(\.dock-seat\) md-menu\s*\{[^}]*max-height:\s*min\(44dvh,\s*280px\)\s*!important;[^}]*z-index:\s*80\s*!important;/s, 'Shadow DOM guard must cap mobile dock menu height and z-index');
  assert.match(dockCss, /--md-menu-container-max-height:\s*min\(44dvh,\s*280px\);/, 'mobile dock CSS must set --md-menu-container-max-height');
  assert.match(bundledJs, /syncDockPickerPositioning/, 'assembled console.js must include syncDockPickerPositioning');
  assert.match(bundledCss, /--md-menu-container-max-height:\s*min\(44dvh,\s*280px\);/, 'assembled console.css must include mobile dock menu max-height');
});

test('CASE-NERV-524: .dock-bar, .dock-seat, and .dock-context preserve right padding and ellipsis overflow for long labels', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  assert.match(dockCss, /\.dock-bar\s*\{[^}]*padding:\s*8px 12px;/s, '.dock-bar must provide balanced 12px horizontal padding');
  assert.match(
    dockCss,
    /md-outlined-select\.dock-seat,[\s\S]*?--md-outlined-field-trailing-space:\s*12px;[\s\S]*?--md-outlined-field-with-trailing-content-trailing-space:\s*12px;/,
    '.dock-seat must preserve 12px trailing space for long labels'
  );
  assert.match(
    dockCss,
    /\.dock-context\s*\{[^}]*flex:\s*0 1 auto;[^}]*min-width:\s*0;[^}]*padding:\s*0 12px;[^}]*overflow:\s*hidden;/s,
    '.dock-context must shrink safely with min-width: 0, overflow: hidden, and 12px horizontal padding'
  );
  assert.match(
    dockCss,
    /#dock-context-label\s*\{[^}]*flex:\s*1 1 auto;[^}]*min-width:\s*0;[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;/s,
    '#dock-context-label must truncate cleanly with ellipsis'
  );
  assert.match(
    dockCss,
    /\.agent-dock\.pos-right:not\(\.collapsed\)\s+\.dock-bar\s*\{[^}]*padding:\s*10px 14px;/s,
    'right-docked .dock-bar must maintain 14px horizontal padding'
  );
});

test('CASE-NERV-785: opening agent dock auto-syncs default companion (#dock-seat) and virtual session (#dock-destination) displayText', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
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

test('CASE-NERV-824: #dock-destination keeps right padding, 2-line supporting-text options, title tooltip, and flexible mobile layout', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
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
