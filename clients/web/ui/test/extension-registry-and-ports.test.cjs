'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const os = require('node:os');
const { execFileSync } = require('node:child_process');

const uiRoot = path.resolve(__dirname, '..');
const jsDir = path.join(uiRoot, 'shell-ui/src/main/webapp/js');

function loadExtensionRegistry() {
  const src = fs.readFileSync(path.join(jsDir, '01b-ui-extension-registry.js'), 'utf8');
  const sandbox = {
    globalThis: {},
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    Error,
    decodeURIComponent
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(src, sandbox, { filename: '01b-ui-extension-registry.js' });
  return { src, registry: sandbox.NervExtensionRegistry };
}

test('CASE-NERV-1252: NervExtensionRegistry registers built-in features declaratively and supports dynamic mock plugin enable/disable without DOM', () => {
  const { src, registry: R } = loadExtensionRegistry();
  assert.doesNotMatch(src, /\bdocument\b/, '01b-ui-extension-registry.js must not reference document');
  assert.doesNotMatch(src, /\blocalStorage\b/, '01b-ui-extension-registry.js must not reference localStorage');

  // 1. Built-in descriptors registered declaratively
  const builtins = R.listPlugins().map(p => p.id);
  for (const id of ['dashboard', 'inbox', 'cases', 'releases', 'hub', 'seats', 'agents', 'cost', 'settings', 'onboarding']) {
    assert.ok(builtins.includes(id), `built-in plugin ${id} must be registered`);
  }
  assert.equal(R.railGroupForMenu('dashboard'), 'workflow');
  assert.equal(R.railGroupForMenu('seats'), 'organization');
  assert.equal(R.extractDetail('cases', '/work/cases/CASE-1252'), 'CASE-1252');
  assert.equal(R.extractDetail('releases', '/releases/REL-1'), 'REL-1');
  assert.equal(R.extractDetail('hub', '/hub/specs/a.md'), 'specs/a.md');

  // 2. Register mock feature plugin (aligned with #1220/#1221 example.notifications metadata)
  const events = [];
  const unsub = R.subscribe(ev => events.push(ev));
  R.registerPlugin({
    id: 'example.notifications',
    order: 70,
    depends_on: ['repo'],
    permissions: [],
    extension_points: ['route', 'menu', 'dashboard_widget', 'onboarding'],
    route: {
      path: '/plugins/notifications',
      prefixes: ['/plugins/notifications'],
      detailExtractor: (p) => p.startsWith('/plugins/notifications/') ? p.slice('/plugins/notifications/'.length) : '',
      render: () => {},
      fallbackNotice: 'Notifications plugin is disabled.'
    },
    menu: {
      id: 'example.notifications',
      path: '/plugins/notifications',
      title: '알림 센터',
      shortTitle: '알림',
      railGroup: 'workflow',
      injectIfMissing: true,
      order: 70
    },
    dashboardWidgets: [{
      id: 'notifications-summary',
      slot: 'extensions',
      order: 10,
      render: () => {}
    }]
  });

  const serverMenus = [
    { id: 'dashboard', path: '/dashboard', title: '대시보드' },
    { id: 'releases', path: '/releases', title: '릴리즈 및 배포' }
  ];
  const resolvedEnabled = R.resolveMenus(serverMenus);
  assert.ok(resolvedEnabled.some(m => m.id === 'example.notifications'), 'enabled mock plugin must appear in resolved menus');
  assert.equal(R.matchRoute('/plugins/notifications', serverMenus)?.id, 'example.notifications');
  assert.equal(R.extractDetail('example.notifications', '/plugins/notifications/alert-9'), 'alert-9');
  assert.equal(R.resolveDashboardWidgets('extensions').length, 1);
  assert.equal(R.findDisabledRoute('/plugins/notifications'), null);

  // 3. Disable mock plugin -> excluded from menus, routes, and dashboard widget slots, and caught by findDisabledRoute
  assert.equal(R.setPluginEnabled('example.notifications', false), true);
  assert.equal(R.resolveMenus(serverMenus).some(m => m.id === 'example.notifications'), false);
  assert.equal(R.matchRoute('/plugins/notifications', serverMenus), null);
  assert.equal(R.resolveDashboardWidgets('extensions').length, 0);
  const disabled = R.findDisabledRoute('/plugins/notifications');
  assert.ok(disabled && disabled.id === 'example.notifications', 'direct URL to disabled plugin must resolve safe fallback');

  // 4. Disable built-in server menu -> filtered out cleanly
  assert.equal(R.setPluginEnabled('releases', false), true);
  assert.equal(R.resolveMenus(serverMenus).some(m => m.id === 'releases'), false);
  assert.equal(R.matchRoute('/releases/REL-1', serverMenus), null);
  assert.equal(R.findDisabledRoute('/releases/REL-1')?.id, 'releases');

  // 5. Re-enable and unregister cleanly
  R.setPluginEnabled('releases', true);
  assert.equal(R.unregisterPlugin('example.notifications'), true);
  unsub();
  assert.ok(events.length >= 4);
});

test('CASE-NERV-1266: rejects duplicate ID overwrite, blocks unregistered server-menu resurrection, and parses exact flow query key', () => {
  const { registry: R } = loadExtensionRegistry();
  const serverMenus = [
    { id: 'dashboard', path: '/dashboard', title: '대시보드' },
    { id: 'cases', path: '/work', title: '업무' },
    { id: 'hub', path: '/hub', title: '산출물 허브' },
    { id: 'server_only_legacy', path: '/legacy-extra', title: 'Legacy Extra' }
  ];

  // 1. Duplicate ID registration must be rejected and preserve builtin metadata, state, and routes
  assert.throws(() => R.registerPlugin({ id: 'cases', builtin: false, route: { path: '/hijack' } }), /already registered/);
  assert.equal(R.getPlugin('cases').builtin, true, 'built-in flag must be preserved');
  assert.equal(R.matchRoute('/work', serverMenus)?.id, 'cases', 'built-in route must be preserved');

  // 2. Unregistering hub after disabling must NOT allow server menu resurrection; unknown server-only menus remain compatible
  assert.equal(R.setPluginEnabled('hub', false), true);
  assert.equal(R.matchRoute('/hub', serverMenus), null);
  assert.equal(R.unregisterPlugin('hub'), true);
  assert.equal(R.isPluginUnregistered('hub'), true);
  assert.equal(R.isPluginEnabled('hub'), false);
  assert.equal(R.matchRoute('/hub', serverMenus), null, 'unregistered hub must NOT resurrect from serverMenus');
  assert.equal(R.resolveMenus(serverMenus).some(m => m.id === 'hub'), false, 'unregistered hub must stay excluded from menus');
  const unregFallback = R.findDisabledRoute('/hub');
  assert.ok(unregFallback && unregFallback.id === 'hub' && unregFallback.state === 'unregistered');

  // Unknown server-only menu with no registration history stays compatible
  assert.equal(R.isPluginEnabled('server_only_legacy'), true);
  assert.equal(R.matchRoute('/legacy-extra', serverMenus)?.id, 'server_only_legacy');

  // Re-registering previously unregistered hub restores it cleanly without duplicates
  R.registerPlugin({
    id: 'hub', builtin: true, order: 50,
    extension_points: ['route', 'menu'],
    route: { path: '/hub', prefixes: ['/hub'] },
    menu: { id: 'hub', path: '/hub', title: 'Artifact Hub', railGroup: 'workflow', order: 50 }
  });
  assert.equal(R.isPluginUnregistered('hub'), false);
  assert.equal(R.isPluginEnabled('hub'), true);
  assert.equal(R.matchRoute('/hub', serverMenus)?.id, 'hub');
  assert.equal(R.resolveMenus(serverMenus).filter(m => m.id === 'hub').length, 1);

  // 3. Exact flow query key parsing on /work/runs
  assert.equal(R.matchRoute('/work/runs', serverMenus, '?flow')?.id, 'dashboard', '?flow -> dashboard');
  assert.equal(R.matchRoute('/work/runs', serverMenus, '?flow=abc')?.id, 'dashboard', '?flow=abc -> dashboard');
  assert.equal(R.matchRoute('/work/runs', serverMenus, '?tab=1&flow=abc')?.id, 'dashboard', '?tab=1&flow=abc -> dashboard');
  assert.equal(R.matchRoute('/work/runs', serverMenus, '?workflow=abc')?.id, 'cases', '?workflow=abc -> cases');
  assert.equal(R.matchRoute('/work/runs', serverMenus, '?myflow=1')?.id, 'cases', '?myflow=1 -> cases');
});

test('CASE-NERV-1252: cost-ui and hub-ui use Gateway Port + pure DTO/Mapper with zero direct Host.* calls in views', () => {
  const costFiles = ['cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'];
  const hubFiles = [
    'hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java',
    'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java',
    'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubViewerPanel.java',
    'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubLineagePanel.java'
  ];

  for (const rel of [...costFiles, ...hubFiles]) {
    const src = fs.readFileSync(path.join(uiRoot, rel), 'utf8');
    assert.doesNotMatch(src, /\bHost\.(register|go|loadOrgImpact|canManage|currentZone|syncURL|setContextFocus|requestDeclassify)\(/,
      `${rel} must communicate through injected Gateway Port instead of static Host.*`);
  }

  // Pure Java unit test of CostSummaryDto/CostSummaryMapper and HubArtifactDto/HubArtifactMapper (no GWT runtime needed)
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-ui-port-test-'));
  try {
    const javaSources = [
      path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/CostSummaryDto.java'),
      path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/CostSummaryMapper.java'),
      path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubArtifactDto.java'),
      path.join(uiRoot, 'hub-ui/src/main/java/dev/sayaya/nerv/hub/HubArtifactMapper.java')
    ];
    const harnessPath = path.join(tmpDir, 'PortMapperUnitTest.java');
    fs.writeFileSync(harnessPath, `
import dev.sayaya.nerv.cost.CostSummaryDto;
import dev.sayaya.nerv.cost.CostSummaryMapper;
import dev.sayaya.nerv.hub.HubArtifactDto;
import dev.sayaya.nerv.hub.HubArtifactMapper;

public class PortMapperUnitTest {
    private static void check(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }
    public static void main(String[] args) {
        CostSummaryDto empty = CostSummaryMapper.fromRaw(" secure ", Double.NaN, -5.0, 0.0, 0.0, 0, 0, 0, 0);
        check("secure".equals(empty.zone), "zone trimmed");
        check(empty.isEmpty(), "empty summary");
        check(empty.totalTokens == 0.0 && empty.totalRetryWasteTokens == 0.0, "non-finite/negative clamped");
        check(empty.retryWasteRatioPct() == 0.0, "zero division safe");

        CostSummaryDto populated = CostSummaryMapper.fromRaw("secure", 1000.0, 250.0, 1.25, 0.9, 2, 1, 3, 1);
        check(!populated.isEmpty(), "non-empty summary");
        check(Math.abs(populated.retryWasteRatioPct() - 25.0) < 0.001, "retry waste pct");

        HubArtifactDto cleanLatest = HubArtifactMapper.fromRaw(" specs/design.md ", " 3 ", "secure", "false", "false");
        check("specs/design.md@v3|secure".equals(cleanLatest.key()), "canonical artifact key");
        check(cleanLatest.versionNumber == 3, "parsed version");
        check("clean".equals(cleanLatest.bucket()), "clean bucket");
        check("done".equals(cleanLatest.tone(true)), "secure latest tone");
        check("neutral".equals(cleanLatest.tone(false)), "older version tone");

        HubArtifactDto tainted = HubArtifactMapper.fromRaw("specs/leak.md", "bad", "open", "true", "true");
        check(tainted.versionNumber == 0, "invalid version defaults to 0");
        check("tainted".equals(tainted.bucket()), "tainted beats stale");
        check("error".equals(tainted.tone(true)), "tainted tone is error");
        System.out.println("JAVA_PORT_MAPPER_TESTS_OK");
    }
}
`, 'utf8');

    execFileSync('javac', ['-d', tmpDir, ...javaSources, harnessPath], { stdio: 'pipe' });
    const out = execFileSync('java', ['-cp', tmpDir, 'PortMapperUnitTest'], { encoding: 'utf8' });
    assert.match(out, /JAVA_PORT_MAPPER_TESTS_OK/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test('CASE-NERV-1288: host manifest assembly rejects external URLs, gates unauthorized/disabled features, deduplicates loads, handles failures, and cleans up on revoke', async () => {
  const regSrc = fs.readFileSync(path.join(jsDir, '01b-ui-extension-registry.js'), 'utf8');
  const loaderSrc = fs.readFileSync(path.join(jsDir, '01c-package-bundle-loader.js'), 'utf8');

  // Mock minimal DOM head + fetch to exercise NervPackageLoader end-to-end without browser
  const headChildren = [];
  let failNextCss = false;
  const fetchCalls = [];
  const makeNode = (tag) => {
    const node = {
      tagName: tag.toUpperCase(),
      dataset: {},
      rel: '',
      href: '',
      src: '',
      removed: false,
      remove() {
        this.removed = true;
        const i = headChildren.indexOf(this);
        if (i >= 0) headChildren.splice(i, 1);
      }
    };
    return node;
  };
  const doc = {
    head: {
      querySelector(sel) {
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) return headChildren.find(n => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]) || null;
        const mJs = sel.match(/script\[data-nerv-pkg-js="([^"]+)"\]/);
        if (mJs) return headChildren.find(n => n.tagName === 'SCRIPT' && n.dataset.nervPkgJs === mJs[1]) || null;
        return null;
      },
      append(node) {
        headChildren.push(node);
        queueMicrotask(() => {
          if (node.tagName === 'LINK' && failNextCss) {
            failNextCss = false;
            node.onerror && node.onerror(new Error('network error'));
          } else {
            node.onload && node.onload();
          }
        });
      }
    },
    createElement: makeNode
  };

  const sandbox = {
    globalThis: {},
    window: { __nerv_labels: Object.freeze({ 'core.ok': 'OK' }) },
    document: doc,
    BASE: '/nerv',
    lang: 'ko',
    labels: { 'core.ok': 'OK' },
    Map, Set, Array, Object, String, Number, Boolean, Error, Promise, RegExp,
    encodeURIComponent, decodeURIComponent, queueMicrotask,
    fetch: async (url) => {
      fetchCalls.push(url);
      if (url.includes('i18n.ko.json')) {
        return { ok: true, status: 200, json: async () => ({ 'pkg.title': '패키지 제목' }) };
      }
      if (url.includes('i18n.en.json')) {
        return { ok: true, status: 200, json: async () => ({ 'pkg.title': 'Package Title' }) };
      }
      return { ok: false, status: 404, json: async () => ({}) };
    }
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(regSrc + '\n' + loaderSrc, sandbox, { filename: '01b+01c-package-loader.js' });
  const R = sandbox.NervExtensionRegistry;
  const L = sandbox.NervPackageLoader;

  // 1. Reject external arbitrary URLs (no external URL loader)
  assert.equal(R.isSafeSameOriginPath('https://evil.example/a.js'), false);
  assert.equal(R.isSafeSameOriginPath('http://evil.example/a.css'), false);
  assert.equal(R.isSafeSameOriginPath('//cdn.example/a.js'), false);
  assert.equal(R.isSafeSameOriginPath('javascript:alert(1)'), false);
  assert.equal(R.isSafeSameOriginPath('data:text/javascript,1'), false);
  assert.equal(R.isSafeSameOriginPath('/packages/../secret.js'), false);
  assert.equal(R.isSafeSameOriginPath('/api/packages/demo/bundle.js'), true);

  // Authenticated modules own their route only after activate() succeeds.
  R.applyHostPackageManifest({contract_version: 1, features: [{
    id: "secure-module", effective_state: "enabled", ui_extension_ids: ["pkg.secure-module.view"],
    package: {route: "/plugins/secure-module", bundle_path: "/api/packages/secure-module/bundle.js"}
  }]});
  assert.ok(!R.matchRoute("/plugins/secure-module", []));
  assert.ok(!R.getPlugin("pkg.secure-module.view"));

  // A metadata-only route must not preempt the authenticated iframe renderer.
  R.applyHostPackageManifest({contract_version: 1, features: [{
    id: "ext-notes", effective_state: "enabled", ui_extension_ids: ["ext-notes-ui"],
    package: {kind:"external", isolation:"iframe", route:"/plugins/ext-notes", frame_path:"/api/packages/ext-notes/frame.html"}
  }]});
  assert.ok(!R.matchRoute("/plugins/ext-notes", []));
  assert.ok(!R.getPlugin("ext-notes-ui"));

  // 2. Static host manifest assembly + external URL rejection
  const res = R.applyHostPackageManifest({
    contract_version: 1,
    features: [
      { id: 'releases', effective_state: 'enabled', ui_extension_ids: ['releases'] },
      { id: 'cases', effective_state: 'disabled', ui_extension_ids: ['cases'] },
      {
        id: 'pkg.audit',
        title: 'Audit Trail',
        effective_state: 'enabled',
        ui_extension_ids: ['pkg.audit'],
        package: {
          api_path: '/api/packages/pkg.audit/read',
          bundle_path: '/packages/pkg.audit/bundle.js',
          css_path: '/packages/pkg.audit/bundle.css',
          i18n_path: '/packages/pkg.audit/i18n.{lang}.json',
          route: '/plugins/audit',
          scopes: ['audit:read'],
          data_version: '1'
        }
      },
      {
        id: 'pkg.evil',
        effective_state: 'enabled',
        ui_extension_ids: ['pkg.evil'],
        package: { bundle_path: 'https://evil.example/exploit.js', route: '/plugins/evil' }
      }
    ]
  });
  assert.equal(res.applied, true);
  assert.equal(res.rejected.length, 1, 'external bundle_path must be rejected');
  assert.equal(res.rejected[0].id, 'pkg.evil');
  assert.equal(R.matchRoute('/plugins/audit', [])?.id, 'pkg.audit');

  // 3. Disabled / unregistered / unauthorized features are NEVER loaded
  const disabledSkip = await L.ensureFeaturePackage('cases');
  assert.equal(disabledSkip.skipped, true);
  assert.equal(disabledSkip.reason, 'disabled');
  const unauthSkip = await L.ensureFeaturePackage('hub');
  assert.equal(unauthSkip.skipped, true);
  assert.equal(unauthSkip.reason, 'unauthorized');
  assert.equal(fetchCalls.length, 0, 'no network fetches for skipped features');

  // 4. Load failure cleans up failed tag & allows clean retry
  failNextCss = true;
  await assert.rejects(() => L.ensureFeaturePackage('releases'), /Failed to load CSS/);
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="releases"]'), null, 'failed CSS tag must be removed');
  const retryRes = await L.ensureFeaturePackage('releases');
  assert.equal(retryRes.loaded, true);

  // 5. Concurrent direct-link + revisit deduplication (0 duplicate requests)
  const fetchesBefore = fetchCalls.length;
  const [p1, p2] = await Promise.all([
    L.ensureFeaturePackage('pkg.audit'),
    L.ensureFeaturePackage('pkg.audit')
  ]);
  const p3 = await L.ensureFeaturePackage('pkg.audit');
  assert.equal(p1.loaded, true);
  assert.equal(p2.loaded, true);
  assert.equal(p3.deduped, true, 'revisit must be deduplicated with 0 network requests');
  assert.equal(fetchCalls.length - fetchesBefore, 1, 'single-flight i18n fetch only once');
  assert.equal(sandbox.window.__nerv_labels['pkg.title'], '패키지 제목');

  // 6. Locale switch reloads ONLY already-loaded features
  const beforeSwitch = fetchCalls.length;
  await L.reloadLoadedFeatureI18n('en');
  assert.equal(sandbox.window.__nerv_labels['pkg.title'], 'Package Title');
  assert.equal(fetchCalls.length - beforeSwitch, 2, 'only loaded releases + pkg.audit i18n reloaded');

  // 7. Permission revocation / unregister cleans up CSS, menu, dashboard widget, route, and subscriptions
  R.applyHostPackageManifest({
    contract_version: 1,
    features: [
      { id: 'releases', effective_state: 'enabled', ui_extension_ids: ['releases'] },
      {
        id: 'pkg.audit',
        title: 'Audit Trail',
        effective_state: 'enabled',
        ui_extension_ids: ['pkg.audit'],
        dashboardWidgets: [{ id: 'audit-summary', slot: 'extensions', order: 5 }],
        package: {
          api_path: '/api/packages/pkg.audit/read',
          bundle_path: '/packages/pkg.audit/bundle.js',
          css_path: '/packages/pkg.audit/bundle.css',
          i18n_path: '/packages/pkg.audit/i18n.{lang}.json',
          route: '/plugins/audit'
        }
      }
    ]
  });
  // Register a host-declared plugin with both menu & dashboard widget (fresh id so registerPlugin runs with dashboardWidgets)
  R.applyHostPackageManifest({
    contract_version: 1,
    features: [
      { id: 'releases', effective_state: 'enabled', ui_extension_ids: ['releases'] },
      {
        id: 'pkg.audit',
        title: 'Audit Trail',
        effective_state: 'enabled',
        ui_extension_ids: ['pkg.audit'],
        package: {
          api_path: '/api/packages/pkg.audit/read',
          bundle_path: '/packages/pkg.audit/bundle.js',
          css_path: '/packages/pkg.audit/bundle.css',
          i18n_path: '/packages/pkg.audit/i18n.{lang}.json',
          route: '/plugins/audit'
        }
      },
      {
        id: 'pkg.metrics',
        title: 'Metrics Pack',
        effective_state: 'enabled',
        ui_extension_ids: ['pkg.metrics'],
        dashboardWidgets: [{ id: 'metrics-kpi', slot: 'extensions', order: 10 }],
        package: {
          bundle_path: '/packages/pkg.metrics/bundle.js',
          css_path: '/packages/pkg.metrics/bundle.css',
          i18n_path: '/packages/pkg.metrics/i18n.{lang}.json',
          route: '/plugins/metrics'
        }
      }
    ]
  });
  await L.ensureFeaturePackage('pkg.metrics');
  assert.ok(R.resolveMenus([]).some(m => m.id === 'pkg.metrics'), 'active package menu must appear in resolveMenus');
  assert.ok(R.resolveDashboardWidgets('extensions').some(w => w.id === 'metrics-kpi' && w.pluginId === 'pkg.metrics'),
    'active package dashboard widget must appear in resolveDashboardWidgets');

  let cleanedSub = 0;
  let cleanedMetricsSub = 0;
  L.registerCleanup('pkg.audit', () => { cleanedSub++; });
  L.registerCleanup('pkg.metrics', () => { cleanedMetricsSub++; });
  R.applyHostPackageManifest({
    contract_version: 1,
    features: [{ id: 'releases', effective_state: 'enabled', ui_extension_ids: ['releases'] }]
  });
  assert.equal(cleanedSub, 1, 'revoked package cleanup callback must run');
  assert.equal(cleanedMetricsSub, 1, 'revoked metrics package cleanup callback must run');
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="pkg.audit"]'), null, 'revoked package CSS must be removed');
  assert.equal(doc.head.querySelector('link[data-nerv-pkg-css="pkg.metrics"]'), null, 'revoked metrics CSS must be removed');
  assert.equal(R.matchRoute('/plugins/audit', []), null, 'revoked package route must not match');
  assert.equal(R.matchRoute('/plugins/metrics', []), null, 'revoked metrics route must not match');
  assert.equal(R.resolveMenus([]).some(m => m.id === 'pkg.metrics'), false, 'revoked package menu must be removed from resolveMenus');
  assert.equal(R.resolveDashboardWidgets('extensions').some(w => w.pluginId === 'pkg.metrics'), false,
    'revoked package dashboard widget must be removed from resolveDashboardWidgets');

  // 8. Verify split build artifacts exist and reduce initial transfer
  const webapp = path.join(uiRoot, 'shell-ui/src/main/webapp');
  const manifest = JSON.parse(fs.readFileSync(path.join(webapp, 'packages/manifest.json'), 'utf8'));
  assert.ok(manifest.packages.releases.css_bytes > 30000);
  assert.ok(manifest.packages.cases.css_bytes > 60000);
  assert.ok(manifest.packages.onboarding.css_bytes > 40000);
  assert.ok(manifest.packages.settings.js_bytes > 30000);
  const coreCssBytes = fs.statSync(path.join(webapp, 'console.css')).size;
  assert.ok(coreCssBytes < 450000, `core console.css should be trimmed by split packages (got ${coreCssBytes}B)`);
});

test('CASE-NERV-1288: legacy server compatibility (/api/capabilities 404 + split i18n 404 + /api/menus fallback)', async () => {
  const regSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01b-ui-extension-registry.js'), 'utf8');
  const loaderSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01c-package-bundle-loader.js'), 'utf8');
  const headChildren = [];
  const fetchCalls = [];
  const makeNode = (tag) => ({
    tagName: tag.toUpperCase(),
    dataset: {},
    remove() {
      const i = headChildren.indexOf(this);
      if (i >= 0) headChildren.splice(i, 1);
    }
  });
  const doc = {
    head: {
      querySelector(sel) {
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) return headChildren.find(n => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]) || null;
        return null;
      },
      append(node) {
        headChildren.push(node);
        queueMicrotask(() => node.onload && node.onload());
      }
    },
    createElement: makeNode
  };
  const sandbox = {
    globalThis: {},
    window: { __nerv_labels: Object.freeze({ 'releases.title': '기존 릴리즈' }) },
    document: doc,
    BASE: '/nerv',
    lang: 'ko',
    labels: { 'releases.title': '기존 릴리즈' },
    Map, Set, Array, Object, String, Number, Boolean, Error, Promise, RegExp,
    encodeURIComponent, decodeURIComponent, queueMicrotask,
    fetch: async (url) => {
      fetchCalls.push(url);
      // Simulate legacy installation: /api/capabilities -> 404 and split /packages/*/i18n.*.json -> 404
      return { ok: false, status: 404, json: async () => ({}) };
    }
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(regSrc + '\n' + loaderSrc, sandbox, { filename: 'legacy-fallback.js' });
  const R = sandbox.NervExtensionRegistry;
  const L = sandbox.NervPackageLoader;

  const legacyMenus = [
    { id: 'dashboard', path: '/dashboard', title: 'Dashboard' },
    { id: 'releases', path: '/releases', title: 'Releases' },
    { id: 'cases', path: '/work', title: 'Work' }
  ];
  // Legacy host applies /api/menus fallback when /api/capabilities returns 404
  const applied = R.applyHostPackageManifest({ menus: legacyMenus });
  assert.equal(applied.applied, true);
  assert.equal(R.isHostAllowed('releases'), true);
  assert.equal(R.isHostAllowed('cases'), true);
  assert.equal(R.matchRoute('/releases', legacyMenus)?.id, 'releases');
  assert.equal(R.matchRoute('/work', legacyMenus)?.id, 'cases');

  // Loading feature on legacy server tolerates 404 split i18n without throwing and preserves existing labels
  const loadRes = await L.ensureFeaturePackage('releases');
  assert.equal(loadRes.loaded, true);
  assert.equal(sandbox.window.__nerv_labels['releases.title'], '기존 릴리즈');
  // Revisit still deduplicates (0 additional fetch even after 404)
  const fetchesAfterFirst = fetchCalls.length;
  const revisitRes = await L.ensureFeaturePackage('releases');
  assert.equal(revisitRes.deduped, true);
  assert.equal(fetchCalls.length, fetchesAfterFirst);
});

test('CASE-NERV-1288: identical concurrent-entry + revisit scenario eliminates duplicate requests (BEFORE vs AFTER)', async () => {
  const regSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01b-ui-extension-registry.js'), 'utf8');
  const loaderSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01c-package-bundle-loader.js'), 'utf8');

  // Identical scenario: 3 concurrent entries to `releases` + 3 revisits + 2 concurrent entries to `settings` + 2 revisits
  // (total 10 entry invocations across 2 features: 6 for releases [css+i18n], 4 for settings [css+js+i18n])
  // BEFORE baseline (naive uncached/non-deduped loader per entry):
  let beforeNetworkRequests = 0;
  async function naiveLoadFeature(spec) {
    const tasks = [];
    if (spec.css_path) tasks.push(Promise.resolve().then(() => { beforeNetworkRequests++; }));
    if (spec.bundle_path) tasks.push(Promise.resolve().then(() => { beforeNetworkRequests++; }));
    if (spec.i18n_path) tasks.push(Promise.resolve().then(() => { beforeNetworkRequests++; }));
    await Promise.all(tasks);
  }
  const releasesSpec = { css_path: '/packages/releases/bundle.css', i18n_path: '/packages/releases/i18n.ko.json' };
  const settingsSpec = { css_path: '/packages/settings/bundle.css', bundle_path: '/packages/settings/bundle.js', i18n_path: '/packages/settings/i18n.ko.json' };
  await Promise.all([naiveLoadFeature(releasesSpec), naiveLoadFeature(releasesSpec), naiveLoadFeature(releasesSpec)]);
  await naiveLoadFeature(releasesSpec);
  await naiveLoadFeature(releasesSpec);
  await naiveLoadFeature(releasesSpec);
  await Promise.all([naiveLoadFeature(settingsSpec), naiveLoadFeature(settingsSpec)]);
  await naiveLoadFeature(settingsSpec);
  await naiveLoadFeature(settingsSpec);
  // BEFORE: 6 * 2 + 4 * 3 = 24 requests (19 duplicate requests beyond the 5 unique assets)
  assert.equal(beforeNetworkRequests, 24);
  const beforeDuplicates = beforeNetworkRequests - 5;
  assert.equal(beforeDuplicates, 19);

  // AFTER (NervPackageLoader with single-flight + loaded cache):
  const headChildren = [];
  let afterCssRequests = 0;
  let afterJsRequests = 0;
  let afterI18nRequests = 0;
  const makeNode = (tag) => ({
    tagName: tag.toUpperCase(),
    dataset: {},
    remove() {
      const i = headChildren.indexOf(this);
      if (i >= 0) headChildren.splice(i, 1);
    }
  });
  const doc = {
    head: {
      querySelector(sel) {
        const mCss = sel.match(/link\[data-nerv-pkg-css="([^"]+)"\]/);
        if (mCss) return headChildren.find(n => n.tagName === 'LINK' && n.dataset.nervPkgCss === mCss[1]) || null;
        const mJs = sel.match(/script\[data-nerv-pkg-js="([^"]+)"\]/);
        if (mJs) return headChildren.find(n => n.tagName === 'SCRIPT' && n.dataset.nervPkgJs === mJs[1]) || null;
        return null;
      },
      append(node) {
        headChildren.push(node);
        if (node.tagName === 'LINK') afterCssRequests++;
        if (node.tagName === 'SCRIPT') afterJsRequests++;
        queueMicrotask(() => node.onload && node.onload());
      }
    },
    createElement: makeNode
  };
  const sandbox = {
    globalThis: {},
    window: { __nerv_labels: Object.freeze({}) },
    document: doc,
    BASE: '/nerv',
    lang: 'ko',
    labels: {},
    Map, Set, Array, Object, String, Number, Boolean, Error, Promise, RegExp,
    encodeURIComponent, decodeURIComponent, queueMicrotask,
    fetch: async () => {
      afterI18nRequests++;
      return { ok: true, status: 200, json: async () => ({ 'k': 'v' }) };
    }
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(regSrc + '\n' + loaderSrc, sandbox, { filename: 'dedup-benchmark.js' });
  const L = sandbox.NervPackageLoader;

  await Promise.all([
    L.ensureFeaturePackage('releases'),
    L.ensureFeaturePackage('releases'),
    L.ensureFeaturePackage('releases')
  ]);
  await L.ensureFeaturePackage('releases');
  await L.ensureFeaturePackage('releases');
  await L.ensureFeaturePackage('releases');
  await Promise.all([
    L.ensureFeaturePackage('settings'),
    L.ensureFeaturePackage('settings')
  ]);
  await L.ensureFeaturePackage('settings');
  await L.ensureFeaturePackage('settings');

  const afterNetworkRequests = afterCssRequests + afterJsRequests + afterI18nRequests;
  const afterDuplicates = afterNetworkRequests - 5;
  assert.equal(afterNetworkRequests, 5, 'AFTER must issue exactly 5 unique asset requests');
  assert.equal(afterDuplicates, 0, 'AFTER duplicate requests must be 0 (down from 19)');
  assert.equal(L.getMetrics().deduped, 8, '8 concurrent/revisit calls deduplicated');
});

test('CASE-NERV-1276: core shell (00~06) delegates domain subtabs, drawers, entity links, endpoints, and route hooks to NervExtensionRegistry', () => {
  const navSrc = fs.readFileSync(path.join(jsDir, '05-core-routing-nav.js'), 'utf8');
  const mobileWsSrc = fs.readFileSync(path.join(jsDir, '06-mobile-context-and-workspace.js'), 'utf8');
  const ctxSrc = fs.readFileSync(path.join(jsDir, '06b-shell-plugin-context.js'), 'utf8');

  // 1. Core shell must not hardcode companion subtabs or direct inbox drawer coupling
  assert.doesNotMatch(navSrc, /COMPANION_SUBTAB_IDS/, '05-core-routing-nav.js must not hardcode COMPANION_SUBTAB_IDS');
  assert.doesNotMatch(navSrc, /COMPANION_TAB_PATHS/, '05-core-routing-nav.js must not hardcode COMPANION_TAB_PATHS');
  assert.doesNotMatch(navSrc, /COMPANION_TAB_ICONS/, '05-core-routing-nav.js must not hardcode COMPANION_TAB_ICONS');
  assert.doesNotMatch(navSrc, /syncInboxDrawerToggle\(/, '05-core-routing-nav.js must sync drawers via NervExtensionRegistry.resolveDrawers');
  assert.match(navSrc, /NervExtensionRegistry\.resolveSubtabs\(/, '05-core-routing-nav.js must resolve subtabs declaratively');
  assert.match(navSrc, /NervExtensionRegistry\.resolveDrawers\(/, '05-core-routing-nav.js must resolve drawers declaratively');
  assert.match(navSrc, /NervExtensionRegistry\.resolveEndpoint\(/, '05-core-routing-nav.js must resolve endpoints declaratively');
  assert.match(navSrc, /NervExtensionRegistry\.invokeDeactivate\(/, '05-core-routing-nav.js must invoke plugin deactivation on disable/unregister');
  assert.match(mobileWsSrc, /NervExtensionRegistry\.resolveWorkspaceSwitchReset\(/, '06-mobile-context-and-workspace.js must delegate workspace reset path to registry');
  assert.match(mobileWsSrc, /NervExtensionRegistry\.filterAcceptedServerMenus\(/, '06-mobile-context-and-workspace.js must filter menus via registry');
  assert.match(ctxSrc, /function createShellPluginContext\(/, '06b-shell-plugin-context.js must expose explicit Shell Plugin Context port');

  // 2. Domain JS modules must attach as independent feature plugins via NervExtensionRegistry.attachFeatureModule
  for (const [file, id] of [
    ['07-inbox-drawer.js', 'inbox'],
    ['12-releases-and-peers.js', 'releases'],
    ['15-seats-cases-and-decisions.js', 'seats'],
    ['16-work.js', 'cases']
  ]) {
    const src = fs.readFileSync(path.join(jsDir, file), 'utf8');
    assert.match(src, new RegExp(`NervExtensionRegistry\\.attachFeatureModule\\("${id}"`),
      `${file} must register as feature module "${id}"`);
    assert.match(src, /\bonDeactivate\s*\(/, `${file} must implement onDeactivate cleanup hook`);
  }
});

test('CASE-NERV-1276: disabling or unregistering all domain plugins keeps core shell (dashboard/settings/onboarding) intact with zero residual menus/subtabs/drawers/links', () => {
  const { registry: R } = loadExtensionRegistry();
  const serverMenus = [
    { id: 'dashboard', path: '/dashboard', title: '대시보드' },
    { id: 'inbox', path: '/inbox', title: '결정 수신함', badge: 3 },
    { id: 'cases', path: '/work', title: '업무' },
    { id: 'releases', path: '/releases', title: '릴리즈 및 배포' },
    { id: 'seats', path: '/companions', title: '컴패니언' },
    { id: 'agents', path: '/agents', title: '런타임' },
    { id: 'cost', path: '/cost', title: '비용' }
  ];

  // Attach mock drawer + deactivation hooks simulating 07-inbox-drawer / 12-releases / 15-seats / 16-work
  const deactivated = [];
  const closedDrawers = [];
  R.attachFeatureModule('inbox', {
    drawer: { id: 'inbox-drawer', slot: 'toolbar', order: 10, sync: () => {}, close: () => closedDrawers.push('inbox-drawer') },
    onDeactivate: () => deactivated.push('inbox')
  });
  R.attachFeatureModule('releases', { onDeactivate: () => deactivated.push('releases') });
  R.attachFeatureModule('seats', { onDeactivate: () => deactivated.push('seats') });
  R.attachFeatureModule('cases', { onDeactivate: () => deactivated.push('cases') });

  // Verify enabled state first
  assert.equal(R.resolveEndpoint('hub', 'secure'), 'secure/hub');
  assert.equal(R.resolveEndpoint('releases', 'secure'), 'releases');
  assert.equal(R.resolveRailParent('agents'), 'seats');
  assert.equal(R.resolveRailParent('cost'), 'seats');
  assert.equal(R.isRailVisible('agents'), false);
  assert.equal(R.isRailVisible('seats'), true);
  assert.deepEqual(Array.from(R.resolveSubtabs('seats', serverMenus).map(t => t.id)), ['seats', 'agents', 'cost']);
  assert.equal(R.resolveDrawers().map(d => d.id).join(','), 'inbox-drawer');
  assert.equal(R.resolveEntityRoute('CASE-1276'), '/work/cases/CASE-1276');
  assert.equal(R.resolveEntityRoute('REL-1276'), '/releases/REL-1276');
  assert.equal(R.resolveEntityRoute('RRUN-9'), '/work/runs/RRUN-9');
  assert.equal(R.resolveWorkspaceSwitchReset('/releases/REL-1'), '/releases');

  // Disable inbox, releases, cases, and unregister seats
  R.setPluginEnabled('inbox', false);
  R.invokeDeactivate('inbox', {});
  R.setPluginEnabled('releases', false);
  R.invokeDeactivate('releases', {});
  R.setPluginEnabled('cases', false);
  R.invokeDeactivate('cases', {});
  const seatsSnapshot = R.getPlugin('seats');
  R.unregisterPlugin('seats');
  R.invokeDeactivate('seats', {});

  // Core shell screens remain fully operational
  assert.equal(R.matchRoute('/dashboard', serverMenus)?.id, 'dashboard');
  assert.equal(R.matchRoute('/settings', serverMenus)?.id, 'settings');
  assert.equal(R.matchRoute('/onboarding', serverMenus)?.id, 'onboarding');
  assert.deepEqual(Array.from(R.resolveMenus(serverMenus).map(m => m.id)), ['dashboard', 'agents', 'cost']);

  // Disabled/unregistered domain plugins leave zero residual drawers, routes, entity links, or subtab leaks
  assert.equal(R.resolveDrawers().length, 0, 'inbox drawer must disappear when inbox plugin is disabled');
  assert.equal(R.resolveEntityRoute('CASE-1276'), '', 'disabled cases plugin must not resolve CASE- entity route');
  assert.equal(R.resolveEntityRoute('REL-1276'), '', 'disabled releases plugin must not resolve REL- entity route');
  assert.equal(R.resolveSubtabs('seats', serverMenus).length, 0, 'unregistered seats must not render subtabs');
  assert.equal(R.matchRoute('/inbox', serverMenus), null);
  assert.equal(R.matchRoute('/work', serverMenus), null);
  assert.equal(R.matchRoute('/releases', serverMenus), null);
  assert.equal(R.matchRoute('/companions', serverMenus), null);
  assert.deepEqual(closedDrawers, ['inbox-drawer']);
  assert.deepEqual(deactivated, ['inbox', 'releases', 'cases', 'seats']);

  // Re-enable & re-register cleanly restores everything without duplicates
  R.setPluginEnabled('inbox', true);
  R.setPluginEnabled('releases', true);
  R.setPluginEnabled('cases', true);
  R.registerPlugin({
    id: seatsSnapshot.id,
    builtin: seatsSnapshot.builtin,
    order: seatsSnapshot.order,
    extension_points: seatsSnapshot.extension_points,
    route: seatsSnapshot.route,
    subtab: seatsSnapshot.subtab,
    menu: seatsSnapshot.menu
  });
  assert.equal(R.matchRoute('/companions', serverMenus)?.id, 'seats');
  assert.equal(R.resolveDrawers().length, 1);
  assert.equal(R.resolveEntityRoute('CASE-1276'), '/work/cases/CASE-1276');
  assert.deepEqual(Array.from(R.resolveSubtabs('seats', serverMenus).map(t => t.id)), ['seats', 'agents', 'cost']);
});

test('CASE-NERV-1276: each domain plugin individually disables/unregisters without impacting sibling plugins, core shell, agent-dock, or leaving residual listeners', () => {
  const { registry: R } = loadExtensionRegistry();
  const serverMenus = [
    { id: 'dashboard', path: '/dashboard', title: '대시보드' },
    { id: 'inbox', path: '/inbox', title: '결정 수신함', badge: 2 },
    { id: 'cases', path: '/work', title: '업무' },
    { id: 'releases', path: '/releases', title: '릴리즈 및 배포' },
    { id: 'seats', path: '/companions', title: '컴패니언' },
    { id: 'agents', path: '/agents', title: '런타임' },
    { id: 'cost', path: '/cost', title: '비용' }
  ];

  const domainIds = ['inbox', 'releases', 'cases', 'seats'];
  const routeById = { inbox: '/inbox', releases: '/releases', cases: '/work', seats: '/companions' };
  const activeListeners = new Map();
  const dockState = { caseBindings: new Map([['CASE-1', { seat: 's1' }]]), syncCount: 0, healthy: true };

  // Simulate each plugin attaching its module + scoped listener
  function mountPluginModule(id) {
    let calls = 0;
    const unsub = R.subscribe(() => { calls++; });
    activeListeners.set(id, { unsub, getCalls: () => calls, reset: () => { calls = 0; } });
    R.attachFeatureModule(id, {
      drawer: id === 'inbox' ? { id: 'inbox-drawer', slot: 'toolbar', order: 10, sync: () => {}, close: () => {} } : null,
      onDeactivate(ctx) {
        activeListeners.get(id)?.unsub?.();
        if (id === 'cases') {
          ctx?.state?.setDockCaseBindings?.(new Map());
          ctx?.state?.syncDockDestination?.();
        }
      }
    });
  }

  for (const id of domainIds) mountPluginModule(id);

  const mockCtx = {
    state: {
      setDockCaseBindings: v => { dockState.caseBindings = v; },
      syncDockDestination: () => { dockState.syncCount++; }
    }
  };

  // Individually disable -> unregister -> verify sibling plugins, core shell, agent-dock, and zero residual listeners -> re-register
  for (const target of domainIds) {
    const siblings = domainIds.filter(id => id !== target);
    const snapshot = R.getPlugin(target);

    // 1. Disable single plugin
    assert.equal(R.setPluginEnabled(target, false), true);
    R.invokeDeactivate(target, mockCtx);
    assert.equal(R.matchRoute(routeById[target], serverMenus), null, `disabled ${target} must not match route`);
    assert.equal(R.resolveMenus(serverMenus).some(m => m.id === target), false, `disabled ${target} must be hidden from menus`);

    // Sibling plugins remain active and routable
    for (const sib of siblings) {
      assert.equal(R.isPluginEnabled(sib), true, `sibling ${sib} must stay enabled when ${target} is disabled`);
      assert.equal(R.matchRoute(routeById[sib], serverMenus)?.id, sib, `sibling ${sib} route must stay intact when ${target} is disabled`);
    }

    // Core shell + agent-dock remain intact
    assert.equal(R.matchRoute('/dashboard', serverMenus)?.id, 'dashboard');
    assert.equal(R.matchRoute('/settings', serverMenus)?.id, 'settings');
    assert.equal(R.matchRoute('/onboarding', serverMenus)?.id, 'onboarding');
    assert.equal(dockState.healthy, true);
    if (target === 'cases') {
      assert.equal(dockState.caseBindings.size, 0, 'cases deactivation must clear dockCaseBindings');
      assert.ok(dockState.syncCount >= 1, 'cases deactivation must sync agent-dock destination');
    }

    // 2. Unregister & detach single plugin -> verify zero residual listeners fire on subsequent registry events
    const listenerHandle = activeListeners.get(target);
    listenerHandle.reset();
    assert.equal(R.unregisterPlugin(target), true);
    assert.equal(R.detachFeatureModule(target), true);
    R.setPluginEnabled('dashboard', true); // no-op or trigger event via temporary plugin
    R.registerPlugin({ id: '__probe_' + target, route: { path: '/__probe' } });
    R.unregisterPlugin('__probe_' + target);
    assert.equal(listenerHandle.getCalls(), 0, `unregistered ${target} must leave zero residual listeners`);

    // 3. Re-register cleanly and verify full restoration with zero duplicates
    R.registerPlugin({
      id: snapshot.id,
      builtin: snapshot.builtin,
      order: snapshot.order,
      extension_points: snapshot.extension_points,
      route: snapshot.route,
      subtab: snapshot.subtab,
      entityLinks: snapshot.entityLinks,
      menu: snapshot.menu
    });
    mountPluginModule(target);
    assert.equal(R.matchRoute(routeById[target], serverMenus)?.id, target, `re-registered ${target} must route cleanly`);
    assert.equal(R.resolveMenus(serverMenus).filter(m => m.id === target).length, 1, `re-registered ${target} must not duplicate menus`);
  }

  for (const h of activeListeners.values()) h.unsub();
});

test('CASE-NERV-1275: all 6 remaining GWT UI modules (cases/releases/inbox/seats/agents/settings) use Gateway Port with zero direct Host.* calls and pure Java DTO/Mapper tests pass', () => {
  const modules = [
    { mod: 'cases-ui', pkg: 'cases', root: 'Cases' },
    { mod: 'releases-ui', pkg: 'releases', root: 'Releases' },
    { mod: 'inbox-ui', pkg: 'inbox', root: 'Inbox' },
    { mod: 'seats-ui', pkg: 'seats', root: 'Seats' },
    { mod: 'agents-ui', pkg: 'agents', root: 'Agents' },
    { mod: 'settings-ui', pkg: 'settings', root: 'Settings' }
  ];

  for (const { mod, pkg, root } of modules) {
    const dir = path.join(uiRoot, mod, 'src/main/java/dev/sayaya/nerv', pkg);
    assert.equal(fs.existsSync(path.join(dir, `${root}Gateway.java`)), true, `${mod} must define ${root}Gateway.java`);
    assert.equal(fs.existsSync(path.join(dir, `Host${root}Gateway.java`)), true, `${mod} must define Host${root}Gateway.java`);
    for (const file of fs.readdirSync(dir)) {
      if (!file.endsWith('.java')) continue;
      if (file === `Host${root}Gateway.java`) continue;
      const src = fs.readFileSync(path.join(dir, file), 'utf8');
      assert.doesNotMatch(
        src,
        /\bHost\.[a-z][a-zA-Z0-9_]*\(/,
        `${mod}/${file} must communicate through injected ${root}Gateway instead of static Host.*`
      );
    }
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-ui-port-1275-'));
  try {
    const javaSources = [
      path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionDto.java'),
      path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionMapper.java'),
      path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatSummaryDto.java'),
      path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatSummaryMapper.java'),
      path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentRuntimeDto.java'),
      path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentRuntimeMapper.java'),
      path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsScopeDto.java'),
      path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsScopeMapper.java'),
      path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseItemDto.java'),
      path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseItemMapper.java'),
      path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseItemDto.java'),
      path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseItemMapper.java')
    ];
    const harnessPath = path.join(tmpDir, 'Stage3PortMapperUnitTest.java');
    fs.writeFileSync(harnessPath, `
import dev.sayaya.nerv.inbox.InboxDecisionDto;
import dev.sayaya.nerv.inbox.InboxDecisionMapper;
import dev.sayaya.nerv.seats.SeatSummaryDto;
import dev.sayaya.nerv.seats.SeatSummaryMapper;
import dev.sayaya.nerv.agents.AgentRuntimeDto;
import dev.sayaya.nerv.agents.AgentRuntimeMapper;
import dev.sayaya.nerv.settings.SettingsScopeDto;
import dev.sayaya.nerv.settings.SettingsScopeMapper;
import dev.sayaya.nerv.cases.CaseItemDto;
import dev.sayaya.nerv.cases.CaseItemMapper;
import dev.sayaya.nerv.releases.ReleaseItemDto;
import dev.sayaya.nerv.releases.ReleaseItemMapper;

public class Stage3PortMapperUnitTest {
    private static void check(boolean cond, String msg) {
        if (!cond) throw new AssertionError(msg);
    }
    public static void main(String[] args) {
        InboxDecisionDto dec = InboxDecisionMapper.fromRaw(" CASE-1 ", " DEC-9 ", " deploy ", " urgent ", true);
        check("CASE-1/DEC-9".equals(dec.key()), "decision key");
        check("critical".equals(dec.priority) && dec.priorityRank() == 0, "critical priority");
        check(!dec.batchEligible, "deploy/evidence not batch eligible");

        InboxDecisionDto batchDec = InboxDecisionMapper.fromRaw("CASE-2", "DEC-2", "approval", "normal", false);
        check(batchDec.batchEligible, "standard approval batch eligible");

        SeatSummaryDto seat = SeatSummaryMapper.fromRaw(" backend ", " 백엔드 ", " secure ", " codex ", true);
        check("백엔드 (backend)".equals(seat.label()), "seat display label");
        check(seat.isSecure() && seat.busy, "seat secure & busy");

        AgentRuntimeDto rt = AgentRuntimeMapper.fromRaw(" rt-1 ", " codex ", " BUSY ", " ok ", false);
        check("running".equals(rt.statusBucket), "busy maps to running");
        check(rt.matchesFilter("running", "codex"), "matches filter & query");
        check(!rt.matchesFilter("error", ""), "filtered out by bucket");

        SettingsScopeDto wsScope = SettingsScopeMapper.fromRaw("secure", "nerv", "admin", false, false);
        check(wsScope.isWorkspaceScoped() && wsScope.canAdminWorkspace() && "workspace".equals(wsScope.mode()), "workspace admin scope");
        SettingsScopeDto viewerScope = SettingsScopeMapper.fromRaw("open", "", "", false, false);
        check("viewer".equals(viewerScope.mode()), "viewer scope");

        CaseItemDto c = CaseItemMapper.fromRaw(" CASE-1275 ", " Clean Architecture ", " cell_running ", "");
        check("running".equals(c.lane) && !c.isArchived() && c.matchesQuery("clean"), "case dto");
        CaseItemDto doneC = CaseItemMapper.fromRaw("CASE-1", "Done", "done", "2026-12-30T00:00:00Z");
        check("done".equals(doneC.lane) && doneC.isArchived(), "archived case dto");

        ReleaseItemDto rel = ReleaseItemMapper.fromRaw(" REL-1 ", " v0.10.108 ", " rolled_back ", "");
        check("failed".equals(rel.tone) && rel.matchesQuery("v0.10.108"), "release dto");
        ReleaseItemDto doneRel = ReleaseItemMapper.fromRaw("REL-0", "v0.10.107", "released", "2026-12-29T00:00:00Z");
        check("done".equals(doneRel.tone) && doneRel.isArchived(), "archived release dto");

        System.out.println("STAGE3_PORT_MAPPER_TESTS_OK");
    }
}
`, 'utf8');

    execFileSync('javac', ['-d', tmpDir, ...javaSources, harnessPath], { stdio: 'pipe' });
    const out = execFileSync('java', ['-cp', tmpDir, 'Stage3PortMapperUnitTest'], { encoding: 'utf8' });
    assert.match(out, /STAGE3_PORT_MAPPER_TESTS_OK/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test('CASE-NERV-1304: resolveMenus groups injected workflow packages inside workflow section before organization/scope so 운영 흐름 header never duplicates', () => {
  const { registry: R } = loadExtensionRegistry();
  const serverMenus = [
    { id: 'dashboard', path: '/dashboard', title: '대시보드' },
    { id: 'inbox', path: '/inbox', title: '결정 수신함' },
    { id: 'cases', path: '/work', title: '업무' },
    { id: 'releases', path: '/releases', title: '릴리즈 및 배포' },
    { id: 'hub', path: '/hub', title: '산출물 허브' },
    { id: 'seats', path: '/companions', title: '컴패니언' },
    { id: 'projects', path: '/projects', title: '프로젝트' }
  ];

  // Register a dynamic workflow plugin (same pattern as #1289 document_approval) and an organization plugin
  R.registerPlugin({
    id: 'document_approval',
    order: 75,
    route: { path: '/plugins/document-approval' },
    menu: {
      id: 'document_approval',
      path: '/plugins/document-approval',
      title: '문서 승인',
      railGroup: 'workflow',
      injectIfMissing: true,
      order: 75
    }
  });
  R.registerPlugin({
    id: 'org_audit',
    order: 76,
    route: { path: '/plugins/org-audit' },
    menu: {
      id: 'org_audit',
      path: '/plugins/org-audit',
      title: '조직 감사',
      railGroup: 'organization',
      injectIfMissing: true,
      order: 76
    }
  });

  const resolved = R.resolveMenus(serverMenus);
  const ids = resolved.map(m => m.id);
  const groups = resolved.map(m => R.railGroupForMenu(m.pluginId || m.id));

  // workflow items must all stay contiguous before organization, and organization before scope
  assert.deepEqual(Array.from(ids), [
    'dashboard', 'inbox', 'cases', 'releases', 'hub', 'document_approval',
    'seats', 'org_audit',
    'projects'
  ]);

  // Count group header transitions: workflow must appear exactly once
  const groupHeaders = Array.from(groups).filter((g, i) => i === 0 || g !== groups[i - 1]);
  assert.deepEqual(groupHeaders, ['workflow', 'organization', 'scope']);
});
