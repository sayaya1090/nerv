'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const cssDir = path.join(uiRoot, 'shell-ui/src/main/webapp/css');

function countTopLevelSelector(cssText, exactSelector) {
  let count = 0;
  const re = /^([.#][A-Za-z0-9_.,:\-\s>~+\[\]="'()]+?)\s*\{/gm;
  let m;
  while ((m = re.exec(cssText)) !== null) {
    const normalized = m[1].replace(/\s+/g, ' ').trim();
    if (normalized === exactSelector) count++;
  }
  return count;
}

test('CASE-NERV-635: consolidated CSS primitives have single authoritative top-level definitions without duplicate overrides', () => {
  const allCss = fs.readdirSync(cssDir)
    .filter(f => f.endsWith('.css'))
    .sort()
    .map(f => fs.readFileSync(path.join(cssDir, f), 'utf8'))
    .join('\n');

  const baseCss = fs.readFileSync(path.join(cssDir, '01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(cssDir, '01b-base-controls.css'), 'utf8');
  assert.equal(countTopLevelSelector(baseCss, '.eyebrow'), 1, '.eyebrow must not be duplicated in 01-base-and-shell.css');
  assert.equal(countTopLevelSelector(baseCss, '.empty'), 1, '.empty must not be duplicated in 01-base-and-shell.css');
  assert.equal(countTopLevelSelector(baseCss, '.inbox-option-detail'), 1, '.inbox-option-detail must not be duplicated');

  for (const sel of [
    '.rel-pipe-stage.tone-done',
    '.rel-pipe-stage.tone-error',
    '.rel-pipe-edge',
    '.case-assign-chips',
    '.issue-filter-toolbar',
    '.issue-triage-row',
    '.dock-drawer',
    '.dock-msg-meta',
    '.theme-toggle svg',
  ]) {
    assert.equal(countTopLevelSelector(allCss, sel), 1, `${sel} must have a single top-level definition across css/*.css`);
  }
});
