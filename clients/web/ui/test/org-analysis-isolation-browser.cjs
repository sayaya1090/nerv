'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const UI_ROOT = path.resolve(__dirname, '..');
const REPO_ROOT = path.resolve(UI_ROOT, '../../..');
const DEMO_DIR = path.join(UI_ROOT, 'build/demo');
const FALLBACK_DEMO_DIR = path.join(UI_ROOT, 'demo/dist');
const BUILD_DIR = path.join(UI_ROOT, 'build/console');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.wasm': 'application/wasm',
};

function startStaticServer(rootDir, handlers) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const cleanUrl = (req.url || '/').split('?')[0].replace(/^\/nerv-demo(?=\/|$)/, '') || '/';
      if (handlers[cleanUrl]) {
        handlers[cleanUrl](req, res);
        return;
      }
      let filePath = path.join(rootDir, cleanUrl === '/' ? 'index.html' : cleanUrl);
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(rootDir, 'index.html');
      }
      const ext = path.extname(filePath);
      res.writeHead(200, { 'Content-Type': MIME[ext] || 'application/octet-stream' });
      fs.createReadStream(filePath).pipe(res);
    });
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, url: `http://127.0.0.1:${server.address().port}` });
    });
  });
}

function buildOrgAnalysisFrameHtml() {
  const sdkUi = fs.readFileSync(path.join(REPO_ROOT, 'sdk/plugin/ui.js'), 'utf8');
  const pluginUi = fs.readFileSync(path.join(REPO_ROOT, 'examples/ext-org-analysis/ui.js'), 'utf8');
  const release = JSON.stringify({ id: 'ext-org-analysis', version: '1.0.0', command: false });
  return `<!doctype html><!--ext-org-analysis@1.0.0--><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>:root{font:1rem/1.5 system-ui,sans-serif;}</style><main aria-live="polite"></main><script>"use strict";\n${sdkUi}\n${pluginUi}\n;connectPlugin(window,document.querySelector("main"),${release},messages,mount);</script>`;
}

const ANALYSIS_FRAME_HTML = buildOrgAnalysisFrameHtml();

