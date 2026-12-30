const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const os = require('node:os');
const { spawn } = require('node:child_process');

const repoRoot = path.resolve(__dirname, '../../../..');
const webappDir = path.join(repoRoot, 'clients/web/ui/shell-ui/src/main/webapp');
const vendorFaDir = path.join(webappDir, 'vendor/fontawesome');
const registryFile = path.join(webappDir, 'js/00-0-icon-registry.js');
const spriteFile = path.join(webappDir, 'nerv-icon-sprite.svg');
const indexHtmlFile = path.join(webappDir, 'index.html');
const coreApiCacheFile = path.join(webappDir, 'js/00-core-api-cache.js');
const dockRenderFile = path.join(webappDir, 'js/48-agent-dock-render.js');
const iconsJavaFile = path.join(repoRoot, 'clients/web/ui/ui-components/src/main/java/dev/sayaya/nerv/components/Icons.java');

const CHROME_CANDIDATES = [
  process.env.CHROME_BIN,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
].filter(Boolean);

function findChrome() {
  for (const bin of CHROME_CANDIDATES) {
    if (fs.existsSync(bin)) return bin;
  }
  return null;
}

function collectVendorSvgs() {
  const dirs = [
    ['regular', 'sharp-regular'],
    ['solid', 'sharp-solid'],
    ['brands', 'brands'],
  ];
  const entries = [];
  for (const [style, dirName] of dirs) {
    const dir = path.join(vendorFaDir, dirName);
    const files = fs.readdirSync(dir).filter((f) => f.endsWith('.svg')).sort();
    for (const f of files) {
      const name = f.replace(/\.svg$/, '');
      const raw = fs.readFileSync(path.join(dir, f), 'utf8');
      const vbMatch = raw.match(/viewBox="([^"]+)"/);
      const pathMatch = raw.match(/<path[^>]*d="([^"]+)"/);
      assert.ok(vbMatch, `viewBox missing in ${dirName}/${f}`);
      assert.ok(pathMatch, `<path d="..."> missing in ${dirName}/${f}`);
      entries.push({ style, name, viewBox: vbMatch[1], d: pathMatch[1] });
    }
  }
  return entries;
}

test('single-source-of-truth: all 60 vendored Font Awesome Sharp SVGs exist in registry and sprite', () => {
  const vendor = collectVendorSvgs();
  assert.equal(vendor.length, 60, `expected 60 vendored FA Sharp SVGs, got ${vendor.length}`);

  const sprite = fs.readFileSync(spriteFile, 'utf8');
  const registrySrc = fs.readFileSync(registryFile, 'utf8');

  // Execute registry in an isolated window shim
  const sandboxWindow = {};
  const fn = new Function('window', registrySrc);
  fn(sandboxWindow);
  const reg = sandboxWindow.__nervIcons;
  assert.ok(reg, 'window.__nervIcons should be initialized');
  assert.equal(reg.count, 60);
  assert.equal(reg.version, '7.3.1-sharp');

  for (const item of vendor) {
    const symbolId = `fa-${item.style}-${item.name}`;
    assert.ok(
      sprite.includes(`id="${symbolId}"`),
      `sprite should contain <symbol id="${symbolId}">`
    );
    const entry = reg.get(item.name, item.style);
    assert.ok(entry, `registry should resolve ${item.style}:${item.name}`);
    assert.equal(entry.viewBox, item.viewBox, `viewBox mismatch for ${item.style}:${item.name}`);
    assert.equal(entry.path, item.d, `path d mismatch for ${item.style}:${item.name}`);
  }

  // Pair resolution for Regular + Solid contrast icons
  const checkPair = reg.pair('circle-check');
  assert.ok(Array.isArray(checkPair) && checkPair.length === 3, 'pair("circle-check") should return [vb, regular, solid]');
  assert.notEqual(checkPair[1], checkPair[2], 'regular and solid paths should differ for circle-check');

  // Semantic maps
  assert.equal(reg.STATUS_MAP.done, 'circle-check');
  assert.equal(reg.STATUS_MAP.passed, 'shield-check');
  assert.equal(reg.STATUS_MAP.failed, 'triangle-exclamation');
  assert.equal(reg.DOMAIN_MAP.cases, 'folder-open');
  assert.equal(reg.DOMAIN_MAP.releases, 'rocket');
  for (const brand of ['github', 'gitlab', 'jira', 'slack']) {
    assert.equal(reg.has(brand, 'brands'), true, `brand ${brand} should exist`);
  }
});

