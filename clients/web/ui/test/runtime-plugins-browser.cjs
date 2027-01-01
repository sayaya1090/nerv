'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const DEMO_DIR = path.resolve(__dirname, '../build/demo');
const FALLBACK_DEMO_DIR = path.resolve(__dirname, '../demo/dist');
const BUILD_DIR = path.resolve(__dirname, '../build/console');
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

function startStaticServer(rootDir) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const cleanUrl = (req.url || '/').split('?')[0].replace(/^\/nerv-demo(?=\/|$)/, '') || '/';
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
      const { port } = server.address();
      resolve({ server, url: `http://127.0.0.1:${port}` });
    });
  });
}

const PLUGIN_PAYLOAD_PATCH = {
  runtime_plugins: {
    opencode: {
      available: true,
      version: '1.2.0',
      features: ['resume', 'streaming'],
      models: ['opencode-pro', 'opencode-mini'],
    },
    codex: {
      available: false,
      version: '1.1.0',
      features: ['resume'],
      status: 'error',
      error: 'codex CLI binary not found in PATH',
    },
    magi: {
      available: false,
      version: '',
      features: [],
      status: 'revoked',
    },
  },
  extra_seats: [
    {
      seat_id: 'orders-api',
      display_name: 'OpenCode Builder',
      archetype_id: 'backend',
      zone: 'secure',
      delegate: 'opencode',
      model: 'opencode-pro',
      repo_id: 'nerv',
      responsibility: 'OpenCode runtime verification',
      allowed_namespaces: ['services/**'],
    },
    {
      seat_id: 'payments-api',
      display_name: 'Codex Reviewer',
      archetype_id: 'backend',
      zone: 'secure',
      delegate: 'codex',
      model: 'o3-mini',
      repo_id: 'nerv',
      responsibility: 'Codex degraded state preservation',
      allowed_namespaces: ['services/**'],
    },
    {
      seat_id: 'platform-architect',
      display_name: 'Magi Planner',
      archetype_id: 'backend',
      zone: 'secure',
      delegate: 'magi',
      model: 'claudecode/opus',
      repo_id: 'nerv',
      responsibility: 'Magi revoked state preservation',
      allowed_namespaces: ['docs/**'],
    },
  ],
  judges: [
    {
      zone: 'secure',
      delegate: 'codex',
      model: 'o3-mini',
      issue_features: ['runtime', 'recovery'],
    },
  ],
};

