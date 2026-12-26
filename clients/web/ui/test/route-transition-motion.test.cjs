'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-482: route transition implements 110ms Leave -> Shimmer Skeleton Enter -> Stagger Enter, error recovery, and reduced-motion guards', () => {
  const panelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');

  // 1. Leave (110ms) -> Skeleton Enter while API request starts immediately
  assert.match(navJs, /const ROUTE_LEAVE_MS = 110;/, 'routing must define 110ms leave duration before skeleton');
  assert.match(navJs, /curView\.classList\.add\("nerv-view-leaving"\)/, 'routing must add .nerv-view-leaving on route switch');
  assert.match(navJs, /if \(!silent\)[\s\S]*?if \(!sameRoute && !sameSeat\)[\s\S]*?renderRouteSkeleton\(curView,\s*menu\.id\)/, 'routing must show skeleton only on non-silent different-route transitions');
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

test('CASE-NERV-502: renderRouteSkeleton tailors skeleton layout by screen and detail route', () => {
  const panelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');

  const startIdx = panelJs.indexOf('function resolveSkeletonVariant(');
  const endIdx = panelJs.indexOf('function renderRouteErrorState(');
  assert.ok(startIdx > 0 && endIdx > startIdx, 'must locate skeleton renderer block');

  function makeFakeDoc() {
    function makeNode(tag) {
      return {
        tagName: tag.toUpperCase(),
        className: '',
        attrs: {},
        children: [],
        setAttribute(k, v) { this.attrs[k] = String(v); },
        appendChild(c) { this.children.push(c); return c; },
        append(...items) { for (const it of items) this.children.push(it); },
        replaceChildren(...items) { this.children = items; },
        querySelector() { return null; }
      };
    }
    return { createElement: makeNode };
  }

  const fakeDoc = makeFakeDoc();
  const { resolveSkeletonVariant, renderRouteSkeleton } = new Function(
    'document',
    'detailOf',
    panelJs.slice(startIdx, endIdx) + '\nreturn { resolveSkeletonVariant, renderRouteSkeleton };'
  )(fakeDoc, () => '');

  assert.equal(resolveSkeletonVariant('hub', ''), 'hub');
  assert.equal(resolveSkeletonVariant('hub', 'docs/web-ui'), 'hub');
  assert.equal(resolveSkeletonVariant('cases', 'CASE-18'), 'detail');
  assert.equal(resolveSkeletonVariant('releases', 'new'), 'detail');
  assert.equal(resolveSkeletonVariant('seats', 'coder'), 'detail');
  assert.equal(resolveSkeletonVariant('cases', ''), 'board');
  assert.equal(resolveSkeletonVariant('releases', ''), 'board');
  assert.equal(resolveSkeletonVariant('settings', ''), 'settings');
  assert.equal(resolveSkeletonVariant('inbox', ''), 'stack');
  assert.equal(resolveSkeletonVariant('seats', ''), 'grid');
  assert.equal(resolveSkeletonVariant('agents', ''), 'grid');
  assert.equal(resolveSkeletonVariant('cost', ''), 'grid');

  // Verify DOM output for each key variant
  const scenarios = [
    ['hub', '', 'hub', ['.is-tree', '.is-doc']],
    ['cases', 'CASE-42', 'detail', ['.nerv-skeleton-crumb', '.is-detail']],
    ['releases', '', 'board', ['.is-bar']],
    ['settings', '', 'settings', ['.nerv-skeleton-tabs']],
    ['inbox', '', 'stack', ['.nerv-skeleton-card']],
  ];
  for (const [screen, detail, expectedVariant, expectedClasses] of scenarios) {
    const viewEl = fakeDoc.createElement('div');
    renderRouteSkeleton(viewEl, screen, detail);
    assert.equal(viewEl.children.length, 1);
    const root = viewEl.children[0];
    assert.equal(root.attrs['data-skeleton-screen'], screen);
    assert.equal(root.attrs['data-skeleton-variant'], expectedVariant);
    assert.equal(root.attrs['aria-busy'], 'true');
    assert.equal(root.attrs['role'], 'status');
    assert.ok(root.className.includes('nerv-skeleton-grid nerv-skeleton-enter is-' + expectedVariant));
    const allClasses = root.children.map(c => c.className).join(' ');
    for (const cls of expectedClasses) {
      assert.ok(allClasses.includes(cls.slice(1)), `variant ${expectedVariant} must include ${cls}, got ${allClasses}`);
    }
  }

  // CSS rules for tailored variants
  assert.match(baseCss, /\.nerv-skeleton-grid\.is-hub\s*\{/);
  assert.match(baseCss, /\.nerv-skeleton-grid\.is-detail/);
  assert.match(baseCss, /\.nerv-skeleton-grid\.is-settings/);
  assert.match(baseCss, /\.nerv-skeleton-grid\.is-board/);
});
