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

function createLoaderHarness({ failOnceFor = new Set() } = {}) {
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
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) {
          return headChildren.find((n) => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]) || null;
        }
        const mJs = sel.match(/script\[data-nerv-pkg-js="([^"]+)"\]/);
        if (mJs) {
          return headChildren.find((n) => n.tagName === 'SCRIPT' && n.dataset.nervPkgJs === mJs[1]) || null;
        }
        return null;
      },
      append(node) {
        headChildren.push(node);
        if (node.tagName === 'LINK') {
          const pkgId = node.dataset.nervPkgCss;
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
    fetch: async () => ({ ok: false, status: 404 }),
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
  vm.createContext(sandbox);
  vm.runInContext(regSrc + '\n' + loaderSrc + '\nglobalThis.__R = NervExtensionRegistry; globalThis.__L = NervPackageLoader;', sandbox);

  return {
    R: sandbox.__R,
    L: sandbox.__L,
    doc,
    headChildren,
    cssRequests,
  };
}

test('CASE-NERV-1596: core console.css <= 400,000B and split feature CSS packages exist in manifest', () => {
  const coreCssBytes = fs.statSync(path.join(webappDir, 'console.css')).size;
  assert.ok(coreCssBytes <= 400000, `console.css must be <= 400,000B (got ${coreCssBytes}B)`);
  assert.ok(coreCssBytes < 450000, `console.css must be < 450,000B existing CI budget (got ${coreCssBytes}B)`);

  const manifest = JSON.parse(fs.readFileSync(path.join(webappDir, 'packages/manifest.json'), 'utf8'));
  for (const pkgId of ['dashboard', 'cost', 'seats', 'agents', 'cases', 'releases']) {
    const entry = manifest.packages[pkgId];
    assert.ok(entry, `manifest.packages.${pkgId} must exist`);
    assert.ok(entry.css_bytes > 0, `manifest.packages.${pkgId}.css_bytes must be > 0`);
    const bundlePath = path.join(webappDir, 'packages', pkgId, 'bundle.css');
    assert.equal(fs.existsSync(bundlePath), true, `${bundlePath} must exist`);
    assert.equal(fs.statSync(bundlePath).size, entry.css_bytes, `${pkgId} bundle.css size must match manifest`);
  }
});

test('CASE-NERV-1596: direct entry + concurrent deduplication + route round-trip (0 duplicate CSS requests)', async () => {
  const { L, doc, cssRequests } = createLoaderHarness();

  // Direct cold-start on /cost with concurrent calls (single-flight deduplication)
  const [r1, r2] = await Promise.all([
    L.ensureFeaturePackage('cost'),
    L.ensureFeaturePackage('cost'),
  ]);
  assert.equal(r1.loaded, true);
  assert.equal(r2.loaded, true);
  assert.equal(cssRequests.filter((r) => r.id === 'cost').length, 1, 'concurrent /cost loads must issue exactly 1 CSS request');

  // Route round-trip: /cost -> /dashboard -> /companions (seats+agents) -> /releases -> /cost
  await L.ensureFeaturePackage('dashboard');
  await L.ensureFeaturePackage('seats');
  await L.ensureFeaturePackage('agents');
  await L.ensureFeaturePackage('releases');
  const revisit = await L.ensureFeaturePackage('cost');
  assert.equal(revisit.deduped, true, 'revisiting /cost must be deduped');

  // Verify exactly 1 CSS request per split package and 1 <link> per package in document.head
  for (const id of ['cost', 'dashboard', 'seats', 'agents', 'releases']) {
    assert.equal(cssRequests.filter((r) => r.id === id).length, 1, `${id} must have 0 duplicate CSS requests`);
    const link = doc.head.querySelector(`link[data-nerv-pkg-css="${id}"]`);
    assert.ok(link && link.dataset.loaded === '1', `${id} <link> must be mounted and marked loaded`);
  }

  const m = L.getMetrics();
  assert.ok(m.deduped >= 2, `expected deduped >= 2 (got ${m.deduped})`);
  assert.equal(m.failures, 0, `expected 0 failures (got ${m.failures})`);
});

test('CASE-NERV-1596: CSS load failure cleans up <link> and retry succeeds cleanly', async () => {
  const { L, doc, cssRequests } = createLoaderHarness({ failOnceFor: new Set(['dashboard', 'cost']) });

  // 1st attempt on dashboard fails
  await assert.rejects(() => L.ensureFeaturePackage('dashboard'), /Failed to load CSS package for dashboard/);
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="dashboard"]'), null, 'failed dashboard <link> must be removed');
  assert.equal(L.getMetrics().failures, 1);

  // 2nd attempt (retry) succeeds
  const retryDash = await L.ensureFeaturePackage('dashboard');
  assert.equal(retryDash.loaded, true);
  assert.equal(retryDash.deduped, false);
  const dashLink = doc.head.querySelector('link[data-nerv-pkg-css="dashboard"]');
  assert.ok(dashLink && dashLink.dataset.loaded === '1', 'retried dashboard <link> must be loaded');
  assert.equal(cssRequests.filter((r) => r.id === 'dashboard').length, 2, 'dashboard should have 1 failed + 1 succeeded request');

  // Same for /cost
  await assert.rejects(() => L.ensureFeaturePackage('cost'), /Failed to load CSS package for cost/);
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="cost"]'), null, 'failed cost <link> must be removed');
  const retryCost = await L.ensureFeaturePackage('cost');
  assert.equal(retryCost.loaded, true);
  assert.ok(doc.head.querySelector('link[data-nerv-pkg-css="cost"]')?.dataset.loaded === '1');
});

