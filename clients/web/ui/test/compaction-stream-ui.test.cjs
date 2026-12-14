const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.js and console.css wire compaction badge and timeline rows', () => {
  const js = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(js, /\[compaction:start\]/);
  assert.match(js, /\[compaction:done\]/);
  assert.match(js, /dock-compacting-badge/);
  assert.match(js, /dock-compaction-row/);
  assert.match(js, /renderDockCompactionCard/);
  assert.match(js, /dock-compaction-progress-fill/);
  assert.match(js, /dock-compaction-before/);
  assert.match(js, /dock-compaction-after/);
  assert.match(js, /prev\.kind\s*===\s*"compaction"\s*&&\s*prev\.active/);
  assert.match(js, /t\("dock\.compacting"/);
  assert.match(js, /t\("dock\.compacted"/);
  assert.match(css, /\.dock-compacting-badge\s*\{/);
  assert.match(css, /\.dock-compacting-badge\s*\{[^}]*border-radius:\s*8px;/s);
  assert.match(css, /\.dock-compaction-row\s*\{[^}]*border-radius:\s*10px;/s);
  assert.match(css, /\.dock-compaction-before\s*\{/);
  assert.match(css, /\.dock-compaction-after\s*\{/);
  assert.match(css, /@keyframes nerv-compacting-pulse/);
});

test('Cases.java, View.java, and i18n JSON declare symmetric compaction labels', () => {
  const casesJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
  const viewJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'), 'utf8');
  assert.match(casesJava, /bool\(ar,\s*"compacting"\)/);
  assert.match(casesJava, /Labels\.t\("cases\.compacting"/);
  assert.match(viewJava, /\[compaction:start\]/);
  assert.match(viewJava, /\[compaction:done\]/);

  for (const [dir, keys] of [
    ['shell-ui/src/main/i18n', ['dock.compacting', 'dock.compacted']],
    ['ui-components/src/main/i18n', ['cases.compacting', 'cases.compacted']],
  ]) {
    const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, dir, 'language.ko.json'), 'utf8'));
    const en = JSON.parse(fs.readFileSync(path.join(uiRoot, dir, 'language.en.json'), 'utf8'));
    for (const k of keys) {
      assert.ok(typeof ko[k] === 'string' && ko[k].length > 0, `missing ko key ${k} in ${dir}`);
      assert.ok(typeof en[k] === 'string' && en[k].length > 0, `missing en key ${k} in ${dir}`);
    }
  }
});
