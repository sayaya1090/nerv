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
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js');
  const inboxJs = read('shell-ui/src/main/webapp/js/07-inbox-drawer.js');
  const actionsJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  const assembledJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(navJs, /function syncMobileContextChip\(data\)/);
  assert.match(navJs, /function openMobileContextPopover\(\)/);
  assert.match(navJs, /function closeMobileContextPopover\(\)/);
  assert.match(navJs, /closeBgOpsPopover\(\)/);
  assert.match(navJs, /closeInboxDrawer\(\{skipDockRestore:\s*true\}\)/);
  assert.match(navJs, /evt\.key === "Escape" && mobileContextPopoverOpen/);
  assert.match(inboxJs, /closeMobileContextPopover\(\)/);
  assert.match(actionsJs, /closeMobileContextPopover\(\)/);
  assert.match(assembledJs, /function syncMobileContextChip\(data\)/);
});

test('CASE-NERV-780: mobile CSS hides desktop #active-workspace/#zone selects at <=720px and shows compact ellipsis #mobile-context-chip', () => {
  const css = read('shell-ui/src/main/webapp/console.css');
  const hideMatch = /\.mobile-context-anchor\s*\{\s*display:\s*none;\s*\}/.exec(css);
  assert.ok(hideMatch, 'base .mobile-context-anchor { display: none; } must exist');
  assert.match(css, /\.toolbar\s*>\s*#active-workspace,\s*\.toolbar-controls\s*>\s*#zone\s*\{\s*display:\s*none\s*!important;\s*\}/);
  assert.match(css, /\.mobile-context-label\s*\{[^}]*text-overflow:\s*ellipsis;/);
  assert.match(css, /\.mobile-context-popover\s*\{[^}]*position:\s*fixed;/);

  // CASE-NERV-804: mobile @media (max-width: 720px) display: inline-flex must come AFTER base display: none in assembled console.css
  const showMatch = /\.mobile-context-anchor\s*\{\s*display:\s*inline-flex;/.exec(css);
  assert.ok(showMatch, 'mobile .mobile-context-anchor { display: inline-flex; } must exist');
  assert.ok(
    hideMatch.index < showMatch.index,
    `CASE-NERV-804: base .mobile-context-anchor { display: none; } (idx ${hideMatch.index}) must appear before mobile inline-flex override (idx ${showMatch.index}) in console.css`
  );

  const baseToolbarControls = /\.toolbar-controls\s*\{\s*display:\s*flex;[^}]*flex-wrap:\s*wrap;\s*\}/.exec(css);
  const mobileToolbarControls = /\.toolbar-controls\s*\{\s*width:\s*auto;[^}]*flex-wrap:\s*nowrap;\s*\}/.exec(css);
  assert.ok(baseToolbarControls && mobileToolbarControls, 'base and mobile .toolbar-controls rules must exist');
  assert.ok(
    baseToolbarControls.index < mobileToolbarControls.index,
    `CASE-NERV-804: base .toolbar-controls (idx ${baseToolbarControls.index}) must appear before mobile nowrap override (idx ${mobileToolbarControls.index}) in console.css`
  );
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
