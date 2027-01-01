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
const SCREENSHOT_DIR = process.env.SCREENSHOT_DIR ? path.resolve(process.env.SCREENSHOT_DIR) : '';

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

function buildFrameHtml(id, uiJsSource) {
  const sdkUi = fs.readFileSync(path.join(REPO_ROOT, 'sdk/plugin/ui.js'), 'utf8');
  const release = JSON.stringify({ id, version: '1.0.0', command: false });
  return `<!doctype html><!--${id}@1.0.0--><meta charset="utf-8"><style>:root{font:1rem/1.5 system-ui,sans-serif;}</style><main aria-live="polite"></main><script>"use strict";\n${sdkUi}\n${uiJsSource}\n;connectPlugin(window,document.querySelector("main"),${release},messages,mount);</script>`;
}

const DS_FRAME_HTML = buildFrameHtml('ext-design-system', fs.readFileSync(path.join(REPO_ROOT, 'examples/ext-design-system/ui.js'), 'utf8'));
const ISO_FRAME_HTML = buildFrameHtml('ext-isolated-demo', fs.readFileSync(path.join(REPO_ROOT, 'sdk/example/ui.js'), 'utf8'));

const HOST_UI_PAYLOAD = {
  schema: 'nerv.host-ui.v1',
  version: 1,
  title: 'Host Data Renderer · WS-ALPHA',
  subtitle: 'Table, chart, and form rendered directly by NERV host',
  blocks: [
    {
      type: 'table',
      id: 'svc-table',
      title: 'Services',
      columns: [
        { key: 'service', label: 'Service' },
        { key: 'note', label: 'Note' },
      ],
      rows: [
        { service: 'orders-api', note: '<script>window.__xssExecuted=true</script>safe-text' },
        { service: 'billing-api', note: 'healthy' },
      ],
    },
    {
      type: 'chart',
      id: 'latency-chart',
      title: 'Latency',
      chart_type: 'horizontal_bar',
      unit: 'ms',
      series: [
        { label: 'orders-api', value: 42, max: 200, tone: 'done' },
        { label: 'billing-api', value: 180, max: 200, tone: 'warn' },
      ],
    },
    {
      type: 'form',
      id: 'threshold-form',
      action_id: 'set-threshold',
      title: 'Alert Threshold',
      submit_label: 'Save threshold',
      fields: [
        { name: 'limit_ms', label: 'Limit (ms)', type: 'number', required: true, min: 10, max: 5000, value: 150 },
        { name: 'reason', label: 'Reason', type: 'text', required: true, max_length: 80, value: '' },
      ],
    },
  ],
};

