'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const regSrc = fs.readFileSync(path.join(webappDir, 'js/01b-ui-extension-registry.js'), 'utf8');
const loaderSrc = fs.readFileSync(path.join(webappDir, 'js/01c-package-bundle-loader.js'), 'utf8');
const navSrc = fs.readFileSync(path.join(webappDir, 'js/05-core-routing-nav.js'), 'utf8');
const consoleJsSrc = fs.readFileSync(path.join(webappDir, 'console.js'), 'utf8');
const manifestJson = JSON.parse(fs.readFileSync(path.join(webappDir, 'packages/manifest.json'), 'utf8'));

function buildBuiltinManifestFromJson(manifest) {
  const out = {};
  const shared = {};
  for (const [id, entry] of Object.entries(manifest.shared_bundles || {})) {
    if (entry && entry.css_path) shared[id] = { css_path: entry.css_path };
  }
  for (const [id, entry] of Object.entries(manifest.packages || {})) {
    if (!entry || (!entry.css_path && !entry.bundle_path && !(Array.isArray(entry.css_deps) && entry.css_deps.length))) continue;
    const spec = {};
    if (entry.css_path) spec.css_path = entry.css_path;
    if (Array.isArray(entry.css_deps) && entry.css_deps.length) spec.css_deps = entry.css_deps;
    if (entry.bundle_path) spec.bundle_path = entry.bundle_path;
    out[id] = spec;
  }
  if (Object.keys(shared).length) out.__shared = shared;
  return Object.freeze(out);
}

function createLoaderHarness({ failOnceFor = new Set(), customFetch = null } = {}) {
  const headChildren = [];
  const cssRequests = [];
  const failedOnce = new Set();

  const makeNode = (tag) => ({
    tagName: tag.toUpperCase(),
    dataset: {},
    href: '',
    src: '',
    rel: '',
    remove() {
      const idx = headChildren.indexOf(this);
      if (idx >= 0) headChildren.splice(idx, 1);
    },
  });

  const doc = {
    head: {
      querySelector(sel) {
        const mCssLoaded = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]\[data-loaded="1"\]/);
        if (mCssLoaded) {
          return headChildren.find((n) => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCssLoaded[1] && n.dataset.loaded === '1') || null;
        }
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) {
          return headChildren.find((n) => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]) || null;
        }
        const mShLoaded = sel.match(/link\[data-nerv-shared-css="([^"]+)"\]\[data-loaded="1"\]/);
        if (mShLoaded) {
          return headChildren.find((n) => n.tagName === 'LINK' && n.dataset.nervSharedCss === mShLoaded[1] && n.dataset.loaded === '1') || null;
        }
        const mSh = sel.match(/link\[data-nerv-shared-css="([^"]+)"\]/);
        if (mSh) {
          return headChildren.find((n) => n.tagName === 'LINK' && n.dataset.nervSharedCss === mSh[1]) || null;
        }
        const mJs = sel.match(/script\[data-nerv-pkg-js="([^"]+)"\]/);
        if (mJs) {
          return headChildren.find((n) => n.tagName === 'SCRIPT' && n.dataset.nervPkgJs === mJs[1]) || null;
        }
        return null;
      },
      querySelectorAll(sel) {
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) {
          return headChildren.filter((n) => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]);
        }
        const mSh = sel.match(/link\[data-nerv-shared-css="([^"]+)"\]/);
        if (mSh) {
          return headChildren.filter((n) => n.tagName === 'LINK' && n.dataset.nervSharedCss === mSh[1]);
        }
        return [];
      },
      append(node) {
        headChildren.push(node);
        if (node.tagName === 'LINK') {
          const pkgId = node.dataset.nervPkgCss || node.dataset.nervSharedCss;
          cssRequests.push({ id: pkgId, href: node.href });
          queueMicrotask(() => {
            if (failOnceFor.has(pkgId) && !failedOnce.has(pkgId)) {
              failedOnce.add(pkgId);
              if (typeof node.onerror === 'function') node.onerror(new Error('simulated css load error'));
              return;
            }
            if (typeof node.onload === 'function') node.onload();
          });
        } else if (node.tagName === 'SCRIPT') {
          queueMicrotask(() => {
            if (typeof node.onload === 'function') node.onload();
          });
        }
      },
    },
    createElement: makeNode,
  };

  const sandbox = {
    globalThis: {},
    window: { __nerv_labels: Object.freeze({}) },
    document: doc,
    BASE: '',
    lang: 'ko',
    labels: {},
    __nervBuiltinPackageManifest: buildBuiltinManifestFromJson(manifestJson),
    fetch: customFetch || (async () => ({ ok: false, status: 404 })),
    queueMicrotask,
    Promise,
    Map,
    Set,
    Object,
    Array,
    Error,
    console,
  };
  sandbox.globalThis = sandbox;
  sandbox.window.document = doc;
  sandbox.window.__nervBuiltinPackageManifest = sandbox.__nervBuiltinPackageManifest;
  vm.createContext(sandbox);
  vm.runInContext(regSrc + '\n' + loaderSrc + '\nglobalThis.__R = NervExtensionRegistry; globalThis.__L = NervPackageLoader;', sandbox);

  return {
    R: sandbox.__R,
    L: sandbox.__L,
    doc,
    sandbox,
    headChildren,
    cssRequests,
  };
}

