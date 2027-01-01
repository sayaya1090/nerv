'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-1567: aborted cases expose immediate resume CTA in header and mobile sticky bar without duplicating #solve-case-btn', () => {
  const detail = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  assert.match(detail, /boolean isAborted = bool\(row,\s*"aborted"\);/);
  assert.match(detail, /\(!"closed"\.equals\(state\)\s*\|\|\s*isAborted\)/, 'canTriggerSolve must allow aborted cases even when state is closed');
  assert.match(detail, /isAborted\s*\?\s*Labels\.t\("cases\.solveRerunBtn",\s*"다시 수행"\)\s*:\s*Labels\.t\("cases\.solveBtnShort",\s*"수행 맡기기"\)/);
  assert.match(detail, /data-solve-trigger",\s*"header"/);
  assert.doesNotMatch(detail, /data-solve-trigger",\s*"mobile-sticky"/, 'mobile sticky bar must not duplicate the primary resume button');
  assert.match(detail, /data-mobile-sticky-options",\s*"true"/);
  assert.match(detail, /if\s*\(disc instanceof HTMLDetailsElement\)\s*\(\(HTMLDetailsElement\)\s*disc\)\.open\s*=\s*true;/);

  const pkg = JSON.parse(read('test/package.json'));
  const target = 'node case-aborted-resume-mobile-browser.cjs';
  assert.equal((pkg.scripts.test.match(new RegExp(target, 'g')) || []).length, 1, 'test script must register case-aborted-resume-mobile-browser.cjs once');
  assert.equal((pkg.scripts['test:e2e'].match(new RegExp(target, 'g')) || []).length, 1, 'test:e2e script must register case-aborted-resume-mobile-browser.cjs once');
});