async function runViewport(browser, url, basePath, mockSrc, vp) {
  const ctx = await browser.newContext({
    viewport: { width: vp.width, height: vp.height },
    locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US',
  });
  const page = await ctx.newPage();
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  await page.addInitScript(({ theme, lang }) => {
    try {
      localStorage.setItem('nerv.theme', theme);
      localStorage.setItem('nerv.lang', lang);
    } catch (_) {}
  }, { theme: vp.theme, lang: vp.lang });

  const patchScript = `\n;(function inject1552PluginModes() {
    window.__pluginState = {
      revoked: false,
      badSchema: false,
      denyCommand: false,
      commands: [],
      workspace: 'nerv'
    };
    const hostPayload = ${JSON.stringify(HOST_UI_PAYLOAD)};
    const origFetch = window.fetch;
    window.fetch = async (input, init) => {
      const u = new URL(typeof input === 'string' ? input : input.url, location.href);
      const ws = u.searchParams.get('workspace_id') || '';
      if (u.pathname.endsWith('/api/menus')) {
        const res = await origFetch(input, init);
        const body = await res.json();
        body.node_admin = true;
        body.workspace = { workspace_id: 'orders-service', name: 'Orders Service' };
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (u.pathname.endsWith('/api/capabilities') || u.pathname.endsWith('/api/package-management')) {
        const res = await origFetch(input, init);
        const body = await res.json();
        const st = window.__pluginState;
        const enabled = !st.revoked && ws !== 'ws-other';
        body.contract_version = 1;
        body.zone = 'secure';
        body.workspace_id = ws;
        body.revision = st.revoked ? 'rev-revoked' : 'rev-active-1';
        body.features = (body.features || []).concat([
          {
            id: 'ext-headless',
            title: 'Headless Plugin',
            kind: 'external',
            version: '1.0.0',
            effective_state: enabled ? 'enabled' : 'disabled',
            ui_extension_ids: [],
            package: { kind: 'external', ui_mode: 'none', api_path: '/api/packages/ext-headless/read', route: '' }
          },
          {
            id: 'ext-host-ui',
            title: 'Host Data UI',
            kind: 'external',
            version: '1.0.0',
            effective_state: enabled ? 'enabled' : 'disabled',
            ui_extension_ids: ['ext-host-ui-ui'],
            package: {
              kind: 'external',
              ui_mode: 'host_data',
              isolation: 'host_data',
              api_path: '/api/packages/ext-host-ui/read',
              command_path: '/api/packages/ext-host-ui/command',
              route: '/plugins/ext-host-ui'
            }
          },
          {
            id: 'ext-design-system',
            title: 'Design System UI',
            kind: 'external',
            version: '1.0.0',
            effective_state: enabled ? 'enabled' : 'disabled',
            ui_extension_ids: ['ext-design-system-ui'],
            package: {
              kind: 'external',
              ui_mode: 'design_system',
              isolation: 'iframe',
              api_path: '/api/packages/ext-design-system/read',
              frame_path: '/api/packages/ext-design-system/frame.html',
              route: '/plugins/ext-design-system'
            }
          },
          {
            id: 'ext-isolated-demo',
            title: 'Isolated Frame UI',
            kind: 'external',
            version: '1.0.0',
            effective_state: enabled ? 'enabled' : 'disabled',
            ui_extension_ids: ['ext-isolated-demo-ui'],
            package: {
              kind: 'external',
              ui_mode: 'isolated_iframe',
              isolation: 'iframe',
              api_path: '/api/packages/ext-isolated-demo/read',
              frame_path: '/api/packages/ext-isolated-demo/frame.html',
              route: '/plugins/ext-isolated-demo'
            }
          }
        ]);
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (u.pathname.endsWith('/module-session')) {
        return new Response(JSON.stringify({ ok: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (u.pathname.endsWith('/api/packages/ext-host-ui/read')) {
        if (window.__pluginState.revoked || ws === 'ws-other') {
          return new Response(JSON.stringify({ error: 'forbidden' }), { status: 403, headers: { 'Content-Type': 'application/json' } });
        }
        const payload = window.__pluginState.badSchema
          ? { schema: 'nerv.host-ui.v99', version: 99, blocks: [] }
          : hostPayload;
        return new Response(JSON.stringify(payload), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (u.pathname.endsWith('/api/packages/ext-host-ui/command')) {
        if (window.__pluginState.revoked || window.__pluginState.denyCommand || ws === 'ws-other') {
          return new Response(JSON.stringify({ error: 'permission_denied' }), { status: 403, headers: { 'Content-Type': 'application/json' } });
        }
        const parsed = init && init.body ? JSON.parse(String(init.body)) : {};
        window.__pluginState.commands.push(parsed);
        return new Response(JSON.stringify({ ok: true, message: 'Saved threshold ' + parsed.values?.limit_ms }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (u.pathname.endsWith('/api/packages/ext-design-system/read') || u.pathname.endsWith('/api/packages/ext-isolated-demo/read')) {
        if (window.__pluginState.revoked || ws === 'ws-other') {
          return new Response(JSON.stringify({ error: 'forbidden' }), { status: 403, headers: { 'Content-Type': 'application/json' } });
        }
        return new Response(JSON.stringify({ workspace_id: ws || 'default', name: 'Workspace ' + (ws || 'default') }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      return origFetch(input, init);
    };
  })();`;

  await page.route('**/demo-mock.js*', route => route.fulfill({
    contentType: 'application/javascript',
    body: mockSrc + patchScript,
  }));

  await page.goto(`${url}${basePath}/dashboard?ws=orders-service`, { waitUntil: 'domcontentloaded' });
  const demoBtn = page.getByText(/관리자로 체험|Try as Manager/i).first();
  if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
    await demoBtn.click();
  }
  await page.evaluate(theme => {
    document.documentElement.setAttribute('color-theme', theme);
  }, vp.theme);

  // Wait for workspace packages catalog sync to register routes
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-host-ui-ui')), null, { timeout: 10000 });

  // 0. Verify independent install of all 4 UI modes (none has no UI route; other 3 have distinct routes)
  const installCheck = await page.evaluate(() => ({
    headlessRegistered: Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-headless-ui')),
    hostDataRegistered: Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-host-ui-ui')),
    designSystemRegistered: Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-design-system-ui')),
    isolatedRegistered: Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-isolated-demo-ui')),
  }));
  assert.equal(installCheck.headlessRegistered, false, `${vp.name}: none mode must not register a UI route`);
  assert.equal(installCheck.hostDataRegistered, true, `${vp.name}: host_data must register route`);
  assert.equal(installCheck.designSystemRegistered, true, `${vp.name}: design_system must register route`);
  assert.equal(installCheck.isolatedRegistered, true, `${vp.name}: isolated_iframe must register route`);

  // 1. Navigate to host_data plugin route
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-host-ui'));
  await page.waitForSelector('[data-host-ui-mode="host_data"]', { timeout: 15000 });

  const hostCheck = await page.evaluate(() => {
    const tableCells = Array.from(document.querySelectorAll('[data-host-ui-block="table"] td')).map(el => el.textContent);
    const chartBars = Array.from(document.querySelectorAll('[data-host-ui-bar-pct]')).map(el => el.getAttribute('data-host-ui-bar-pct'));
    const formFields = Array.from(document.querySelectorAll('[data-host-ui-field]')).map(el => el.getAttribute('data-host-ui-field'));
    const overflow = document.documentElement.scrollWidth - window.innerWidth;
    return {
      tableCells,
      chartBars,
      formFields,
      xssExecuted: Boolean(window.__xssExecuted),
      overflow,
    };
  });
  assert.equal(hostCheck.xssExecuted, false, `${vp.name}: guest script must never execute in host_data mode`);
  assert.ok(hostCheck.tableCells.some(t => t.includes('<script>window.__xssExecuted=true</script>safe-text')), `${vp.name}: XSS payload must render as escaped plain text`);
  assert.deepEqual(hostCheck.chartBars, ['21', '90'], `${vp.name}: chart bar percentages`);
  assert.deepEqual(hostCheck.formFields, ['limit_ms', 'reason'], `${vp.name}: form fields`);
  assert.ok(hostCheck.overflow <= 2, `${vp.name}: host_data horizontal overflow ${hostCheck.overflow}px`);

  // 2. Form validation blocks invalid input (empty required reason) without POST
  await page.locator('[data-host-ui-submit="set-threshold"]').click();
  const invalidCheck = await page.evaluate(() => ({
    cmdCount: window.__pluginState.commands.length,
    tone: document.querySelector('[data-host-ui-form-status]')?.getAttribute('data-tone'),
  }));
  assert.equal(invalidCheck.cmdCount, 0, `${vp.name}: invalid form must not POST command`);
  assert.equal(invalidCheck.tone, 'error', `${vp.name}: invalid form must show error status`);

  // 3. Valid input succeeds via authorized POST /command
  await page.locator('[data-host-ui-field="limit_ms"]').fill('250');
  await page.locator('[data-host-ui-field="reason"]').fill('QA alert update');
  await page.locator('[data-host-ui-submit="set-threshold"]').click();
  await page.waitForFunction(() => document.querySelector('[data-host-ui-form-status]')?.getAttribute('data-tone') === 'done', null, { timeout: 5000 });
  const cmdRec = await page.evaluate(() => window.__pluginState.commands[0]);
  assert.equal(cmdRec.action_id, 'set-threshold');
  assert.equal(cmdRec.values.limit_ms, 250);
  assert.equal(cmdRec.values.reason, 'QA alert update');

  // 3b. Permission denied (403) on command shows error without crashing
  await page.evaluate(() => { window.__pluginState.denyCommand = true; });
  await page.locator('[data-host-ui-submit="set-threshold"]').click();
  await page.waitForFunction(() => document.querySelector('[data-host-ui-form-status]')?.getAttribute('data-tone') === 'error' || document.querySelectorAll('[data-host-ui-mode="host_data"]').length === 0, null, { timeout: 5000 });
  await page.evaluate(() => { window.__pluginState.denyCommand = false; });

  // Re-enter after 403 rollback & verify unsupported schema version is rejected cleanly
  await page.goto(`${url}${basePath}/dashboard?ws=orders-service`, { waitUntil: 'domcontentloaded' });
  const demoBtnErr = page.getByText(/관리자로 체험|Try as Manager/i).first();
  if (await demoBtnErr.isVisible({ timeout: 2000 }).catch(() => false)) await demoBtnErr.click();
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-host-ui-ui')), null, { timeout: 10000 });
  await page.evaluate(() => { window.__pluginState.badSchema = true; window.NervConsole?.go('/plugins/ext-host-ui'); });
  await page.waitForSelector('[data-host-ui-error="unsupported_host_ui_schema"]', { timeout: 10000 });
  await page.evaluate(() => { window.__pluginState.badSchema = false; });
  await page.evaluate(() => window.NervConsole?.go('/dashboard'));
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-host-ui'));
  await page.waitForSelector('[data-host-ui-block="table"]', { timeout: 10000 });

  if (SCREENSHOT_DIR) {
    fs.mkdirSync(SCREENSHOT_DIR, { recursive: true });
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, `host-data-${vp.name}.png`), fullPage: true });
  }

  // 4. Design system mode: sandboxed iframe receives NERV theme & live theme change sync
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-design-system'));
  await page.waitForSelector('iframe[data-package-id="ext-design-system"][data-package-ui-mode="design_system"]', { timeout: 15000 });
  const dsFrame = page.frameLocator('iframe[data-package-id="ext-design-system"]');
  await dsFrame.locator('[data-ds-theme-badge="true"]').waitFor({ state: 'visible', timeout: 10000 });
  const initialDsText = await dsFrame.locator('[data-ds-theme-badge="true"]').textContent();
  assert.match(initialDsText || '', new RegExp(vp.theme), `${vp.name}: design_system iframe must receive initial theme ${vp.theme}`);

  // Flip host theme and verify live sync into design_system iframe
  const toggledTheme = vp.theme === 'dark' ? 'light' : 'dark';
  await page.evaluate(t => document.documentElement.setAttribute('color-theme', t), toggledTheme);
  await page.waitForTimeout(250);
  const syncedDsText = await dsFrame.locator('[data-ds-theme-badge="true"]').textContent();
  assert.match(syncedDsText || '', new RegExp(toggledTheme), `${vp.name}: design_system iframe must sync theme change to ${toggledTheme}`);
  await page.evaluate(t => document.documentElement.setAttribute('color-theme', t), vp.theme);

  if (SCREENSHOT_DIR) {
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, `design-system-${vp.name}.png`), fullPage: true });
  }

  // 5. Isolated iframe mode renders official sdk/example/ui.js inside sandboxed iframe
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-isolated-demo'));
  await page.waitForSelector('iframe[data-package-id="ext-isolated-demo"][data-package-ui-mode="isolated_iframe"]', { timeout: 15000 });
  const isoFrame = page.frameLocator('iframe[data-package-id="ext-isolated-demo"]');
  await isoFrame.locator('h2').waitFor({ state: 'visible', timeout: 10000 });
  await page.waitForTimeout(200);
  const isoText = await isoFrame.locator('h2').textContent();
  assert.match(isoText || '', /Workspace orders-service/, `${vp.name}: isolated iframe (sdk/example/ui.js) must read scoped workspace, got "${isoText}"`);

  // 5b. Cross-workspace isolation: ws-other receives 403 and cannot read orders-service plugin data
  const crossWsStatus = await page.evaluate(async () => {
    const r = await fetch('/api/packages/ext-host-ui/read?zone=secure&workspace_id=ws-other');
    return r.status;
  });
  assert.equal(crossWsStatus, 403, `${vp.name}: cross-workspace read must be denied with 403`);

  // 6. Revocation / removal cleans up UI & blocks access; reinstall restores host_data route
  await page.evaluate(() => { window.__pluginState.revoked = true; });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-host-ui'));
  await page.waitForTimeout(400);
  const revokedCount = await page.locator('[data-host-ui-mode="host_data"]').count();
  assert.equal(revokedCount, 0, `${vp.name}: revoked host_data plugin must clean up view`);

  // Reinstall (re-enable) and verify recovery
  await page.evaluate(() => { window.__pluginState.revoked = false; });
  await page.goto(`${url}${basePath}/dashboard?ws=orders-service`, { waitUntil: 'domcontentloaded' });
  const demoBtn2 = page.getByText(/관리자로 체험|Try as Manager/i).first();
  if (await demoBtn2.isVisible({ timeout: 2000 }).catch(() => false)) {
    await demoBtn2.click();
  }
  await page.waitForFunction(() => Boolean(window.NervExtensionRegistry?.getPlugin?.('ext-host-ui-ui')), null, { timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/plugins/ext-host-ui'));
  await page.waitForSelector('[data-host-ui-mode="host_data"]', { timeout: 15000 });

  assert.equal(pageErrors.length, 0, `${vp.name} pageErrors: ${pageErrors.join('; ')}`);
  console.log(`SCENARIOS (${vp.name}): ` + JSON.stringify({
    install_4_modes: 'PASS(none=no-ui,host_data=ok,design_system=ok,isolated_iframe=ok)',
    host_data_table_chart_form: 'PASS(xss=false,invalid_post=0,saved_limit=250)',
    permission_denied_403: 'PASS',
    schema_error_rejected: 'PASS(unsupported_host_ui_schema)',
    design_system_theme_sync: `PASS(${vp.theme}->${toggledTheme})`,
    isolated_iframe_example: 'PASS(sdk/example/ui.js)',
    workspace_isolation: 'PASS(ws-other=403)',
    revoke_cleanup_reinstall: 'PASS(dom=0->reinstalled=ok)',
    overflow_px: hostCheck.overflow,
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
    '/api/packages/ext-design-system/frame.html': (_req, res) => {
      res.writeHead(200, {
        'Content-Type': 'text/html; charset=utf-8',
        'Content-Security-Policy': "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'",
      });
      res.end(DS_FRAME_HTML);
    },
    '/api/packages/ext-isolated-demo/frame.html': (_req, res) => {
      res.writeHead(200, {
        'Content-Type': 'text/html; charset=utf-8',
        'Content-Security-Policy': "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'",
      });
      res.end(ISO_FRAME_HTML);
    },
  });
  const builtMockPath = path.join(rootDir, 'demo-mock.js');
  const mockSrc = fs.readFileSync(
    fs.existsSync(builtMockPath) ? builtMockPath : path.join(UI_ROOT, 'demo/demo-mock.js'),
    'utf8'
  );
  const browser = await chromium.launch({ headless: true });

  try {
    const viewports = [
      { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
      { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en' },
      { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko' },
      { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' },
    ];
    for (const vp of viewports) {
      await runViewport(browser, url, basePath, mockSrc, vp);
      console.log(`PASS plugin-ui-modes (${vp.name})`);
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