test('CASE-NERV-1596: core console.css <= 400,000B, manifest single source of truth, no direct /packages/dashboard/ in registry', () => {
  const coreCssBytes = fs.statSync(path.join(webappDir, 'console.css')).size;
  assert.ok(coreCssBytes <= 400000, `console.css must be <= 400,000B (got ${coreCssBytes}B)`);
  assert.ok(coreCssBytes < 450000, `console.css must be < 450,000B existing CI budget (got ${coreCssBytes}B)`);
  assert.equal(regSrc.includes('/packages/dashboard/'), false, '01b-ui-extension-registry.js must not hardcode /packages/dashboard/');
  assert.match(consoleJsSrc, /globalThis\.__nervBuiltinPackageManifest\s*=/, 'console.js must include generated builtin package manifest');

  for (const pkgId of ['dashboard', 'cost', 'seats', 'cases', 'releases', 'hub']) {
    const entry = manifestJson.packages[pkgId];
    assert.ok(entry, `manifest.packages.${pkgId} must exist`);
    assert.ok(entry.css_bytes > 0, `manifest.packages.${pkgId}.css_bytes must be > 0`);
    const bundlePath = path.join(webappDir, 'packages', pkgId, 'bundle.css');
    assert.equal(fs.existsSync(bundlePath), true, `${bundlePath} must exist`);
    assert.equal(fs.statSync(bundlePath).size, entry.css_bytes, `${pkgId} bundle.css size must match manifest`);
  }
  assert.ok(manifestJson.packages.agents && Array.isArray(manifestJson.packages.agents.css_deps) && manifestJson.packages.agents.css_deps.includes('shared-workloads'),
    'agents must reference shared-workloads via css_deps without duplicating bundle.css');

  const { R } = createLoaderHarness();
  assert.equal(R.getPackageSpec('dashboard')?.css_path, '/packages/dashboard/bundle.css');
  assert.equal(R.getPackageSpec('seats')?.css_path, '/packages/seats/bundle.css');
  assert.equal(R.getPackageSpec('agents')?.css_deps?.[0]?.css_path, '/packages/shared-workloads/bundle.css');
  assert.equal(R.getPackageSpec('cost')?.css_path, '/packages/cost/bundle.css');
});

test('CASE-NERV-1596: direct entry + concurrent deduplication + route round-trip (0 duplicate CSS requests)', async () => {
  const { L, doc, cssRequests } = createLoaderHarness();

  const [r1, r2] = await Promise.all([
    L.ensureFeaturePackage('cost'),
    L.ensureFeaturePackage('cost'),
  ]);
  assert.equal(r1.loaded, true);
  assert.equal(r2.loaded, true);
  assert.equal(cssRequests.filter((r) => r.id === 'cost').length, 1, 'concurrent /cost loads must issue exactly 1 CSS request');

  await L.ensureFeaturePackage('dashboard');
  await L.ensureFeaturePackage('seats');
  await L.ensureFeaturePackage('agents');
  await L.ensureFeaturePackage('releases');
  const revisit = await L.ensureFeaturePackage('cost');
  assert.equal(revisit.deduped, true, 'revisiting /cost must be deduped');

  for (const id of ['cost', 'dashboard', 'seats', 'releases']) {
    assert.equal(cssRequests.filter((r) => r.id === id).length, 1, `${id} must have 0 duplicate CSS requests`);
    const link = doc.head.querySelector(`link[data-nerv-pkg-css="${id}"]`);
    assert.ok(link && link.dataset.loaded === '1', `${id} <link> must be mounted and marked loaded`);
  }
  const sharedWlLink = doc.head.querySelector('link[data-nerv-shared-css="shared-workloads"]');
  assert.ok(sharedWlLink && sharedWlLink.dataset.loaded === '1', 'shared-workloads <link> must be mounted once for dashboard/seats/agents');

  const m = L.getMetrics();
  assert.ok(m.deduped >= 2, `expected deduped >= 2 (got ${m.deduped})`);
  assert.equal(m.failures, 0, `expected 0 failures (got ${m.failures})`);
});

