'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-619: inbox summary grid and option detail fields align columns across cards', () => {
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(
    baseCss,
    /\.inbox-summary-grid\s*\{[^}]*grid-template-columns:\s*repeat\(4,\s*minmax\(0,\s*1fr\)\);/s,
    '.inbox-summary-grid must use fixed equal-width tracks instead of auto-fit'
  );
  assert.match(
    baseCss,
    /\.inbox-option-detail\s+\.field\s*\{[^}]*grid-template-columns:\s*112px\s+minmax\(0,\s*1fr\);/s,
    '.inbox-option-detail .field (예상 결과 / 검토 위험) must use a fixed label column width so values align vertically across different cards and rows'
  );
  assert.ok(consoleCss.includes('.inbox-option-detail .field'), 'assembled console.css must include .inbox-option-detail .field alignment rule');
});

test('CASE-NERV-784: toolbar inbox toggle height matches dropdowns and drawer option detail fields stack cleanly', () => {
  const drawerCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(
    drawerCss,
    /\.inbox-drawer-toggle\s*\{[^}]*height:\s*56px;[^}]*\}/s,
    '.inbox-drawer-toggle desktop height must align with toolbar md-outlined-select dropdowns (56px)'
  );
  assert.match(
    drawerCss,
    /#inbox-drawer\s+\.inbox-option-row\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s,
    '#inbox-drawer .inbox-option-row must stack into a single column so action buttons do not crush detail fields'
  );
  assert.match(
    drawerCss,
    /#inbox-drawer\s+\.inbox-option-detail\s+\.field\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s,
    '#inbox-drawer .inbox-option-detail .field must stack label above value so expected_outcome never wraps 1 character per line'
  );
  assert.match(
    drawerCss,
    /#inbox-drawer\s+\.inbox-option-detail\s+\.field\s*>\s*:last-child\s*\{[^}]*word-break:\s*keep-all;/s,
    '#inbox-drawer .inbox-option-detail .field value must use word-break: keep-all'
  );
  assert.ok(consoleCss.includes('#inbox-drawer .inbox-option-row'), 'assembled console.css must include #inbox-drawer .inbox-option-row');
  assert.ok(consoleCss.includes('#inbox-drawer .inbox-option-detail .field'), 'assembled console.css must include #inbox-drawer .inbox-option-detail .field');
});

test('CASE-NERV-809: /inbox option lists use Container Query stacking and keep-all wrapping to prevent 1-char vertical columns at narrow card widths', () => {
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(
    baseCss,
    /\.inbox-options-list\s*\{[^}]*container-type:\s*inline-size;[^}]*container-name:\s*inbox-options;/s,
    '.inbox-options-list must declare container-type: inline-size for width-aware option stacking'
  );
  assert.match(
    baseCss,
    /@container\s+inbox-options\s*\(max-width:\s*640px\)\s*\{[\s\S]*?\.inbox-option-row\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);[\s\S]*?\.inbox-option-detail\s+\.field\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s,
    '@container inbox-options (max-width: 640px) must stack .inbox-option-row and .inbox-option-detail .field into 1 column'
  );
  assert.match(
    baseCss,
    /\.inbox-option-detail\s+\.field\s+strong\s*\{[^}]*word-break:\s*keep-all;[^}]*overflow-wrap:\s*break-word;/s,
    '.inbox-option-detail .field strong must use word-break: keep-all and overflow-wrap: break-word'
  );
  assert.ok(consoleCss.includes('@container inbox-options (max-width: 640px)'), 'assembled console.css must include @container inbox-options rule');
});