test('CASE-NERV-1596: permission change / disable unloads CSS <link> and blocks reload until re-authorized', async () => {
  const { R, L, doc, cssRequests } = createLoaderHarness();

  // Load cost package while authorized
  await L.ensureFeaturePackage('cost');
  assert.ok(doc.head.querySelector('link[data-nerv-pkg-css="cost"]'), 'cost CSS should be mounted initially');

  // Simulate permission/enabled revocation via setPluginEnabled + unloadFeaturePackage
  R.setPluginEnabled('cost', false);
  L.unloadFeaturePackage('cost');

  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="cost"]'), null, 'revoked cost CSS <link> must be removed');
  assert.ok(L.getMetrics().unloads >= 1, 'unload metric must increment');

  // Subsequent load attempt while disabled must be skipped without requesting CSS
  const skipped = await L.ensureFeaturePackage('cost');
  assert.equal(skipped.skipped, true);
  assert.equal(skipped.reason, 'disabled');
  assert.equal(cssRequests.filter((r) => r.id === 'cost').length, 1, 'must not request CSS while disabled');

  // Re-enable -> loads cleanly again
  R.setPluginEnabled('cost', true);
  const reloaded = await L.ensureFeaturePackage('cost');
  assert.equal(reloaded.loaded, true);
  assert.ok(doc.head.querySelector('link[data-nerv-pkg-css="cost"]')?.dataset.loaded === '1');

  // Host manifest permission revocation (unauthorized): exclude 'cost' from hostAllowedIds
  R.applyHostPackageManifest({ packages: [{ id: 'dashboard', enabled: true, package: { css_path: '/packages/dashboard/bundle.css' } }] });
  L.unloadFeaturePackage('cost');
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="cost"]'), null, 'unauthorized cost CSS <link> must be removed');
  const unauth = await L.ensureFeaturePackage('cost');
  assert.equal(unauth.skipped, true);
  assert.equal(unauth.reason, 'unauthorized');
});

test('CASE-NERV-1596: routing awaits feature CSS package before first paint (FOUC guard)', () => {
  assert.match(navSrc, /const featurePkgReady\s*=\s*typeof NervPackageLoader/, 'route navigation must initiate featurePkgReady immediately');
  assert.match(navSrc, /featurePkgReady\.then\(\(\)\s*=>\s*applyPartial\(progressiveDashboardDraw\)\)/, 'dashboard progressive paint must wait for featurePkgReady');
  assert.match(navSrc, /Promise\.all\(\[screen\("dashboard"\),\s*featurePkgReady\]\)/, 'dashboard screen loader must wait for featurePkgReady');
  assert.match(navSrc, /featurePkgReady\.then\(\(\)\s*=>\s*applyWorkPartial\(progressiveWorkDraw\)\)/, 'work progressive paint must wait for featurePkgReady');
  assert.match(navSrc, /Promise\.all\(\[\s*[\s\S]*?featurePkgReady[\s\S]*?\]\)/, 'main route render must wait for featurePkgReady before mounting DOM');
});