test('CASE-NERV-1596: CSS load failure cleans up <link> and retry succeeds cleanly', async () => {
  const { L, doc, cssRequests } = createLoaderHarness({ failOnceFor: new Set(['dashboard', 'cost']) });

  await assert.rejects(() => L.ensureFeaturePackage('dashboard'), /Failed to load CSS package for dashboard/);
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="dashboard"]'), null, 'failed dashboard <link> must be removed');
  assert.equal(L.getMetrics().failures, 1);

  const retryDash = await L.ensureFeaturePackage('dashboard');
  assert.equal(retryDash.loaded, true);
  assert.equal(retryDash.deduped, false);
  const dashLink = doc.head.querySelector('link[data-nerv-pkg-css="dashboard"]');
  assert.ok(dashLink && dashLink.dataset.loaded === '1', 'retried dashboard <link> must be loaded');
  assert.equal(cssRequests.filter((r) => r.id === 'dashboard').length, 2, 'dashboard should have 1 failed + 1 succeeded request');

  await assert.rejects(() => L.ensureFeaturePackage('cost'), /Failed to load CSS package for cost/);
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="cost"]'), null, 'failed cost <link> must be removed');
  const retryCost = await L.ensureFeaturePackage('cost');
  assert.equal(retryCost.loaded, true);
  assert.ok(doc.head.querySelector('link[data-nerv-pkg-css="cost"]')?.dataset.loaded === '1');
});

