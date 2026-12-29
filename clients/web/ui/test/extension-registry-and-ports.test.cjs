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
