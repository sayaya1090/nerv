'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-477: FlowGraph live edge flow, node breathing glow, sliding tabs, shimmer skeleton, view transition fallback, and metric pop', () => {
  const flowJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java'),
    'utf8'
  );
  const graphsCss = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/css/10-graphs-and-matrix.css'),
    'utf8'
  );
  const baseCss = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'),
    'utf8'
  );
  const panelJs = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'),
    'utf8'
  );
  const navJs = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'),
    'utf8'
  );

  // 1. Live pipeline & lineage SVG edge flow + node glow
  assert.match(flowJava, /is-live-flow/, 'FlowGraph.java must tag active incoming edges with .is-live-flow');
  assert.match(flowJava, /is-live-node/, 'FlowGraph.java must tag active/running nodes with .is-live-node');
  assert.match(graphsCss, /\.flow-edge\.is-live-flow[\s\S]*?stroke-dasharray:/, 'graphs CSS must animate .flow-edge.is-live-flow dash');
  assert.match(graphsCss, /@keyframes nerv-edge-flow[\s\S]*?stroke-dashoffset:/, 'graphs CSS must define nerv-edge-flow keyframes');
  assert.match(graphsCss, /@keyframes nerv-node-breathe/, 'graphs CSS must define nerv-node-breathe keyframes');
  assert.match(graphsCss, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.flow-edge\.is-live-flow/, 'graphs CSS must guard flow animation under prefers-reduced-motion');

  // 2. Sliding tab indicator & View Transitions fallback
  assert.match(panelJs, /function syncSlidingTabIndicators\(/, 'panel engine must define syncSlidingTabIndicators');
  assert.match(panelJs, /#companion-subtabs,\s*\.rel-tabs-bar,\s*\.settings-category-tabs/, 'sliding tab indicator must cover companion, releases, and settings tabs');
  assert.match(baseCss, /\.nerv-tab-indicator[\s\S]*?translate3d\(var\(--tab-ind-x/, 'base CSS must position .nerv-tab-indicator with translate3d');
  assert.match(navJs, /document\.startViewTransition/, 'routing must support View Transitions API');
  assert.match(navJs, /applyTransientClass\(\$\("nerv-view"\),\s*"nerv-view-enter"/, 'routing must apply .nerv-view-enter fallback');
  assert.match(baseCss, /@keyframes nerv-view-enter[\s\S]*?translateY\(6px\)/, 'base CSS must define 180ms fade-slide view enter keyframes');

  // 3. Shimmer skeleton & metric counter pop
  assert.match(panelJs, /function renderViewSkeleton\(/, 'panel engine must define renderViewSkeleton');
  assert.match(navJs, /renderViewSkeleton\(curView,\s*menu\.id\)/, 'routing must render shimmer skeleton during initial/workspace switch load');
  assert.match(baseCss, /@keyframes nerv-shimmer/, 'base CSS must define nerv-shimmer keyframes');
  assert.match(panelJs, /function observeMetricPops\(/, 'panel engine must define observeMetricPops');
  assert.doesNotMatch(panelJs, /observeMetricPops\(document,\s*Boolean\(animate\)\)/, 'commitPanels must not reference undefined animate variable');
  assert.match(panelJs, /observeMetricPops\(document,\s*shouldAnimateMetrics\)/, 'commitPanels must pass captured livePanelMotion flag to observeMetricPops');
  assert.match(baseCss, /@keyframes nerv-metric-pop/, 'base CSS must define nerv-metric-pop keyframes');

  // 4. Consolidated prefers-reduced-motion guard
  assert.match(
    baseCss,
    /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.nerv-tab-indicator[\s\S]*?\.nerv-view-enter[\s\S]*?\.nerv-skeleton-line[\s\S]*?\.nerv-metric-pop/,
    'base CSS must guard all new motion primitives under prefers-reduced-motion: reduce'
  );
});
