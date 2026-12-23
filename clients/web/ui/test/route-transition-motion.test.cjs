'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-482: route transition implements 110ms Leave -> Shimmer Skeleton Enter -> Stagger Enter, error recovery, and reduced-motion guards', () => {
  const panelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');

  // 1. Leave (110ms) -> Skeleton Enter while API request starts immediately
  assert.match(navJs, /const ROUTE_LEAVE_MS = 110;/, 'routing must define 110ms leave duration before skeleton');
  assert.match(navJs, /curView\.classList\.add\("nerv-view-leaving"\)/, 'routing must add .nerv-view-leaving on route switch');
  assert.match(navJs, /if \(!silent\)[\s\S]*?if \(!sameRoute\)[\s\S]*?renderRouteSkeleton\(curView,\s*menu\.id\)/, 'routing must show skeleton only on non-silent different-route transitions');
  assert.match(panelJs, /function renderRouteSkeleton\(/, 'panel engine must define renderRouteSkeleton');
  assert.match(panelJs, /nerv-skeleton-grid nerv-skeleton-enter/, 'skeleton grid must apply .nerv-skeleton-enter animation');

  // 2. Stagger Enter (max 6 items, 25ms step)
  assert.match(panelJs, /function applyStaggerEnter\(/, 'panel engine must define applyStaggerEnter');
  assert.match(panelJs, /Math\.min\(children\.length,\s*6\)/, 'stagger enter must cap at 6 elements');
  assert.match(panelJs, /--stagger-i/, 'stagger enter must set --stagger-i CSS custom property');
  assert.match(navJs, /if \(!update\) applyStaggerEnter\(\$\("nerv-view"\)\);/, 'routing must apply stagger enter only on new route mounts (!update)');

  // 3. Error recovery from skeleton state
  assert.match(panelJs, /function renderRouteErrorState\(/, 'panel engine must define renderRouteErrorState');
  assert.match(navJs, /renderRouteErrorState\(curView,\s*err/, 'catch block must replace skeleton with retryable error state');

  // 4. CSS keyframes & prefers-reduced-motion guard
  assert.match(baseCss, /@keyframes nerv-view-leave[\s\S]*?translateY\(-6px\)/, 'CSS must define leave animation');
  assert.match(baseCss, /@keyframes nerv-skeleton-enter[\s\S]*?translateY\(6px\)/, 'CSS must define skeleton enter animation');
  assert.match(baseCss, /@keyframes nerv-stagger-in[\s\S]*?translateY\(8px\)/, 'CSS must define stagger enter animation');
  assert.match(baseCss, /calc\(var\(--stagger-i,\s*0\)\s*\*\s*25ms\)/, 'CSS must space stagger delays by 25ms');
  assert.match(
    baseCss,
    /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*?\.nerv-view-leaving[\s\S]*?\.nerv-skeleton-enter[\s\S]*?\.nerv-skeleton-line[\s\S]*?\.nerv-stagger-in/,
    'CSS must guard all route transition animations under prefers-reduced-motion: reduce'
  );
});
