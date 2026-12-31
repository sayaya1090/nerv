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
const dockActivityFile = path.join(webappDir, 'js/41-dock-activity-format.js');
const mobileWsFile = path.join(webappDir, 'js/06-mobile-context-and-workspace.js');
const iconsJavaFile = path.join(repoRoot, 'clients/web/ui/ui-components/src/main/java/dev/sayaya/nerv/components/Icons.java');
const iconDocFile = path.join(repoRoot, 'clients/web/ui/ICON_SYSTEM.md');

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

  const sandboxWindow = {};
  new Function('window', registrySrc)(sandboxWindow);
  const reg = sandboxWindow.__nervIcons;
  assert.ok(reg, 'window.__nervIcons should be initialized');
  assert.equal(reg.count, 60);
  assert.equal(reg.version, '7.3.1-sharp');

  for (const item of vendor) {
    const symbolId = `fa-${item.style}-${item.name}`;
    assert.ok(sprite.includes(`id="${symbolId}"`), `sprite should contain <symbol id="${symbolId}">`);
    const entry = reg.get(item.name, item.style);
    assert.ok(entry, `registry should resolve ${item.style}:${item.name}`);
    assert.equal(entry.viewBox, item.viewBox, `viewBox mismatch for ${item.style}:${item.name}`);
    assert.equal(entry.path, item.d, `path d mismatch for ${item.style}:${item.name}`);
  }

  const checkPair = reg.pair('circle-check');
  assert.ok(Array.isArray(checkPair) && checkPair.length === 3);
  assert.notEqual(checkPair[1], checkPair[2], 'regular and solid paths should differ');
  for (const brand of ['github', 'gitlab', 'jira', 'slack']) {
    assert.equal(reg.has(brand, 'brands'), true, `brand ${brand} should exist`);
  }
});

test('zero duplicated FA SVG paths in GWT Icons.java and optional feature packages, legacy Unicode replaced, and rules documented', () => {
  // 1. GWT Icons.java: zero hardcoded FA SVG path strings (e.g. "M48 336...")
  const iconsJava = fs.readFileSync(iconsJavaFile, 'utf8');
  const hardcodedPaths = iconsJava.match(/"M\d+[\d.\s,a-zA-Z-]{30,}"/g) || [];
  assert.deepEqual(hardcodedPaths, [], 'Icons.java must not contain hardcoded Font Awesome SVG <path> strings');
  assert.ok(iconsJava.includes('__nervIcons'), 'Icons.java must delegate to window.__nervIcons');
  assert.ok(iconsJava.includes('forStatus(String status, boolean active)'), 'Icons.java must provide forStatus');

  // 2. Optional ESM feature packages consume __nervIcons with zero inline SVG duplication
  for (const pkg of ['repo', 'connector', 'releases', 'stages']) {
    const src = fs.readFileSync(path.join(webappDir, 'packages', pkg, 'bundle.mjs'), 'utf8');
    assert.ok(src.includes('__nervIcons'), `packages/${pkg}/bundle.mjs must consume __nervIcons`);
    assert.ok(!src.includes('<path '), `packages/${pkg}/bundle.mjs must not duplicate inline <path>`);
  }

  // 3. Shell UI & Dock legacy Unicode replacement
  const coreApi = fs.readFileSync(coreApiCacheFile, 'utf8');
  assert.ok(coreApi.includes('_faPair(') && coreApi.includes('_faOne('));

  const indexHtml = fs.readFileSync(indexHtmlFile, 'utf8');
  const helpBtnMatch = indexHtml.match(/<md-icon-button[^>]*id="page-help-tour"[^>]*>([\s\S]*?)<\/md-icon-button>/);
  assert.ok(helpBtnMatch && helpBtnMatch[1].includes('data-fa-icon="regular:comment-question"'));
  assert.ok(helpBtnMatch[1].includes('aria-hidden="true"') && !helpBtnMatch[1].trim().startsWith('?'));

  const dockRender = fs.readFileSync(dockRenderFile, 'utf8');
  assert.ok(!dockRender.includes('"✓ "') && !dockRender.includes('"↯ "'));

  const dockActivity = fs.readFileSync(dockActivityFile, 'utf8');
  assert.ok(!dockActivity.includes('textContent = "✕"') && !dockActivity.includes('textContent = "✓"') && !dockActivity.includes('`↯ '));

  const mobileWs = fs.readFileSync(mobileWsFile, 'utf8');
  assert.ok(mobileWs.includes('__nervIcons?.svg("check"'));

  // Onboarding wizard JS files: zero remaining legacy Unicode status glyphs
  const setupSteps = fs.readFileSync(path.join(webappDir, 'js/25-setup-wizard-steps.js'), 'utf8');
  const setupReview = fs.readFileSync(path.join(webappDir, 'js/26-setup-wizard-review.js'), 'utf8');
  assert.equal(/[✓✕⟳○↯]/.test(setupSteps), false, '25-setup-wizard-steps.js must have zero remaining Unicode status glyphs');
  assert.equal(/[✓✕⟳○↯]/.test(setupReview), false, '26-setup-wizard-review.js must have zero remaining Unicode status glyphs');
  assert.ok(setupReview.includes('window.__nervIcons?.svg('), '26-setup-wizard-review.js must render Sharp SVGs via window.__nervIcons');

  // 4. Icon system documentation exists and covers rules
  const doc = fs.readFileSync(iconDocFile, 'utf8');
  assert.ok(doc.includes('Single Source of Truth') && doc.includes('Regular ↔ Solid') && doc.includes('aria-hidden'));
});