async function runScenario(browser, url, basePath, mockSrc, vp, legacyMode) {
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

  const patchScript = `\n;(function inject1495RuntimePlugins() {
    const patch = ${JSON.stringify(PLUGIN_PAYLOAD_PATCH)};
    const legacy = ${JSON.stringify(Boolean(legacyMode))};
    const origFetch = window.fetch;
    window.fetch = async (input, init) => {
      const res = await origFetch(input, init);
      const u = new URL(typeof input === 'string' ? input : input.url, location.href);
      const isSeatsList = u.pathname.endsWith('/api/seats');
      const isSeatDetail = new RegExp('/api/seats/[^/]+$').test(u.pathname);
      if ((isSeatsList || isSeatDetail) && (!init || !init.method || init.method === 'GET')) {
        const body = await res.json();
        if (legacy) {
          delete body.runtime_plugins;
        } else {
          body.runtime_plugins = patch.runtime_plugins;
          body.can_manage_seats = true;
          body.can_manage_node = true;
          body.seats = patch.extra_seats;
          if (isSeatDetail) {
            const targetId = decodeURIComponent(u.pathname.split('/').pop() || '');
            const matched = patch.extra_seats.find(s => s.seat_id === targetId);
            if (matched) body.seat = Object.assign({}, body.seat || {}, matched);
          }
          body.judges = patch.judges;
          body.native_routes = [
            { template: 'backend', zone: 'secure', delegate: 'opencode', capabilities: [] },
            { template: 'backend', zone: 'secure', delegate: 'codex', capabilities: [] },
          ];
          body.templates = [
            { id: 'backend', label_ko: '백엔드', label_en: 'Backend', default_zone: 'secure', default_namespace: 'services/**' },
          ];
        }
        return new Response(JSON.stringify(body), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      return res;
    };
  })();`;

  await page.route('**/demo-mock.js*', route => route.fulfill({
    contentType: 'application/javascript',
    body: mockSrc + patchScript,
  }));

  await page.goto(`${url}${basePath}/companions`, { waitUntil: 'domcontentloaded' });
  const demoBtn = page.getByText(/관리자로 체험|Try as Manager/i).first();
  if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
    await demoBtn.click();
    await page.waitForTimeout(500);
    if (!page.url().includes('/companions')) {
      await page.goto(`${url}${basePath}/companions`, { waitUntil: 'domcontentloaded' });
    }
  }
  await page.evaluate(theme => {
    document.documentElement.setAttribute('color-theme', theme);
  }, vp.theme);

  if (legacyMode) {
    await page.waitForSelector('[data-seat-card]', { timeout: 15000 });
    const panelCount = await page.locator('[data-runtime-plugins-panel]').count();
    assert.equal(panelCount, 0, `${vp.name} legacy: runtime plugins panel must be hidden when runtime_plugins is absent`);
    assert.equal(pageErrors.length, 0, `${vp.name} legacy pageErrors: ${pageErrors.join('; ')}`);
    await ctx.close();
    return;
  }

  await page.waitForSelector('[data-runtime-plugins-panel="true"]', { timeout: 15000 });

  const state = await page.evaluate(() => {
    const panel = document.querySelector('[data-runtime-plugins-panel="true"]');
    const rows = Array.from(document.querySelectorAll('[data-runtime-plugin]')).map(el => ({
      name: el.getAttribute('data-runtime-plugin'),
      installed: el.getAttribute('data-runtime-installed'),
      available: el.getAttribute('data-runtime-available'),
      status: el.getAttribute('data-runtime-status'),
      installBadge: el.querySelector('[data-runtime-install-badge]')?.textContent?.trim() || '',
      availBadge: el.querySelector('[data-runtime-avail-badge]')?.textContent?.trim() || '',
      version: el.querySelector('[data-runtime-version]')?.textContent?.trim() || '',
      features: el.querySelector('[data-runtime-features]')?.textContent?.trim() || '',
      models: el.querySelector('[data-runtime-models]')?.textContent?.trim() || '',
      reason: el.querySelector('[data-runtime-reason]')?.textContent?.trim() || '',
    }));
    const overflow = document.documentElement.scrollWidth - window.innerWidth;
    const codexWarning = document.querySelector('[data-seat-card="payments-api"] [data-seat-runtime-warning="codex"]');
    const magiWarning = document.querySelector('[data-seat-card="platform-architect"] [data-seat-runtime-warning="magi"]');
    const opencodeWarning = document.querySelector('[data-seat-card="orders-api"] [data-seat-runtime-warning]');
    return {
      panelVisible: Boolean(panel && panel.getBoundingClientRect().height > 40),
      rows,
      overflow,
      codexWarning: Boolean(codexWarning),
      magiWarning: Boolean(magiWarning),
      opencodeWarning: Boolean(opencodeWarning),
    };
  });

  assert.equal(state.panelVisible, true, `${vp.name}: runtime plugins panel must be visible`);
  assert.ok(state.overflow <= 2, `${vp.name}: horizontal overflow ${state.overflow}px > 2px`);
  assert.equal(state.rows.length, 3, `${vp.name}: expected 3 runtime plugin rows`);
  assert.deepEqual(state.rows.map(r => r.name), ['opencode', 'codex', 'magi']);

  const [openRow, codexRow, magiRow] = state.rows;
  assert.equal(openRow.installed, 'true');
  assert.equal(openRow.available, 'true');
  assert.equal(openRow.version, '1.2.0');
  assert.match(openRow.features, /resume/);
  assert.match(openRow.models, /opencode-pro/);
  assert.equal(openRow.reason, '');

  assert.equal(codexRow.installed, 'true');
  assert.equal(codexRow.available, 'false');
  assert.equal(codexRow.status, 'error');
  assert.equal(codexRow.version, '1.1.0');
  assert.match(codexRow.reason, /codex CLI binary not found/);

  assert.equal(magiRow.installed, 'false');
  assert.equal(magiRow.available, 'false');
  assert.equal(magiRow.status, 'revoked');
  assert.equal(magiRow.version, '-');
  assert.ok(magiRow.reason.length > 5, `${vp.name}: revoked magi must show block reason`);

  assert.equal(state.codexWarning, true, `${vp.name}: codex degraded seat card must show warning`);
  assert.equal(state.magiWarning, true, `${vp.name}: magi revoked seat card must show warning`);
  assert.equal(state.opencodeWarning, false, `${vp.name}: opencode ready seat card must not show warning`);

  // Verify judge panel preserves degraded codex selection and shows inline runtime status
  await page.locator('details.judge-agent-panel summary').click();
  const judgeCheck = await page.evaluate(() => {
    const delSel = document.getElementById('judge-delegate');
    const status = document.getElementById('judge-runtime-plugin-status');
    return {
      delegateVal: delSel ? delSel.value : '',
      statusHidden: status ? status.hasAttribute('hidden') : true,
      statusAttr: status ? status.getAttribute('data-runtime-status') : '',
      reason: status?.querySelector('[data-runtime-inline-reason]')?.textContent?.trim() || '',
    };
  });
  assert.equal(judgeCheck.delegateVal, 'codex', `${vp.name}: judge degraded delegate must be preserved`);
  assert.equal(judgeCheck.statusHidden, false, `${vp.name}: judge inline runtime status must be visible`);
  assert.equal(judgeCheck.statusAttr, 'error');
  assert.match(judgeCheck.reason, /codex CLI binary not found/);

  if (SCREENSHOT_DIR) {
    fs.mkdirSync(SCREENSHOT_DIR, { recursive: true });
    await page.screenshot({ path: path.join(SCREENSHOT_DIR, `${vp.name}.png`), fullPage: true });
  }

  // Verify existing degraded/revoked seat settings are preserved in detail edit form + inline status shown
  const magiEditBtn = page.locator('[data-seat-card="platform-architect"] .edit-seat-btn');
  await magiEditBtn.click();
  await page.waitForSelector('details.seat-switch-box[data-seat-editor="platform-architect"]', { timeout: 15000 });
  const editCheck = await page.evaluate(() => {
    const box = document.querySelector('details.seat-switch-box[data-seat-editor="platform-architect"]');
    const delSel = box?.querySelector('md-outlined-select.seat-switch-delegate');
    const status = box?.querySelector('[data-seat-runtime-plugin-status="platform-architect"]');
    const selects = Array.from(box?.querySelectorAll('md-outlined-select') || []).map(el => el.value || '');
    const customInput = box?.querySelector('md-outlined-text-field[placeholder]');
    return {
      delegateVal: delSel ? delSel.value : '',
      selectValues: selects,
      customVal: customInput ? customInput.value : '',
      statusHidden: status ? status.hasAttribute('hidden') : true,
      statusAttr: status ? status.getAttribute('data-runtime-status') : '',
    };
  });
  assert.equal(editCheck.delegateVal, 'magi', `${vp.name}: revoked seat delegate must be preserved in editor`);
  const preservedModel = editCheck.customVal === 'claudecode/opus' || (editCheck.selectValues.includes('claudecode') && editCheck.selectValues.includes('opus'));
  assert.equal(preservedModel, true, `${vp.name}: revoked seat model must be preserved in editor (got custom="${editCheck.customVal}", selects=${JSON.stringify(editCheck.selectValues)})`);
  assert.equal(editCheck.statusHidden, false, `${vp.name}: inline runtime status must be visible in seat editor`);
  assert.equal(editCheck.statusAttr, 'revoked');

  assert.equal(pageErrors.length, 0, `${vp.name} pageErrors: ${pageErrors.join('; ')}`);
  await ctx.close();
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const builtMockPath = path.join(rootDir, 'demo-mock.js');
  const mockSrc = fs.readFileSync(
    fs.existsSync(builtMockPath) ? builtMockPath : path.resolve(__dirname, '../demo/demo-mock.js'),
    'utf8'
  );

  try {
    const viewports = [
      { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
      { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en' },
      { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko' },
      { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' },
    ];
    for (const vp of viewports) {
      await runScenario(browser, url, basePath, mockSrc, vp, false);
      console.log(`PASS ${vp.name}`);
    }
    await runScenario(browser, url, basePath, mockSrc, viewports[0], true);
    console.log('PASS desktop-dark-ko legacy-fallback');
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