test('CASE-NERV-1596: stale delayed i18n completion after disable/revoke/unregister cannot restore loaded state or delete newer in-flight request', async () => {
  const deferredFetches = [];
  const { R, L, doc, sandbox } = createLoaderHarness({
    customFetch: () => new Promise((resolve) => {
      deferredFetches.push(resolve);
    }),
  });

  // 1. Start gen 0 load for seats: CSS completes immediately, i18n stays pending
  const p0 = L.ensureFeaturePackage('seats');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 1, 'gen 0 CSS link should be mounted');
  assert.equal(deferredFetches.length, 1, 'gen 0 i18n fetch should be in flight');

  // 2. Disable seats while i18n is still pending -> subscriber unloads CSS link & bumps generation
  R.setPluginEnabled('seats', false);
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0, 'disable must remove seats CSS link');

  // 3. Old gen 0 i18n resolves LATE
  deferredFetches.shift()({ ok: true, status: 200, json: async () => ({ 'seats.stale': 'gen0' }) });
  const r0 = await p0;
  assert.equal(r0.skipped, true);
  assert.equal(r0.reason, 'unloaded');
  assert.equal(sandbox.labels['seats.stale'], undefined, 'stale gen 0 i18n must not pollute labels');
  assert.equal(L.getMetrics().loadedIds.includes('seats'), false, 'stale gen 0 must not restore seats in loadedFeatures');
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0, 'CSS link must still be 0');

  // 4. Re-enable seats -> must NOT return deduped:true with 0 links; must reload 1 CSS link
  R.setPluginEnabled('seats', true);
  const p1 = L.ensureFeaturePackage('seats');
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(deferredFetches.length, 1, 'gen 1 must issue fresh i18n fetch');
  deferredFetches.shift()({ ok: true, status: 200, json: async () => ({ 'seats.fresh': 'gen1' }) });
  const r1 = await p1;
  assert.equal(r1.loaded, true);
  assert.equal(r1.deduped, false, 're-enabled seats must actually reload CSS, not dedupe');
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 1, 're-enabled seats must have 1 CSS link');
  assert.equal(sandbox.labels['seats.fresh'], 'gen1');

  // 5. Old/new request inversion: gen 2 starts, revoked via host manifest, re-authorized, gen 3 starts,
  //    then gen 2 resolves BEFORE gen 3 -> gen 2 must NOT delete gen 3's in-flight entry!
  R.applyHostPackageManifest({
    features: [{ id: 'seats', effective_state: 'disabled' }],
  });
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0, 'manifest revoke must remove seats CSS link');
  R.applyHostPackageManifest({
    features: [{ id: 'seats', effective_state: 'enabled' }],
  });

  const p2 = L.ensureFeaturePackage('seats');
  await new Promise((r) => setTimeout(r, 0));
  const resolveGen2 = deferredFetches.shift();
  assert.ok(resolveGen2, 'gen 2 i18n fetch started');

  // Revoke while gen 2 is in flight, then re-authorize and start gen 3 BEFORE gen 2 finishes
  R.applyHostPackageManifest({
    features: [{ id: 'dashboard', effective_state: 'enabled' }, { id: 'seats', effective_state: 'blocked' }],
  });
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0);
  R.applyHostPackageManifest({
    features: [{ id: 'dashboard', effective_state: 'enabled' }, { id: 'seats', effective_state: 'enabled' }],
  });

  const p3 = L.ensureFeaturePackage('seats');
  await new Promise((r) => setTimeout(r, 0));
  const resolveGen3 = deferredFetches.shift();
  assert.ok(resolveGen3, 'gen 3 i18n fetch started');

  // Resolve stale gen 2 WHILE gen 3 is still in flight
  resolveGen2({ ok: true, status: 200, json: async () => ({ 'seats.inv': 'stale-gen2' }) });
  const r2 = await p2;
  assert.equal(r2.skipped, true);
  assert.equal(sandbox.labels['seats.inv'], undefined, 'inverted stale gen 2 must not overwrite labels');

  // Concurrent call during gen 3 must still dedupe onto gen 3 (gen 2 must NOT have deleted gen 3's inFlight!)
  const dedupedBefore = L.getMetrics().deduped;
  const p3Dup = L.ensureFeaturePackage('seats');
  assert.ok(L.getMetrics().deduped > dedupedBefore, 'gen 3 inFlight must remain intact after stale gen 2 settles');

  resolveGen3({ ok: true, status: 200, json: async () => ({ 'seats.inv': 'fresh-gen3' }) });
  const [r3, r3Dup] = await Promise.all([p3, p3Dup]);
  assert.equal(r3.loaded, true);
  assert.equal(r3Dup.loaded, true);
  assert.equal(sandbox.labels['seats.inv'], 'fresh-gen3');
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 1, 'exactly 1 CSS link after gen 3');

  // 6. Unregister mid-flight cleanup
  L.unloadFeaturePackage('seats');
  const p4 = L.ensureFeaturePackage('seats');
  await new Promise((r) => setTimeout(r, 0));
  const resolveGen4 = deferredFetches.shift();
  R.unregisterPlugin('seats');
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0, 'unregister must remove CSS link');
  resolveGen4({ ok: true, status: 200, json: async () => ({ 'seats.unreg': 'bad' }) });
  const r4 = await p4;
  assert.equal(r4.skipped, true);
  assert.equal(sandbox.labels['seats.unreg'], undefined);
  assert.equal(doc.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length, 0);
});

test('CASE-NERV-1596: routing awaits feature CSS package before first paint (FOUC guard)', () => {
  assert.match(navSrc, /const featurePkgReady\s*=\s*typeof NervPackageLoader/, 'route navigation must initiate featurePkgReady immediately');
  assert.match(navSrc, /featurePkgReady\.then\(\(\)\s*=>\s*applyPartial\(progressiveDashboardDraw\)\)/, 'dashboard progressive paint must wait for featurePkgReady');
  assert.match(navSrc, /Promise\.all\(\[screen\("dashboard"\),\s*featurePkgReady\]\)/, 'dashboard screen loader must wait for featurePkgReady');
  assert.match(navSrc, /featurePkgReady\.then\(\(\)\s*=>\s*applyWorkPartial\(progressiveWorkDraw\)\)/, 'work progressive paint must wait for featurePkgReady');
  assert.match(navSrc, /Promise\.all\(\[\s*[\s\S]*?featurePkgReady[\s\S]*?\]\)/, 'main route render must wait for featurePkgReady before mounting DOM');
});