test('shell-ui & GWT eliminate duplicated FA paths and legacy Unicode glyphs', () => {
  const coreApi = fs.readFileSync(coreApiCacheFile, 'utf8');
  assert.ok(coreApi.includes('_faPair('), '00-core-api-cache.js should use _faPair backed by window.__nervIcons');
  assert.ok(coreApi.includes('_faOne('), '00-core-api-cache.js should use _faOne backed by window.__nervIcons');

  const indexHtml = fs.readFileSync(indexHtmlFile, 'utf8');
  const helpBtnMatch = indexHtml.match(/<md-icon-button[^>]*id="page-help-tour"[^>]*>([\s\S]*?)<\/md-icon-button>/);
  assert.ok(helpBtnMatch, '#page-help-tour md-icon-button should exist in index.html');
  assert.ok(helpBtnMatch[0].includes('aria-label='), '#page-help-tour should keep aria-label');
  assert.ok(helpBtnMatch[1].includes('data-fa-icon="regular:comment-question"'), '#page-help-tour should render Sharp comment-question SVG');
  assert.ok(helpBtnMatch[1].includes('aria-hidden="true"'), '#page-help-tour SVG should be aria-hidden');
  assert.ok(!helpBtnMatch[1].trim().startsWith('?'), '#page-help-tour should not render bare "?" text');

  const dockRender = fs.readFileSync(dockRenderFile, 'utf8');
  assert.ok(!dockRender.includes('"✓ "'), '48-agent-dock-render.js should not use raw Unicode "✓ "');
  assert.ok(!dockRender.includes('"↯ "'), '48-agent-dock-render.js should not use raw Unicode "↯ "');
  assert.ok(dockRender.includes('__nervIcons'), '48-agent-dock-render.js should use window.__nervIcons');

  const iconsJava = fs.readFileSync(iconsJavaFile, 'utf8');
  assert.ok(iconsJava.includes('forStatus(String status, boolean active)'), 'Icons.java should provide forStatus');
  assert.ok(iconsJava.includes('createFromRegistry(String name, String style)'), 'Icons.java should bridge to window.__nervIcons');
});

