const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('dock open/close animations use relaxed 340ms/260ms timings and animate new dock items', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /\.dock-drawer\.is-opening\s*\{[^}]*340ms/);
  assert.match(css, /\.dock-drawer\.is-closing\s*\{[^}]*260ms/);
  assert.match(css, /\.agent-dock\.pos-right:not\(\.collapsed\)\.is-opening\s*\{[^}]*340ms/);
  assert.match(css, /\.agent-dock\.pos-right:not\(\.collapsed\)\.is-closing\s*\{[^}]*260ms/);
  assert.match(css, /@keyframes dock-item-enter\s*\{/);
  assert.match(css, /\.dock-msg\.is-entering\s*\{[^}]*dock-item-enter 160ms[^}]*backwards;/);
  assert.doesNotMatch(css, /\.dock-msg,\s*\.dock-fold\b/, 'must not unconditionally animate dock items on streaming replace');

  const js = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
    'utf8'
  );
  assert.match(js, /const DOCK_OPEN_ANIM_MS = 350;/);
  assert.match(js, /const DOCK_CLOSE_ANIM_MS = 260;/);
  assert.match(js, /node\.classList\.add\("is-entering"\)/);
});

test('release pipeline stages/detail, rail badge pop, and details reveal transitions include reduced-motion guard', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /\.rel-pipe-stage,\s*\.rel-pipe-status-dot,\s*\.rel-pipe-cand-pill\s*\{[^}]*transition:/);
  assert.match(css, /\.rel-pipe-edge\s*\{[^}]*transition:/);
  assert.match(css, /@keyframes rel-pipe-detail-enter\s*\{/);
  assert.match(css, /\.rel-pipe-detail\.is-entering\s*\{[^}]*rel-pipe-detail-enter 180ms[^}]*backwards;/);
  assert.match(css, /@keyframes nerv-badge-pop\s*\{/);
  assert.match(css, /details\.nerv-details-opening\[open\] > :not\(summary\)\s*\{[^}]*nerv-details-open 180ms[^}]*backwards;/);
  assert.doesNotMatch(css, /\n\s*details\[open\] > :not\(summary\)\s*\{/, 'must not unconditionally animate already-open details on refresh');
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.rel-pipe-detail\.is-entering,[\s\S]*?\.nerv-badge-pop,[\s\S]*?details\.nerv-details-opening\[open\] > :not\(summary\)/);

  const js = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
    'utf8'
  );
  assert.match(js, /item\.classList\.add\("nerv-badge-pop"\)/);
  assert.match(js, /details\.classList\.add\("nerv-details-opening"\)/);

  const relGraph = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java'),
    'utf8'
  );
  assert.match(relGraph, /stageChanged \? "rel-pipe-detail is-entering" : "rel-pipe-detail"/);
});
