const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const panelEnginePath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js');
const progShellsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/16d-progressive-route-shells.js');
const inboxDrawerPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/07-inbox-drawer.js');
const motionCssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css');

test('CASE-NERV-1399: panel engine implements smooth section height controller, <details> open/close height animation, and keyed item enter/leave fade transitions', () => {
  const engine = fs.readFileSync(panelEnginePath, 'utf8');
  const prog = fs.readFileSync(progShellsPath, 'utf8');
  const drawer = fs.readFileSync(inboxDrawerPath, 'utf8');
  const css = fs.readFileSync(motionCssPath, 'utf8');

  // 1. Section height controller & guards
  assert.match(engine, /SECTION_HEIGHT_SELECTOR\s*=\s*"[^"]*\.dash-box[^"]*\[data-shell-region\][^"]*\.panel[^"]*md-outlined-card[^"]*details[^"]*\.workload-deck/);
  assert.match(engine, /MIN_HEIGHT_DELTA\s*=\s*4/);
  assert.match(engine, /SECTION_HEIGHT_EASING\s*=\s*"var\(--nerv-ease-emphasized,\s*cubic-bezier\(0\.22,\s*1,\s*0\.36,\s*1\)\)"/);
  assert.match(engine, /function cleanupHeightAnimation\(/);
  assert.match(engine, /el\.style\.height\s*=\s*""/);
  assert.match(engine, /el\.style\.overflow\s*=\s*""/);
  assert.match(engine, /el\.style\.transition\s*=\s*""/);
  assert.match(engine, /hasActiveFormInteractionInView\(\)/, 'must guard against locking height during active form edits');
  assert.match(engine, /activeHeightAnims\.get\(el\)/, 'must support continuous interrupt re-interpolation');
  assert.match(engine, /globalThis\.NervSectionMotion\s*=\s*NervSectionMotion/);

  // 2. Keyed item enter fade-in & leave fade-out engine
  assert.match(engine, /function animateItemEnter\(/);
  assert.match(engine, /function animateItemLeave\(/);
  assert.match(engine, /function cancelItemLeave\(/);
  assert.match(engine, /function reconcileKeyedItemsTransition\(/);
  assert.match(engine, /!prevItems\.has\(itemKey\)/, 'must only fade-in newly added keys so live updates never flicker unchanged items');
  assert.match(engine, /cancelItemLeave\(fullKey\)/, 'must cancel in-flight leave if same key re-appears');

  // 3. Progressive route regions & inbox drawer integration
  assert.match(prog, /NervSectionMotion\.animateHeightChange\(refs\.sec/);
  assert.match(drawer, /NervSectionMotion\.animateItemLeave\(/);
  assert.match(drawer, /NervSectionMotion\.animateItemEnter\(/);

  // 4. CSS motion rules & reduced-motion guard
  assert.match(css, /@supports\s*\(interpolate-size:\s*allow-keywords\)/);
  assert.match(css, /@keyframes nerv-item-enter/);
  assert.match(css, /\.nerv-item-entering\s*\{/);
  assert.match(css, /\.nerv-item-leaving\s*\{/);
  assert.match(css, /\.nerv-height-animating\s*\{/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*\.nerv-item-entering[\s\S]*animation:\s*none\s*!important/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*\.nerv-item-leaving[\s\S]*\.nerv-height-animating[\s\S]*transition:\s*none\s*!important/);
});