const VIEWPORTS = [
  { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
  { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en' },
  { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko' },
  { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' },
];

async function runViewport(browser, url, basePath, mockSrc, vp) {
  const ctx = await browser.newContext({
    viewport: { width: vp.width, height: vp.height },
    locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US',
    colorScheme: vp.theme,
  });
  const page = await ctx.newPage();
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message || String(err)));

  await page.addInitScript(({ theme, lang }) => {
    try {
      localStorage.setItem('nerv.theme', theme);
      localStorage.setItem('nerv.lang', lang);
    } catch (_) {}
  }, { theme: vp.theme, lang: vp.lang });

  const patchScript = `;(function patch1559OrgAnalysis() {
    window.__org1559 = {
      mode: 'none', // 'none' | 'standalone' | 'coupled' | 'disabled' | 'revoked'
      revision: 'rev-1',
      readDelayMs: 0,
      netLog: [],
    };
    const origFetch = window.fetch;
    window.fetch = async (input, init) => {
      const rawUrl = typeof input === 'string' ? input : (input && input.url) || '';
      const u = new URL(rawUrl, location.href);
      const cleanPath = u.pathname.replace(/^\\/nerv-demo(?=\\/|$)/, '') || '/';
      const method = ((init && init.method) || (typeof input !== 'string' && input && input.method) || 'GET').toUpperCase();
      window.__org1559.netLog.push({ method, path: cleanPath, search: u.search });
      const readHeader = (h, k) => {
        if (!h) return '';
        if (typeof h.get === 'function') return h.get(k) || '';
        const low = k.toLowerCase();
        for (const [hk, hv] of Object.entries(h)) {
          if (hk.toLowerCase() === low) return String(hv || '');
        }
        return '';
      };
      const ws = u.searchParams.get('workspace_id')
        || readHeader(init && init.headers, 'X-Nerv-Workspace')
        || readHeader(typeof input !== 'string' && input && input.headers, 'X-Nerv-Workspace')
        || '';
      const z = u.searchParams.get('zone') || 'secure';

      if (cleanPath.endsWith('/api/menus')) {
        const res = await origFetch(input, init);
        const body = await res.json();
        body.node_admin = true;
        const activeWs = ws === 'ws-other'
          ? { workspace_id: 'ws-other', name: 'Other Workspace' }
          : { workspace_id: 'orders-service', name: 'Orders Service' };
        body.workspace = activeWs;
        body.workspaces = [
          { workspace_id: 'orders-service', name: 'Orders Service' },
          { workspace_id: 'ws-other', name: 'Other Workspace' },
        ];
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (cleanPath === '/api/capabilities' || cleanPath === '/api/package-management') {
        const mode = window.__org1559.mode;
        const features = [];
        const inOrders = z === 'secure' && ws !== 'ws-other';
        if (inOrders && (mode === 'standalone' || mode === 'coupled' || mode === 'disabled' || mode === 'revoked')) {
          features.push({
            id: 'ext-org-analysis',
            title: 'Org Analysis',
            kind: 'external',
            version: '1.0.0',
            effective_state: mode === 'disabled' ? 'disabled' : (mode === 'revoked' ? 'blocked' : 'enabled'),
            permissions: mode === 'revoked' ? [] : ['workspace.read', 'org.analysis.read'],
            ui_extension_ids: ['ext-org-analysis-ui'],
            package: {
              kind: 'external',
              ui_mode: 'isolated_iframe',
              isolation: 'iframe',
              api_path: '/api/packages/ext-org-analysis/read',
              frame_path: '/api/packages/ext-org-analysis/frame.html',
              route: '/plugins/ext-org-analysis',
            },
          });
        }
        if (inOrders && mode === 'coupled') {
          features.push({
            id: 'ext-org-coupling',
            title: 'Org Coupling',
            kind: 'external',
            version: '1.0.0',
            effective_state: 'enabled',
            permissions: ['workspace.read', 'org.coupling.read'],
            ui_extension_ids: ['ext-org-coupling-ui'],
            package: {
              kind: 'external',
              ui_mode: 'none',
              api_path: '/api/packages/ext-org-coupling/read',
            },
          });
        }
        return new Response(JSON.stringify({
          contract_version: 1,
          zone: z,
          workspace_id: ws,
          revision: window.__org1559.revision,
          features,
        }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (cleanPath.endsWith('/module-session')) {
        return new Response(JSON.stringify({ ok: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (cleanPath === '/api/packages/ext-org-analysis/read') {
        const delay = Number(window.__org1559.readDelayMs || 0);
        if (delay > 0) {
          await new Promise(resolve => setTimeout(resolve, delay));
        }
        const mode = window.__org1559.mode;
        if (z !== 'secure' || ws === 'ws-other' || mode === 'none' || mode === 'disabled' || mode === 'revoked') {
          return new Response(JSON.stringify({ error: 'analysis access denied' }), { status: 403, headers: { 'Content-Type': 'application/json' } });
        }
        const payload = mode === 'coupled'
          ? {
              v: 1,
              kind: 'diagnosis',
              diagnosis: {
                recommended_action: 'keep_current',
                alternatives: [
                  { option: 'keep_current', summary: 'Maintain current seats' },
                  { option: 'multi_session', summary: 'Use parallel sessions' },
                ],
              },
            }
          : {
              v: 1,
              kind: 'impact',
              impact: {
                before: { completed_cases: 5, rework_rate: 0.25 },
                after: { completed_cases: 7, rework_rate: 0.1 },
                verdict: 'improved',
                recommendation: 'keep',
              },
            };
        return new Response(JSON.stringify(payload), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      return origFetch(input, init);
    };
  })();`;

  await page.route('**/demo-mock.js*', route => route.fulfill({
    contentType: 'application/javascript',
    body: mockSrc + patchScript,
  }));

  const inspectPluginState = () => page.evaluate(() => {
    const menus = window.NervExtensionRegistry?.resolveMenus?.([]) || [];
    const matchingMenus = menus.filter(m => m && (m.id === 'ext-org-analysis-ui' || m.path === '/plugins/ext-org-analysis'));
    const plugin = window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui') || null;
    const iframes = document.querySelectorAll('iframe[data-package-id="ext-org-analysis"]').length;
    const pluginDom = document.querySelectorAll('[data-package-id="ext-org-analysis"], [data-plugin-id="ext-org-analysis-ui"]').length;
    const net = window.__org1559.netLog || [];
    const legacyCoreCalls = net.filter(r =>
      r.path.includes('/api/telemetry/org-impact') ||
      r.path.includes('/api/org-optimization/diagnose') ||
      r.path.includes('/api/telemetry/org-coupling')
    ).length;
    return {
      iframeCount: iframes,
      pluginDomCount: pluginDom,
      pluginRegistered: Boolean(plugin),
      routeRegistered: Boolean(plugin && plugin.route === '/plugins/ext-org-analysis'),
      menuRegCount: matchingMenus.length,
      legacyCoreCalls,
    };
  });

  // 1. UNINSTALLED STATE: verify core screens (/work, /companions, /cost, /inbox) AND direct plugin route have zero DOM/menu/route/sub/network calls
  await page.goto(`${url}${basePath}/companions?ws=orders-service`, { waitUntil: 'domcontentloaded' });
  const demoBtn = page.getByText(/관리자로 체험|Try as Manager|Try as Admin/i).first();
  if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
    await demoBtn.click();
  }
  await page.locator('#workspace').waitFor({ state: 'visible', timeout: 10000 });
  await page.evaluate(theme => document.documentElement.setAttribute('color-theme', theme), vp.theme);

  for (const route of ['/work', '/companions', '/cost', '/inbox', '/plugins/ext-org-analysis']) {
    await page.evaluate(p => window.NervConsole?.go(p), route);
    await page.waitForTimeout(300);
  }
  await page.evaluate(() => window.NervConsole?.go('/companions'));
  await page.waitForTimeout(300);
  const uninstalledCheck = await page.evaluate(() => {
    const net = window.__org1559.netLog || [];
    const forbidden = net.filter(r =>
      r.path.includes('/api/telemetry/org-impact') ||
      r.path.includes('/api/org-optimization/diagnose') ||
      r.path.includes('/api/telemetry/org-coupling') ||
      r.path.includes('/api/packages/ext-org-analysis/')
    );
    const menus = window.NervExtensionRegistry?.resolveMenus?.([]) || [];
    const matchingMenus = menus.filter(m => m && (m.id === 'ext-org-analysis-ui' || m.path === '/plugins/ext-org-analysis'));
    return {
      orgOptBtn: document.querySelectorAll('#diagnose-org-opt-btn').length,
      orgOptResult: document.querySelectorAll('.org-opt-result').length,
      orgImpactPanel: document.querySelectorAll('.org-impact-panel, .cost-org-impact-panel').length,
      roleGapBtn: document.querySelectorAll('#diagnose-role-gaps-btn').length,
      pluginRegistered: Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui')),
      menuRegCount: matchingMenus.length,
      iframeCount: document.querySelectorAll('iframe[data-package-id="ext-org-analysis"]').length,
      forbiddenNetCount: forbidden.length,
      forbiddenPaths: forbidden.map(r => r.path),
      overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
    };
  });
  assert.equal(uninstalledCheck.orgOptBtn, 0, `${vp.name}: #diagnose-org-opt-btn must not exist when uninstalled`);
  assert.equal(uninstalledCheck.orgOptResult, 0, `${vp.name}: .org-opt-result must not exist when uninstalled`);
  assert.equal(uninstalledCheck.orgImpactPanel, 0, `${vp.name}: org-impact panels must not exist when uninstalled`);
  assert.equal(uninstalledCheck.roleGapBtn, 1, `${vp.name}: core #diagnose-role-gaps-btn must be preserved`);
  assert.equal(uninstalledCheck.pluginRegistered, false, `${vp.name}: route/plugin must not be registered when uninstalled`);
  assert.equal(uninstalledCheck.menuRegCount, 0, `${vp.name}: dedicated menu must not be registered when uninstalled`);
  assert.equal(uninstalledCheck.iframeCount, 0, `${vp.name}: dedicated iframe/subscription must not exist when uninstalled`);
  assert.equal(uninstalledCheck.forbiddenNetCount, 0, `${vp.name}: zero org-analysis network calls when uninstalled, got ${JSON.stringify(uninstalledCheck.forbiddenPaths)}`);

  // 2. STANDALONE INSTALL (org.analysis.read only): impact evaluation only
  await page.evaluate(async () => {
    window.__org1559.mode = 'standalone';
    window.__org1559.revision = 'rev-2';
    await window.NervConsole?.reloadWorkspacePackages?.();
  });
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui')), null, { timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-org-analysis'));
  await page.waitForSelector('iframe[data-package-id="ext-org-analysis"]', { timeout: 15000 });
  const analysisFrame = page.frameLocator('iframe[data-package-id="ext-org-analysis"]');
  await analysisFrame.locator('[data-analysis-mode="standalone"]').waitFor({ state: 'visible', timeout: 10000 });
  await analysisFrame.getByText(vp.lang === 'ko' ? '개선됨' : 'Improved', { exact: true }).waitFor({ timeout: 10000 });

  // 3. COUPLED PROVIDERS (org.analysis.read + org.coupling.read): remounts cleanly into coupled mode with diagnosis
  await page.evaluate(async () => {
    window.__org1559.mode = 'coupled';
    window.__org1559.revision = 'rev-3';
    await window.NervConsole?.reloadWorkspacePackages?.();
  });
  await analysisFrame.locator('[data-analysis-mode="coupled"]').waitFor({ state: 'visible', timeout: 10000 });
  await analysisFrame.getByText(vp.lang === 'ko' ? '현행 유지' : 'Keep current', { exact: true }).waitFor({ timeout: 10000 });
  const coupledOverflow = await page.evaluate(() => Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)));

  // 4. LIVE DISABLE WHILE VIEW IS OPEN + LATE REPLY BLOCKED
  await page.evaluate(async () => {
    window.__org1559.readDelayMs = 260;
    window.__org1559.revision = 'rev-4-slow';
    const p = window.NervConsole?.reloadWorkspacePackages?.();
    setTimeout(() => {
      window.__org1559.mode = 'disabled';
      window.__org1559.readDelayMs = 0;
      window.__org1559.revision = 'rev-4-disabled';
      window.NervConsole?.reloadWorkspacePackages?.();
    }, 50);
    await p;
  });
  await page.waitForTimeout(450);
  const disabledCheck = await inspectPluginState();
  assert.equal(disabledCheck.iframeCount, 0, `${vp.name}: live disable must remove iframe & block late reply`);
  assert.equal(disabledCheck.pluginRegistered, false, `${vp.name}: live disable must unregister route/plugin`);
  assert.equal(disabledCheck.menuRegCount, 0, `${vp.name}: live disable must remove menu`);

  // 5. LIVE REVOKE WHILE VIEW IS OPEN + LATE REPLY BLOCKED -> RE-APPROVAL WITHOUT DUPLICATES
  await page.evaluate(async () => {
    window.__org1559.mode = 'coupled';
    window.__org1559.revision = 'rev-5-reopen';
    await window.NervConsole?.reloadWorkspacePackages?.();
  });
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui')), null, { timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-org-analysis'));
  await page.waitForSelector('iframe[data-package-id="ext-org-analysis"]', { timeout: 15000 });
  await analysisFrame.locator('[data-analysis-mode="coupled"]').waitFor({ state: 'visible', timeout: 10000 });

  await page.evaluate(async () => {
    window.__org1559.readDelayMs = 260;
    window.__org1559.revision = 'rev-5-slow';
    const p = window.NervConsole?.reloadWorkspacePackages?.();
    setTimeout(() => {
      window.__org1559.mode = 'revoked';
      window.__org1559.readDelayMs = 0;
      window.__org1559.revision = 'rev-5-revoked';
      window.NervConsole?.reloadWorkspacePackages?.();
    }, 50);
    await p;
  });
  await page.waitForTimeout(450);
  const revokedCheck = await inspectPluginState();
  assert.equal(revokedCheck.iframeCount, 0, `${vp.name}: live revoke must remove iframe & block late reply`);
  assert.equal(revokedCheck.pluginRegistered, false, `${vp.name}: live revoke must unregister plugin`);
  assert.equal(revokedCheck.menuRegCount, 0, `${vp.name}: live revoke must remove menu`);

  // Re-approve permissions -> restores without duplicate registration
  await page.evaluate(async () => {
    window.__org1559.mode = 'coupled';
    window.__org1559.revision = 'rev-5-reapproved';
    await window.NervConsole?.reloadWorkspacePackages?.();
  });
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui')), null, { timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-org-analysis'));
  await page.waitForSelector('iframe[data-package-id="ext-org-analysis"]', { timeout: 15000 });
  await analysisFrame.locator('[data-analysis-mode="coupled"]').waitFor({ state: 'visible', timeout: 10000 });
  const reapproveCheck = await inspectPluginState();
  assert.equal(reapproveCheck.iframeCount, 1, `${vp.name}: re-approval must mount exactly 1 iframe`);
  assert.equal(reapproveCheck.menuRegCount, 1, `${vp.name}: re-approval must register menu exactly once`);

  // 6. LIVE UNINSTALL (REMOVAL) WHILE VIEW IS OPEN + LATE REPLY BLOCKED -> REINSTALL WITHOUT DUPLICATES
  await page.evaluate(async () => {
    window.__org1559.readDelayMs = 260;
    window.__org1559.revision = 'rev-6-slow';
    const p = window.NervConsole?.reloadWorkspacePackages?.();
    setTimeout(() => {
      window.__org1559.mode = 'none';
      window.__org1559.readDelayMs = 0;
      window.__org1559.revision = 'rev-6-uninstalled';
      window.NervConsole?.reloadWorkspacePackages?.();
    }, 50);
    await p;
  });
  await page.waitForTimeout(450);
  const removedCheck = await inspectPluginState();
  assert.equal(removedCheck.iframeCount, 0, `${vp.name}: live uninstall must remove iframe & block late reply`);
  assert.equal(removedCheck.pluginRegistered, false, `${vp.name}: live uninstall must unregister plugin`);
  assert.equal(removedCheck.menuRegCount, 0, `${vp.name}: live uninstall must remove menu`);

  await page.evaluate(async () => {
    window.__org1559.mode = 'standalone';
    window.__org1559.revision = 'rev-6-reinstalled';
    await window.NervConsole?.reloadWorkspacePackages?.();
  });
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-org-analysis-ui')), null, { timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-org-analysis'));
  await page.waitForSelector('iframe[data-package-id="ext-org-analysis"]', { timeout: 15000 });
  await analysisFrame.locator('[data-analysis-mode="standalone"]').waitFor({ state: 'visible', timeout: 10000 });
  const reinstallCheck = await inspectPluginState();
  assert.equal(reinstallCheck.iframeCount, 1, `${vp.name}: reinstall must mount exactly 1 iframe`);
  assert.equal(reinstallCheck.menuRegCount, 1, `${vp.name}: reinstall must register menu exactly once`);

  // 7. WORKSPACE SWITCH WHILE VIEW IS OPEN (orders-service -> ws-other) + LATE REPLY BLOCKED
  await page.evaluate(async () => {
    window.__org1559.readDelayMs = 260;
    window.__org1559.revision = 'rev-7-slow';
    const p = window.NervConsole?.reloadWorkspacePackages?.();
    setTimeout(() => {
      window.__org1559.readDelayMs = 0;
      window.__org1559.revision = 'rev-7-ws-other';
      const sel = document.getElementById('active-workspace');
      if (sel) {
        sel.value = 'ws-other';
        sel.dispatchEvent(new Event('change', { bubbles: true }));
      }
    }, 50);
    await p;
  });
  await page.waitForTimeout(550);
  const wsSwitchCheck = await inspectPluginState();
  assert.equal(wsSwitchCheck.iframeCount, 0, `${vp.name}: workspace switch to ws-other must teardown iframe & block late reply`);
  assert.equal(wsSwitchCheck.pluginRegistered, false, `${vp.name}: workspace switch to ws-other must unregister plugin`);
  assert.equal(wsSwitchCheck.menuRegCount, 0, `${vp.name}: workspace switch to ws-other must remove menu`);
  assert.equal(wsSwitchCheck.legacyCoreCalls, 0, `${vp.name}: zero legacy core org-impact/diagnose/coupling calls across entire session`);
  assert.equal(pageErrors.length, 0, `${vp.name} pageErrors: ${pageErrors.join('; ')}`);

  console.log(`SCENARIOS (${vp.name}): ` + JSON.stringify({
    uninstalled_zero: `PASS(opt_btn=0,opt_box=0,impact=0,role_gap=1,menu=0,route=false,iframe=0,forbidden_net=0)`,
    standalone_analysis: 'PASS(mode=standalone,impact=ok)',
    coupled_providers: 'PASS(mode=coupled,diagnosis=ok)',
    live_disable_late_reply: `PASS(iframe=${disabledCheck.iframeCount},reg=${disabledCheck.pluginRegistered},menu=${disabledCheck.menuRegCount})`,
    live_revoke_late_reply: `PASS(iframe=${revokedCheck.iframeCount},reg=${revokedCheck.pluginRegistered},menu=${revokedCheck.menuRegCount})`,
    reapprove_no_dup: `PASS(iframe=${reapproveCheck.iframeCount},menu=${reapproveCheck.menuRegCount})`,
    live_uninstall_late_reply: `PASS(iframe=${removedCheck.iframeCount},reg=${removedCheck.pluginRegistered},menu=${removedCheck.menuRegCount})`,
    reinstall_no_dup: `PASS(iframe=${reinstallCheck.iframeCount},menu=${reinstallCheck.menuRegCount})`,
    workspace_switch_cleanup: `PASS(iframe=${wsSwitchCheck.iframeCount},reg=${wsSwitchCheck.pluginRegistered},menu=${wsSwitchCheck.menuRegCount},legacy_net=${wsSwitchCheck.legacyCoreCalls})`,
    overflow_px: Math.max(uninstalledCheck.overflow, coupledOverflow),
    page_errors: 0,
  }));
  await ctx.close();
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir, {
    '/api/packages/ext-org-analysis/frame.html': (_req, res) => {
      res.writeHead(200, {
        'Content-Type': 'text/html; charset=utf-8',
        'Content-Security-Policy': "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'",
      });
      res.end(ANALYSIS_FRAME_HTML);
    },
  });
  const browser = await chromium.launch({ headless: true });
  try {
    const mockPath = path.join(rootDir, 'demo-mock.js');
    const mockSrc = fs.existsSync(mockPath) ? fs.readFileSync(mockPath, 'utf8') : '';
    for (const vp of VIEWPORTS) {
      await runViewport(browser, url, basePath, mockSrc, vp);
      console.log(`PASS org-analysis-isolation (${vp.name})`);
    }
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
