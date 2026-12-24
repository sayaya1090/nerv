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