test('browser regression (desktop 1440px & mobile 390px, dark/light): icon registry, size tokens, help button, and a11y', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) {
    t.skip('Chrome binary not available in test environment');
    return;
  }

  const server = http.createServer((req, res) => {
    const cleanPath = decodeURIComponent((req.url || '/').split('?')[0]);
    if (cleanPath === '/__test-harness.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(`<!doctype html>
<html lang="ko">
<head>
  <meta charset="utf-8" />
  <link rel="stylesheet" href="/console.css" />
  <script src="/js/00-0-icon-registry.js"></script>
</head>
<body style="padding:16px;">
  <button id="page-help-tour" class="page-icon-btn" type="button" aria-label="이 화면 도움말 투어">
    <svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true" data-fa-icon="regular:comment-question"><path fill="currentColor" d="M96.3 402.9l10.7-26.2-17.8-22C63.1 322.4 48 282.7 48 240 48 136.8 138.2 48 256 48s208 88.8 208 192-90.2 192-208 192c-30.5 0-59.2-6-85.1-16.8l-16.8-7c-5.6 1.9-28.8 9.9-69.8 24l12-29.4zM0 512c34.9-12 85.7-29.5 152.5-52.4 31.6 13.1 66.7 20.4 103.5 20.4 141.4 0 256-107.5 256-240S397.4 0 256 0 0 107.5 0 240C0 294.4 19.3 344.6 51.8 384.8 32.7 431.8 15.4 474.2 0 512z"/></svg>
  </button>
  <div id="mount"></div>
  <script>
    const reg = window.__nervIcons;
    const mount = document.getElementById('mount');
    const add = (id, node) => {
      const span = document.createElement('span');
      span.id = id;
      if (node) span.appendChild(node);
      mount.appendChild(span);
    };
    add('sz-xs', reg.svg('circle-check', { style: 'solid', size: 'xs' }));
    add('sz-sm', reg.svg('circle-check', { style: 'solid', size: 'sm' }));
    add('sz-md', reg.svg('circle-check', { style: 'solid', size: 'md' }));
    add('sz-lg', reg.svg('circle-check', { style: 'solid', size: 'lg' }));
    add('st-reg', reg.forStatus('done', { active: false }));
    add('st-sol', reg.forStatus('done', { active: true }));
    add('br-gh', reg.forBrand('github', { size: 'sm' }));
    add('dom-rel', reg.forDomain('release', { size: 'sm' }));
    add('a11y-img', reg.svg('shield-check', { style: 'solid', size: 'sm', ariaLabel: '검증 완료' }));
  </script>
</body>
</html>`);
      return;
    }
    const rel = cleanPath.replace(/^\/+/, '');
    const filePath = path.join(webappDir, rel);
    if (filePath.startsWith(webappDir) && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      const ext = path.extname(filePath);
      const types = { '.css': 'text/css', '.js': 'application/javascript', '.svg': 'image/svg+xml', '.html': 'text/html' };
      res.writeHead(200, { 'Content-Type': types[ext] || 'application/octet-stream' });
      fs.createReadStream(filePath).pipe(res);
      return;
    }
    res.writeHead(404);
    res.end('Not found');
  });

  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-fa-test-'));
  const chrome = spawn(
    chromeBin,
    [
      '--headless=new',
      '--no-sandbox',
      '--disable-gpu',
      '--disable-crash-reporter',
      '--remote-debugging-port=0',
      '--remote-allow-origins=*',
      `--user-data-dir=${userDataDir}`,
      'about:blank',
    ],
    { stdio: ['ignore', 'pipe', 'pipe'] }
  );

  let wsUrl = null;
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Timed out waiting for Chrome DevTools URL')), 10000);
    chrome.stderr.on('data', (chunk) => {
      const match = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (match) {
        wsUrl = match[1];
        clearTimeout(timer);
        resolve();
      }
    });
    chrome.on('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`Chrome exited prematurely (${code})`));
    });
  });

  const ws = new WebSocket(wsUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener('open', resolve, { once: true });
    ws.addEventListener('error', reject, { once: true });
  });

  let seq = 0;
  const pending = new Map();
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(String(ev.data));
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message));
      else resolve(msg.result);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const id = ++seq;
      pending.set(id, { resolve, reject });
      const payload = { id, method, params };
      if (sessionId) payload.sessionId = sessionId;
      ws.send(JSON.stringify(payload));
    });

  try {
    const { targetId } = await send('Target.createTarget', { url: `http://127.0.0.1:${port}/__test-harness.html` });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    await send('Page.enable', {}, sessionId);
    await send('Runtime.enable', {}, sessionId);
    await new Promise((r) => setTimeout(r, 400));

    for (const vp of [
      { name: 'desktop-dark', width: 1440, height: 900, scheme: 'dark' },
      { name: 'desktop-light', width: 1440, height: 900, scheme: 'light' },
      { name: 'mobile-dark', width: 390, height: 844, scheme: 'dark' },
    ]) {
      await send('Emulation.setDeviceMetricsOverride', {
        width: vp.width,
        height: vp.height,
        deviceScaleFactor: 2,
        mobile: vp.width <= 480,
      }, sessionId);
      await send('Emulation.setEmulatedMedia', {
        features: [{ name: 'prefers-color-scheme', value: vp.scheme }],
      }, sessionId);
      await new Promise((r) => setTimeout(r, 100));

      const evalRes = await send('Runtime.evaluate', {
        returnByValue: true,
        expression: `(() => {
          const rect = (sel) => {
            const el = document.querySelector(sel);
            if (!el) return null;
            const r = el.getBoundingClientRect();
            return { w: Math.round(r.width), h: Math.round(r.height) };
          };
          const helpBtn = document.getElementById('page-help-tour');
          helpBtn.focus();
          const a11ySvg = document.querySelector('#a11y-img svg');
          return {
            count: window.__nervIcons?.count,
            xs: rect('#sz-xs svg'),
            sm: rect('#sz-sm svg'),
            md: rect('#sz-md svg'),
            lg: rect('#sz-lg svg'),
            helpSvg: rect('#page-help-tour svg'),
            helpFocused: document.activeElement === helpBtn,
            helpAriaLabel: helpBtn.getAttribute('aria-label'),
            helpSvgAriaHidden: helpBtn.querySelector('svg')?.getAttribute('aria-hidden'),
            stRegAttr: document.querySelector('#st-reg svg')?.getAttribute('data-fa-icon'),
            stSolAttr: document.querySelector('#st-sol svg')?.getAttribute('data-fa-icon'),
            ghAttr: document.querySelector('#br-gh svg')?.getAttribute('data-fa-icon'),
            domRelAttr: document.querySelector('#dom-rel svg')?.getAttribute('data-fa-icon'),
            a11yRole: a11ySvg?.getAttribute('role'),
            a11yLabel: a11ySvg?.getAttribute('aria-label'),
            a11yHidden: a11ySvg?.getAttribute('aria-hidden'),
          };
        })()`,
      }, sessionId);

      const d = evalRes.result.value;
      assert.equal(d.count, 60, `${vp.name}: registry count`);
      assert.deepEqual(d.xs, { w: 12, h: 12 }, `${vp.name}: xs icon size`);
      assert.deepEqual(d.sm, { w: 14, h: 14 }, `${vp.name}: sm icon size`);
      assert.deepEqual(d.md, { w: 16, h: 16 }, `${vp.name}: md icon size`);
      assert.deepEqual(d.lg, { w: 20, h: 20 }, `${vp.name}: lg icon size`);
      assert.deepEqual(d.helpSvg, { w: 16, h: 16 }, `${vp.name}: help button svg size`);
      assert.equal(d.helpFocused, true, `${vp.name}: help button keyboard focusable`);
      assert.equal(d.helpAriaLabel, '이 화면 도움말 투어', `${vp.name}: help button aria-label`);
      assert.equal(d.helpSvgAriaHidden, 'true', `${vp.name}: help svg aria-hidden`);
      assert.equal(d.stRegAttr, 'regular:circle-check', `${vp.name}: inactive status uses regular`);
      assert.equal(d.stSolAttr, 'solid:circle-check', `${vp.name}: active status uses solid`);
      assert.equal(d.ghAttr, 'brands:github', `${vp.name}: brand github`);
      assert.equal(d.domRelAttr, 'regular:rocket', `${vp.name}: domain release`);
      assert.equal(d.a11yRole, 'img', `${vp.name}: labelled svg role=img`);
      assert.equal(d.a11yLabel, '검증 완료', `${vp.name}: labelled svg aria-label`);
      assert.equal(d.a11yHidden, null, `${vp.name}: labelled svg must not set aria-hidden`);
    }
  } finally {
    ws.close();
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    server.close();
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  }
});
