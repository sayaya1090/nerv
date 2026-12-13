const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.css switches release stage dependency graph to vertical column layout on mobile (<=768px)', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(
    css,
    /@media \(max-width: 768px\)\s*\{[\s\S]*?\.rel-pipe-wrap\s*\{[^}]*overflow-x:\s*visible;[\s\S]*?\.rel-pipe-columns\s*\{[^}]*flex-direction:\s*column;[\s\S]*?\.rel-pipe-col,\s*\.rel-pipe-plan-col\s*\{[^}]*width:\s*100%;/
  );
});

test('ReleasePipelineGraph draws vertical bottom-to-top edges with right-gutter bypass and redraws on resize', () => {
  const java = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java'),
    'utf8'
  );
  assert.match(java, /boolean verticalViewport = DomGlobal\.window\.innerWidth <= 768;/);
  assert.match(java, /boolean isVertical = verticalViewport \|\| tr\.top >= fr\.bottom - 4;/);
  assert.match(java, /double y1 = \(fr\.bottom - cr\.top\) \+ canvas\.scrollTop;/);
  assert.match(java, /double y2 = \(tr\.top - cr\.top\) \+ canvas\.scrollTop - 4;/);
  assert.match(java, /double gutterX = Math\.max\(rx1, rx2\) \+ 12 \+ \(verticalBypassIdx \* 8\);/);
  assert.match(java, /DomGlobal\.window\.addEventListener\("resize", resizeListener\);/);
  assert.match(java, /Host\.onPageCleanup\(\(\) -> \{[\s\S]*?removeEventListener\("resize", resizeListener\);/);
});