test('browser regression (1440px & 390px, dark & light, KO & EN): icon registry, size tokens, keyboard focus, and a11y', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) {
    t.skip('Chrome binary not available');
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
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <script src="/js/00-0-icon-registry.js"></script>
</head>
<body style="padding:16px;">
  <button id="page-help-tour" class="page-icon-btn" type="button" aria-label="이 화면 도움말 투어">
    <svg class="fa-icon" viewBox="0 0 512 512" aria-hidden="true" data-fa-icon="regular:comment-question"><path fill="currentColor" d="M96.3 402.9l10.7-26.2-17.8-22C63.1 322.4 48 282.7 48 240 48 136.8 138.2 48 256 48s208 88.8 208 192-90.2 192-208 192c-30.5 0-59.2-6-85.1-16.8l-16.8-7c-5.6 1.9-28.8 9.9-69.8 24l12-29.4z"/></svg>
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
    add('a11y-ko', reg.svg('shield-check', { style: 'solid', size: 'sm', ariaLabel: '검증 완료' }));
    add('a11y-en', reg.svg('shield-check', { style: 'solid', size: 'sm', ariaLabel: 'Verified' }));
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
    res.end();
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
    const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 10000);
    chrome.stderr.on('data', (chunk) => {
      const match = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (match) { wsUrl = match[1]; clearTimeout(timer); resolve(); }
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
      msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const id = ++seq;
      pending.set(id, { resolve, reject });
      ws.send(JSON.stringify(sessionId ? { id, method, params, sessionId } : { id, method, params }));
    });

  try {
    const { targetId } = await send('Target.createTarget', { url: `http://127.0.0.1:${port}/__test-harness.html` });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    await send('Page.enable', {}, sessionId);
    await send('Runtime.enable', {}, sessionId);
    // Target attachment can precede navigation and resource loading on a busy runner.
    const deadline = Date.now() + 10000;
    while (true) {
      const ready = await send('Runtime.evaluate', {
        expression: `location.pathname === '/__test-harness.html' && document.readyState === 'complete' &&
          Boolean(window.__nervIcons && document.querySelector('link[rel="stylesheet"]')?.sheet)`,
        returnByValue: true,
      }, sessionId);
      if (ready.result?.value === true) break;
      assert.ok(Date.now() < deadline, 'Timed out loading /__test-harness.html and its resources');
      await new Promise(resolve => setTimeout(resolve, 50));
    }

    for (const vp of [
      { name: 'desktop-dark-ko', width: 1440, height: 900, scheme: 'dark', lang: 'ko', helpLabel: '이 화면 도움말 투어' },
      { name: 'desktop-light-en', width: 1440, height: 900, scheme: 'light', lang: 'en', helpLabel: 'Start page help tour' },
      { name: 'mobile-dark-ko', width: 390, height: 844, scheme: 'dark', lang: 'ko', helpLabel: '이 화면 도움말 투어' },
      { name: 'mobile-light-en', width: 390, height: 844, scheme: 'light', lang: 'en', helpLabel: 'Start page help tour' },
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
          document.documentElement.lang = ${JSON.stringify(vp.lang)};
          const helpBtn = document.getElementById('page-help-tour');
          helpBtn.setAttribute('aria-label', ${JSON.stringify(vp.helpLabel)});
          helpBtn.focus();
          const rect = (sel) => {
            const r = document.querySelector(sel).getBoundingClientRect();
            return { w: Math.round(r.width), h: Math.round(r.height) };
          };
          const a11yKo = document.querySelector('#a11y-ko svg');
          const a11yEn = document.querySelector('#a11y-en svg');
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
            koRole: a11yKo?.getAttribute('role'),
            koLabel: a11yKo?.getAttribute('aria-label'),
            enRole: a11yEn?.getAttribute('role'),
            enLabel: a11yEn?.getAttribute('aria-label'),
          };
        })()`,
      }, sessionId);

      const d = evalRes.result.value;
      assert.equal(d.count, 60, `${vp.name}: registry count`);
      assert.deepEqual(d.xs, { w: 12, h: 12 }, `${vp.name}: xs size`);
      assert.deepEqual(d.sm, { w: 14, h: 14 }, `${vp.name}: sm size`);
      assert.deepEqual(d.md, { w: 16, h: 16 }, `${vp.name}: md size`);
      assert.deepEqual(d.lg, { w: 20, h: 20 }, `${vp.name}: lg size`);
      assert.deepEqual(d.helpSvg, { w: 16, h: 16 }, `${vp.name}: help svg size`);
      assert.equal(d.helpFocused, true, `${vp.name}: keyboard focusable`);
      assert.equal(d.helpAriaLabel, vp.helpLabel, `${vp.name}: KO/EN aria-label`);
      assert.equal(d.helpSvgAriaHidden, 'true', `${vp.name}: decorative svg aria-hidden`);
      assert.equal(d.stRegAttr, 'regular:circle-check', `${vp.name}: inactive regular`);
      assert.equal(d.stSolAttr, 'solid:circle-check', `${vp.name}: active solid`);
      assert.equal(d.ghAttr, 'brands:github', `${vp.name}: brand github`);
      assert.equal(d.domRelAttr, 'regular:rocket', `${vp.name}: domain release`);
      assert.equal(d.koRole, 'img');
      assert.equal(d.koLabel, '검증 완료');
      assert.equal(d.enRole, 'img');
      assert.equal(d.enLabel, 'Verified');
    }
  } finally {
    ws.close();
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    server.close();
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  }
});
