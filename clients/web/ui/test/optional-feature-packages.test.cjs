'use strict';

// CASE-NERV-1309: End-to-end unit + real-Chromium browser regression suite for
// optional feature packages (repo, connector, releases, stages):
// - Package-owned screen, menu, KO/EN i18n, scoped styles, and declared-only APIs
// - Zero partial exposure on registration failure
// - Full cleanup & direct/legacy URL blocking on revoke, permission loss, and zone switch (secure -> open)
// - Recovery after re-authorization with zero duplicates
// - Strict two-workspace isolation (ws-alpha vs ws-beta)
// - KO/EN switching, mobile (390px) layout, and legacy link compatibility (/releases/{id}, /releases/stages/**, /projects/**)

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const { URL } = require('node:url');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const jsDir = path.join(webappDir, 'js');
const pkgSrcDir = path.join(uiRoot, 'packages');

function tryLoadPlaywright() {
  for (const cand of [
    path.join(__dirname, 'node_modules/playwright'),
    'playwright'
  ]) {
    try { return require(cand); } catch (_) { /* next */ }
  }
  return null;
}

test('CASE-NERV-1309: repo, connector, releases, stages ESM packages exist in source and assembled webapp/packages manifest', () => {
  const manifest = JSON.parse(fs.readFileSync(path.join(webappDir, 'packages/manifest.json'), 'utf8'));
  for (const id of ['repo', 'connector', 'releases', 'stages']) {
    const srcPath = path.join(pkgSrcDir, id, 'bundle.mjs');
    const outPath = path.join(webappDir, 'packages', id, 'bundle.mjs');
    assert.equal(fs.existsSync(srcPath), true, `missing source bundle for ${id}`);
    assert.equal(fs.existsSync(outPath), true, `missing assembled bundle for ${id}`);
    const src = fs.readFileSync(srcPath, 'utf8');
    assert.match(src, /export function activate\(registry, feature, host\)/, `${id} must export activate(registry, feature, host)`);
    assert.match(src, new RegExp(`PACKAGE_ID = "${id}"`), `${id} must declare matching PACKAGE_ID`);
    assert.match(src, /PACKAGE_VERSION = "1\.0\.0"/, `${id} must declare version 1.0.0`);
    assert.match(src, /data-nerv-pkg-style/, `${id} must manage scoped style tag lifecycle`);
    assert.match(src, /ko:\s*\{[\s\S]*en:\s*\{/, `${id} must include both ko and en messages`);
    assert.ok(manifest.packages[id]?.esm_path === `/packages/${id}/bundle.mjs`, `manifest missing esm_path for ${id}`);
    assert.ok(manifest.packages[id]?.esm_bytes > 500, `manifest esm_bytes invalid for ${id}`);
  }
});

test('CASE-NERV-1309 (Browser): optional packages lifecycle, failure rollback, revoke/zone blocking, re-auth recovery, two-workspace isolation, KO/EN, mobile, and legacy links', async (t) => {
  const pw = tryLoadPlaywright();
  if (!pw) {
    t.skip('Playwright not installed in test/node_modules');
    return;
  }
  const { chromium } = pw;

  // Dynamic server state controlled by test actions
  const state = {
    rev: 1,
    failRepo: false,
    enabledByWs: {
      'ws-alpha': new Set(['repo', 'connector', 'releases', 'stages']),
      'ws-beta': new Set(['repo']) // releases/connector/stages NOT enabled in ws-beta
    },
    dataByWs: {
      'ws-alpha': {
        repo: { workspace_id: 'ws-alpha', repositories: [{ id: 'alpha-core', name: 'org/alpha-core', default_branch: 'main', provider: 'github' }] },
        connector: { workspace_id: 'ws-alpha', connectors: [{ id: 'gh-alpha', name: 'GitHub Alpha', kind: 'github', scope: 'workspace' }] },
        releases: { workspace_id: 'ws-alpha', releases: [{ id: 'REL-2026', version: 'v0.10.108', stage: 'staging', state: 'active' }] },
        stages: { workspace_id: 'ws-alpha', stages: [{ id: 'prod', name: 'Production', kind: 'deploy', target: 'main', policy: 'pr-required' }] }
      },
      'ws-beta': {
        repo: { workspace_id: 'ws-beta', repositories: [{ id: 'beta-app', name: 'org/beta-app', default_branch: 'develop', provider: 'gitlab' }] },
        connector: { workspace_id: 'ws-beta', connectors: [] },
        releases: { workspace_id: 'ws-beta', releases: [] },
        stages: { workspace_id: 'ws-beta', stages: [] }
      }
    }
  };

  const pkgSpecs = {
    repo: { id: 'repo', version: '1.0.0', route: '/plugins/repo', ext: 'pkg.repo.view', title: 'Repositories' },
    connector: { id: 'connector', version: '1.0.0', route: '/plugins/connector', ext: 'pkg.connector.view', title: 'Connectors' },
    releases: { id: 'releases', version: '1.0.0', route: '/plugins/releases', ext: 'pkg.releases.view', title: 'Releases' },
    stages: { id: 'stages', version: '1.0.0', route: '/plugins/stages', ext: 'pkg.stages.view', title: 'Stages' }
  };

  const brokenBundle = `
export function activate(registry, feature, host) {
  const s = document.createElement("style");
  s.dataset.nervPkgStyle = feature.id;
  s.textContent = ".broken { color: red; }";
  document.head.append(s);
  host.onCleanup(() => { window.__brokenCleanupCount = (window.__brokenCleanupCount || 0) + 1; });
  registry.registerPlugin({
    id: feature.ui_extension_ids[0],
    route: { path: feature.package.route, render: () => {} },
    menu: { id: feature.ui_extension_ids[0], path: feature.package.route, title: "Broken Repo", injectIfMissing: true }
  });
  throw new Error("simulated activation failure");
}
`;

  const shellJs = `
let zone = "secure", workspaceID = "ws-alpha", lang = "ko", token = "mgr", BASE = "", nodeAdmin = false;
window.__setCtx = (next) => {
  if (next.zone !== undefined) zone = next.zone;
  if (next.workspaceID !== undefined) workspaceID = next.workspaceID;
  if (next.lang !== undefined) lang = next.lang;
};
function appPath() { return location.pathname || "/"; }
async function request(url, options = {}) {
  const res = await fetch(url, {
    ...options,
    headers: { ...(options.headers || {}), "X-Nerv-Token": token, "X-Nerv-Workspace": workspaceID }
  });
  if (!res.ok) throw Object.assign(new Error(url), { status: res.status });
  return res.json();
}
${fs.readFileSync(path.join(jsDir, '01b-ui-extension-registry.js'), 'utf8')}
${fs.readFileSync(path.join(jsDir, '01d-workspace-packages.js'), 'utf8')}
async function render(opts = {}) {
  const registry = NervExtensionRegistry;
  const nav = document.querySelector("nav");
  const main = document.querySelector("main");
  const activeMenus = registry.resolveMenus([]);
  nav.textContent = activeMenus.map(m => m.id + ":" + m.title).join("|");
  const matched = registry.matchRoute(location.pathname, [], location.search);
  if (!matched) {
    main.innerHTML = "";
    const disabled = registry.findDisabledRoute(location.pathname, location.search);
    main.dataset.blocked = disabled ? disabled.id : "not_found";
    return;
  }
  delete main.dataset.blocked;
  const plugin = registry.getPlugin(matched.pluginId || matched.id);
  const detail = registry.extractDetail(plugin.id, location.pathname);
  await plugin.route.render(main, {
    zone, workspaceID, lang,
    path: location.pathname,
    detail,
    query: location.search,
    navigate: (p) => { history.pushState({}, "", p); }
  });
}
window.__syncAndRender = async (targetUrl) => {
  if (targetUrl) history.pushState({}, "", targetUrl);
  await workspacePackages.sync();
  await render();
};
window.__navigate = async (targetUrl) => {
  history.pushState({}, "", targetUrl);
  await render();
};
`;

  const server = http.createServer((req, res) => {
    const u = new URL(req.url, 'http://127.0.0.1');
    const p = u.pathname;
    if (p === '/shell.js') {
      res.writeHead(200, { 'Content-Type': 'text/javascript; charset=utf-8', 'Cache-Control': 'no-store' });
      res.end(shellJs);
      return;
    }
    if (p === '/api/capabilities') {
      const z = u.searchParams.get('zone');
      const ws = u.searchParams.get('workspace_id');
      if (z !== 'secure') {
        res.writeHead(403, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'secure zone required' }));
        return;
      }
      const enabledSet = state.enabledByWs[ws] || new Set();
      const features = Object.values(pkgSpecs).map(s => ({
        id: s.id,
        version: s.version,
        effective_state: enabledSet.has(s.id) ? 'enabled' : 'disabled',
        ui_extension_ids: [s.ext],
        package: {
          fallback_title: s.title,
          api_path: `/api/packages/${s.id}/read`,
          bundle_path: `/api/packages/${s.id}/bundle.js`,
          route: s.route,
          data_version: 1
        }
      }));
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
      res.end(JSON.stringify({
        contract_version: 1,
        revision: `rev-${state.rev}`,
        zone: z,
        workspace_id: ws,
        features
      }));
      return;
    }
    const modSession = p.match(/^\/api\/packages\/([a-z-]+)\/module-session$/);
    if (modSession) {
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
      res.end(JSON.stringify({ ok: true }));
      return;
    }
    const bundleMatch = p.match(/^\/api\/packages\/([a-z-]+)\/bundle\.js$/);
    if (bundleMatch) {
      const id = bundleMatch[1];
      const ws = u.searchParams.get('workspace_id');
      if (u.searchParams.get('zone') !== 'secure' || !(state.enabledByWs[ws]?.has(id))) {
        res.writeHead(403, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'forbidden' }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'text/javascript; charset=utf-8', 'Cache-Control': 'no-store' });
      if (id === 'repo' && state.failRepo) {
        res.end(brokenBundle);
      } else {
        res.end(fs.readFileSync(path.join(pkgSrcDir, id, 'bundle.mjs'), 'utf8'));
      }
      return;
    }
    const readMatch = p.match(/^\/api\/packages\/([a-z-]+)\/read$/);
    if (readMatch) {
      const id = readMatch[1];
      const ws = u.searchParams.get('workspace_id');
      if (u.searchParams.get('zone') !== 'secure' || !(state.enabledByWs[ws]?.has(id))) {
        res.writeHead(403, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'forbidden' }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
      res.end(JSON.stringify(state.dataByWs[ws]?.[id] || { workspace_id: ws, items: [] }));
      return;
    }
    // SPA shell HTML for any route
    res.writeHead(200, {
      'Content-Type': 'text/html; charset=utf-8',
      'Content-Security-Policy': "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'"
    });
    res.end('<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>nav{overflow-wrap:anywhere}</style><nav></nav><main></main><script src="/shell.js"></script>');
  });

  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const origin = `http://127.0.0.1:${server.address().port}`;
  const browser = await chromium.launch({ headless: true });

  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
    const pageErrors = [];
    page.on('pageerror', e => pageErrors.push(e.message));

    await page.goto(origin + '/plugins/repo', { waitUntil: 'networkidle' });

    // 1. All 4 packages activate cleanly in ws-alpha (secure, KO)
    await page.evaluate(() => window.__syncAndRender('/plugins/repo'));
    const navText = await page.locator('nav').textContent();
    for (const ext of ['pkg.releases.view', 'pkg.stages.view', 'pkg.repo.view', 'pkg.connector.view']) {
      assert.ok(navText.includes(ext), `nav must include ${ext}, got: ${navText}`);
    }
    assert.match(await page.locator('main').textContent(), /org\/alpha-core/);
    assert.equal(await page.locator('style[data-nerv-pkg-style="repo"]').count(), 1);

    // Connector screen
    await page.evaluate(() => window.__navigate('/plugins/connector'));
    assert.match(await page.locator('main').textContent(), /GitHub Alpha/);

    // 2. Legacy link compatibility preserving detail ID, query string, and workspace
    await page.evaluate(() => window.__navigate('/releases/REL-2026?tab=notes&workspace=ws-alpha'));
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-view'), 'releases');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-detail'), 'REL-2026');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-query'), 'tab=notes&workspace=ws-alpha');
    assert.match(await page.locator('main').textContent(), /REL-2026/);

    await page.evaluate(() => window.__navigate('/releases/stages/prod?env=canary'));
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-view'), 'stages');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-detail'), 'prod');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-query'), 'env=canary');

    await page.evaluate(() => window.__navigate('/projects/core?view=policy'));
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-view'), 'stages');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-detail'), 'core');
    assert.equal(await page.locator('main [data-pkg-view]').getAttribute('data-pkg-query'), 'view=policy');

    // 3. Registration failure rolls back partial menu, style, and cleanup subscription
    state.failRepo = true;
    state.rev++;
    await page.evaluate(() => window.__syncAndRender('/plugins/repo'));
    assert.equal((await page.locator('nav').textContent()).includes('pkg.repo.view'), false, 'failed repo must not leak into nav');
    assert.equal(await page.locator('style[data-nerv-pkg-style="repo"]').count(), 0, 'failed repo style must be rolled back');
    assert.equal(await page.locator('main').getAttribute('data-blocked'), 'pkg.repo.view');
    assert.equal(await page.evaluate(() => window.__brokenCleanupCount), 1, 'failed repo cleanup hook must execute');
    state.failRepo = false;

    // 4. Revocation blocks BOTH direct URL (/plugins/releases) AND legacy URL (/releases/REL-2026)
    state.enabledByWs['ws-alpha'].delete('releases');
    state.rev++;
    await page.evaluate(() => window.__syncAndRender('/releases/REL-2026'));
    assert.equal((await page.locator('nav').textContent()).includes('pkg.releases.view'), false);
    assert.equal(await page.locator('style[data-nerv-pkg-style="releases"]').count(), 0);
    assert.equal(await page.locator('main').getAttribute('data-blocked'), 'pkg.releases.view', 'revoked legacy /releases/REL-2026 must be blocked');
    await page.evaluate(() => window.__navigate('/plugins/releases'));
    assert.equal(await page.locator('main').getAttribute('data-blocked'), 'pkg.releases.view', 'revoked direct /plugins/releases must be blocked');

    // 5. Zone switch (secure -> open) clears all packages & blocks direct/legacy URLs (zero inheritance)
    await page.evaluate(() => { window.__setCtx({ zone: 'open' }); return window.__syncAndRender('/plugins/stages'); });
    assert.equal(await page.locator('nav').textContent(), '', 'open zone must inherit zero secure packages');
    assert.equal(await page.locator('style[data-nerv-pkg-style]').count(), 0, 'open zone must remove all package styles');
    assert.ok(await page.locator('main').getAttribute('data-blocked'), 'open zone must block /plugins/stages');

    // 6. Re-authorization recovery (secure + re-enable releases) restores menu, legacy link, and screen with zero duplicates
    state.enabledByWs['ws-alpha'].add('releases');
    state.rev++;
    await page.evaluate(() => { window.__setCtx({ zone: 'secure', lang: 'en' }); return window.__syncAndRender('/releases/REL-2026?tab=notes'); });
    const recoveredNav = await page.locator('nav').textContent();
    assert.equal(recoveredNav.split('|').filter(x => x.startsWith('pkg.releases.view:')).length, 1, 'no duplicate menu after re-auth');
    assert.match(await page.locator('main').textContent(), /Releases package/, 'EN locale must render after language switch');
    assert.match(await page.locator('main').textContent(), /Selected release: REL-2026/);

    // 7. Mobile (390x844) layout has zero horizontal overflow
    await page.setViewportSize({ width: 390, height: 844 });
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, '390px mobile must not overflow');

    // 8. Two-workspace isolation (ws-alpha -> ws-beta)
    await page.evaluate(() => { window.__setCtx({ workspaceID: 'ws-beta', lang: 'ko' }); return window.__syncAndRender('/plugins/repo'); });
    const betaNav = await page.locator('nav').textContent();
    assert.equal(betaNav, 'pkg.repo.view:저장소', 'ws-beta must only expose repo package');
    const betaText = await page.locator('main').textContent();
    assert.match(betaText, /org\/beta-app/, 'ws-beta must render ws-beta data');
    assert.doesNotMatch(betaText, /alpha-core/, 'ws-alpha data must never leak into ws-beta');
    await page.evaluate(() => window.__navigate('/releases/REL-2026'));
    assert.equal(await page.locator('main').getAttribute('data-blocked'), 'pkg.releases.view', 'ws-beta must block unauthorized releases legacy link');

    assert.deepEqual(pageErrors, []);
  } finally {
    await browser.close();
    server.close();
  }
});
