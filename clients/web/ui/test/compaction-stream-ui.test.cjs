const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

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
  const casesJava = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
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

test('CASE-249: parseLiveRunStream allows at most one active compaction spinner and closes prior ones on output or done', () => {
  const src = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  const start = src.indexOf('function parseLiveRunStream(');
  const end = src.indexOf('function updateLiveDockMessage(');
  assert.ok(start > 0 && end > start, 'parseLiveRunStream function must exist');
  const parseLiveRunStream = new Function(`${src.slice(start, end)}\nreturn parseLiveRunStream;`)();

  const midStream = [
    '[compaction:start] part 1/2 · 120 chars · 2s',
    '[tool] read foo.go',
    '[compaction:start] part 2/2 · 400 chars · 6s',
    '[thinking] analyzing diff',
    '[compaction:start] part 1/3 · 80 chars · 2s',
  ].join('\n');
  const mid = parseLiveRunStream(midStream);
  const midCompactions = mid.blocks.filter(b => b.kind === 'compaction');
  assert.equal(midCompactions.length, 3);
  assert.equal(midCompactions.filter(b => b.active).length, 1, 'at most one compaction block may remain active');
  assert.equal(midCompactions[2].active, true);

  const doneStream = midStream + '\n[compaction:done] 120k → 30k (-75%)';
  const done = parseLiveRunStream(doneStream);
  const doneCompactions = done.blocks.filter(b => b.kind === 'compaction');
  assert.equal(doneCompactions.length, 3, 'compaction:done should update the active compaction block in-place');
  assert.equal(doneCompactions.filter(b => b.active).length, 0, 'no active compaction spinner may remain after done');
  assert.equal(doneCompactions[2].detail, '120k → 30k (-75%)');

  const uiSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/48-agent-dock-render.js'), 'utf8');
  assert.match(uiSrc, /Boolean\(blk\.active && (?:isLive|msg\.pending)\)/);
});
