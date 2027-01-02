const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const os = require('node:os');
const { spawn } = require('node:child_process');

const repoRoot = path.resolve(__dirname, '../../../..');
const webappDir = path.join(repoRoot, 'clients/web/ui/shell-ui/src/main/webapp');
const cssDir = path.join(webappDir, 'css');
const assembledConsoleDir = path.join(repoRoot, 'clients/web/ui/build/console');
const demoDir = path.join(repoRoot, 'clients/web/ui/demo');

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

async function launchChromeCdp(chromeBin) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-align-test-'));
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
    const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 12000);
    chrome.stderr.on('data', (chunk) => {
      const m = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { wsUrl = m[1]; clearTimeout(timer); resolve(); }
    });
  });

  const ws = new WebSocket(wsUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener('open', resolve, { once: true });
    ws.addEventListener('error', reject, { once: true });
  });

  let seq = 0;
  const pend = new Map();
  ws.addEventListener('message', (ev) => {
    const m = JSON.parse(String(ev.data));
    if (m.id && pend.has(m.id)) {
      const { resolve, reject } = pend.get(m.id);
      pend.delete(m.id);
      if (m.error) reject(new Error(m.error.message));
      else resolve(m.result);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const id = ++seq;
      pend.set(id, { resolve, reject });
      ws.send(JSON.stringify(sessionId ? { id, method, params, sessionId } : { id, method, params }));
    });

  const close = async () => {
    ws.close();
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  };
  return { send, close };
}

test('control height tokens defined and MD3 multi-button token omissions fixed', () => {
  const tokens = fs.readFileSync(path.join(cssDir, '00-tokens.css'), 'utf8');
  for (const tok of ['--nerv-ctrl-xs', '--nerv-ctrl-sm', '--nerv-ctrl-md', '--nerv-ctrl-lg', '--nerv-ctrl-touch', '--nerv-ctrl-field']) {
    assert.ok(tokens.includes(tok), `00-tokens.css must define ${tok}`);
  }

  const shellLayout = fs.readFileSync(path.join(cssDir, '01-shell-layout.css'), 'utf8');
  assert.ok(!shellLayout.includes('height: 48px;'), '01-shell-layout.css must not hardcode global input height: 48px');

  const graphs = fs.readFileSync(path.join(cssDir, '10-graphs-and-matrix.css'), 'utf8');
  assert.ok(graphs.includes('--md-outlined-button-container-height: var(--nerv-ctrl-sm'));
  assert.ok(graphs.includes('--md-filled-tonal-button-container-height: var(--nerv-ctrl-sm'));

  const releases = fs.readFileSync(path.join(cssDir, '30-releases.css'), 'utf8');
  assert.ok(releases.includes('--md-filled-tonal-button-container-height: var(--nerv-ctrl-xs'));

  const dock = fs.readFileSync(path.join(cssDir, '40-agent-dock.css'), 'utf8');
  assert.ok(!dock.includes('#refresh {\n    width: 40px;'));
});

test('browser regression (1440px, 700px, 390px × dark/light × KO/EN + keyboard focus): same-row control height <= 1px', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) { t.skip('Chrome binary not available'); return; }

  const harnessHtml = `<!doctype html>
<html lang="ko">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <link rel="stylesheet" href="/packages/cases/bundle.css" />
  <link rel="stylesheet" href="/packages/releases/bundle.css" />
  <link rel="stylesheet" href="/packages/projects/bundle.css" />
  <link rel="stylesheet" href="/packages/dashboard/bundle.css" />
</head>
<body style="padding:16px;">
  <div class="page-heading-actions" style="display:flex;align-items:center;gap:8px;">
    <button id="page-help-tour" class="page-help-btn" type="button" aria-label="도움말">?</button>
    <button id="refresh" class="page-icon-btn" type="button" aria-label="새로고침">R</button>
  </div>

  <div class="work-tools" style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-top:12px;">
    <input id="wt-search" type="search" placeholder="검색" />
    <select id="wt-select"><option>전체</option></select>
    <button id="wt-btn" type="button">초기화</button>
    <a id="wt-link" href="#new">새 케이스</a>
  </div>

  <div class="rel-step-row" style="margin-top:12px;">
    <span class="rel-step-num">1</span>
    <select id="rs-stage" class="rel-step-stage"><option>staging</option></select>
    <input id="rs-input" class="rel-step-input" type="text" value="smoke" />
    <button id="rs-del" class="rel-step-del" type="button">×</button>
  </div>

  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-top:12px;">
    <input id="wp-search" class="wp-search-input" type="search" placeholder="프로젝트 검색" style="max-width:200px;" />
    <input id="wp-in" class="wp-input" type="text" value="repo-a" style="max-width:200px;" />
  </div>

  <div class="dash" style="margin-top:12px;">
    <div class="dash-slot" data-dash-slot="actions">
      <div class="dash-top">
        <a id="dash-more" class="dash-section-more" href="#all">전체 보기</a>
        <button id="dash-native-btn" type="button">필터</button>
      </div>
      <div class="dash-grid">
        <section id="dash-left" class="dash-box" style="min-height:180px;">좌측 카드</section>
        <section id="dash-right" class="dash-box" style="min-height:90px;">우측 카드</section>
      </div>
    </div>
  </div>

  <div class="dock-bar" style="margin-top:12px;">
    <button id="dock-toggle" class="dock-toggle" type="button">T</button>
    <select id="dock-seat" class="dock-seat"><option>UI/UX</option></select>
    <span id="dock-context" class="dock-context"><span id="dock-context-label">CASE-1332</span><button id="dock-context-clear" class="dock-context-clear" type="button">×</button></span>
    <div class="dock-form">
      <textarea id="dock-input" class="dock-input" rows="1"></textarea>
      <button id="dock-send" class="dock-send" type="button">S</button>
      <button id="dock-stop" class="dock-stop" type="button">X</button>
    </div>
  </div>

  <div class="dock-head-actions" style="margin-top:12px;">
    <button id="di-pos" class="dock-icon-btn" type="button">P</button>
    <button id="di-exp" class="dock-icon-btn" type="button">E</button>
    <button id="dock-scroll-bottom" class="dock-scroll-bottom" type="button" style="position:static;">↓</button>
    <button id="dm-copy" class="dock-mini-btn is-icon-only" type="button">C</button>
    <button id="dm-stop" class="dock-mini-btn is-icon-only dock-stop-btn" type="button">S</button>
  </div>
</body>
</html>`;

  const server = http.createServer((req, res) => {
    const clean = decodeURIComponent((req.url || '/').split('?')[0]);
    if (clean === '/__align-test.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(harnessHtml);
      return;
    }
    const f = path.join(webappDir, clean.replace(/^\/+/, ''));
    if (f.startsWith(webappDir) && fs.existsSync(f) && fs.statSync(f).isFile()) {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      fs.createReadStream(f).pipe(res);
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  const cdp = await launchChromeCdp(chromeBin);

  try {
    const { targetId } = await cdp.send('Target.createTarget', { url: `http://127.0.0.1:${port}/__align-test.html` });
    const { sessionId } = await cdp.send('Target.attachToTarget', { targetId, flatten: true });
    await cdp.send('Page.enable', {}, sessionId);
    await cdp.send('Runtime.enable', {}, sessionId);
    // Target attachment can precede navigation and resource loading on a busy runner.
    const deadline = Date.now() + 10000;
    while (true) {
      const ready = await cdp.send('Runtime.evaluate', {
        expression: `location.pathname === '/__align-test.html' && document.readyState === 'complete' &&
          document.styleSheets.length > 0 &&
          Array.from(document.querySelectorAll('link[rel="stylesheet"]')).every(link => link.sheet)`,
        returnByValue: true,
      }, sessionId);
      if (ready.result?.value === true) break;
      assert.ok(Date.now() < deadline, 'Timed out loading /__align-test.html and its resources');
      await new Promise(resolve => setTimeout(resolve, 50));
    }

    for (const vp of [
      { name: 'desktop-dark-ko', w: 1440, h: 900, scheme: 'dark', mobile: false, lang: 'ko' },
      { name: 'desktop-light-en', w: 1440, h: 900, scheme: 'light', mobile: false, lang: 'en' },
      { name: 'tablet-700-ko', w: 700, h: 900, scheme: 'dark', mobile: true, lang: 'ko' },
      { name: 'mobile-390-dark-ko', w: 390, h: 844, scheme: 'dark', mobile: true, lang: 'ko' },
      { name: 'mobile-390-light-en', w: 390, h: 844, scheme: 'light', mobile: true, lang: 'en' },
    ]) {
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: vp.w, height: vp.h, deviceScaleFactor: 2, mobile: vp.mobile }, sessionId);
      await cdp.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: vp.scheme }] }, sessionId);
      await new Promise((r) => setTimeout(r, 120));

      const evalRes = await cdp.send('Runtime.evaluate', {
        returnByValue: true,
        expression: `(() => {
          document.documentElement.lang = ${JSON.stringify(vp.lang)};
          const m = (id) => {
            const r = document.getElementById(id).getBoundingClientRect();
            return { w: Math.round(r.width), h: Math.round(r.height), top: Math.round(r.top), bottom: Math.round(r.bottom), cy: Math.round((r.top + r.bottom) / 2) };
          };
          const focusOk = ['page-help-tour', 'wt-search', 'rs-input', 'dock-toggle'].every((id) => {
            const el = document.getElementById(id);
            el.focus();
            return document.activeElement === el;
          });
          const inp = document.getElementById('dock-input');
          inp.style.height = '36px';
          const dock1 = { toggle: m('dock-toggle'), seat: m('dock-seat'), ctx: m('dock-context'), send: m('dock-send'), stop: m('dock-stop') };
          inp.style.height = '96px';
          const dock3 = { toggle: m('dock-toggle'), seat: m('dock-seat'), ctx: m('dock-context'), send: m('dock-send'), stop: m('dock-stop') };
          inp.style.height = '';
          return {
            focusOk,
            overflow: document.documentElement.scrollWidth - window.innerWidth,
            help: m('page-help-tour'),
            refresh: m('refresh'),
            wt: [m('wt-search'), m('wt-select'), m('wt-btn'), m('wt-link')],
            rs: [m('rs-stage'), m('rs-input'), m('rs-del')],
            wp: [m('wp-search'), m('wp-in')],
            dashLeft: m('dash-left'),
            dashRight: m('dash-right'),
            dashMore: m('dash-more'),
            dashBtn: m('dash-native-btn'),
            dock1,
            dock3,
            dockIcons: [m('di-pos'), m('di-exp'), m('dock-scroll-bottom')],
            dockMinis: [m('dm-copy'), m('dm-stop')],
          };
        })()`,
      }, sessionId);

      const d = evalRes.result.value;
      assert.equal(d.focusOk, true, `${vp.name}: keyboard focus navigation`);
      assert.ok(d.overflow <= 1, `${vp.name}: horizontal overflow <= 1px (got ${d.overflow})`);

      if (vp.w <= 720) {
        assert.equal(d.help.w, 44);
        assert.equal(d.refresh.w, 44);
        assert.equal(d.help.h, d.refresh.h);
      }
      for (const item of d.wt) assert.equal(item.h, 44, `${vp.name}: .work-tools 44px`);
      for (const item of d.rs) {
        assert.equal(item.h, 36, `${vp.name}: .rel-step-row 36px`);
        assert.ok(Math.abs(item.cy - d.rs[0].cy) <= 1);
      }
      assert.equal(d.wp[0].h, 40);
      assert.equal(d.wp[1].h, 40);
      if (vp.w >= 1000) {
        assert.equal(d.dashLeft.h, d.dashRight.h);
        assert.equal(d.dashMore.h, d.dashBtn.h);
        for (const k of ['toggle', 'seat', 'ctx', 'send', 'stop']) {
          assert.equal(d.dock1[k].h, 36);
          assert.ok(Math.abs(d.dock3[k].bottom - d.dock3.send.bottom) <= 1);
        }
      }
      if (vp.w <= 720) {
        for (const icon of d.dockIcons) assert.deepEqual({ w: icon.w, h: icon.h }, { w: 44, h: 44 });
        for (const mini of d.dockMinis) assert.deepEqual({ w: mini.w, h: mini.h }, { w: 40, h: 40 });
      }
    }
  } finally {
    await cdp.close();
    server.close();
  }
});

test('full-app assembleConsole regression (GWT + demo-mock): dashboard, work, releases, inbox, settings internal controls in KO/EN & desktop/mobile', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) { t.skip('Chrome binary not available'); return; }
  const builtDemoDir = path.join(repoRoot, 'clients/web/ui/build/demo');
  const hasBuiltDemo = fs.existsSync(path.join(builtDemoDir, 'index.html'));
  if (!hasBuiltDemo && !fs.existsSync(path.join(assembledConsoleDir, 'index.html'))) {
    t.skip('assembleConsole/demo output not present (run ./gradlew assembleConsole first)');
    return;
  }

  const demoMockPath = path.join(demoDir, 'demo-mock.js');
  const mime = {
    '.html': 'text/html; charset=utf-8',
    '.js': 'application/javascript; charset=utf-8',
    '.mjs': 'application/javascript; charset=utf-8',
    '.css': 'text/css; charset=utf-8',
    '.json': 'application/json; charset=utf-8',
    '.svg': 'image/svg+xml',
    '.wasm': 'application/wasm',
    '.png': 'image/png',
  };
  const basePrefix = hasBuiltDemo ? '/nerv-demo' : '';
  const rootDir = hasBuiltDemo ? builtDemoDir : assembledConsoleDir;

  const server = http.createServer((req, res) => {
    const clean = decodeURIComponent((req.url || '/').split('?')[0]);
    if (!hasBuiltDemo && clean === '/demo-mock.js') {
      res.writeHead(200, { 'Content-Type': mime['.js'] });
      fs.createReadStream(demoMockPath).pipe(res);
      return;
    }
    let rel = hasBuiltDemo ? clean.replace(/^\/nerv-demo\/?/, '') : clean.replace(/^\/+/, '');
    if (!rel || !path.extname(rel)) rel = 'index.html';
    let f = path.join(rootDir, rel);
    if (!fs.existsSync(f) || fs.statSync(f).isDirectory()) {
      f = path.join(rootDir, 'index.html');
    }
    if (!hasBuiltDemo && f.endsWith('index.html')) {
      let html = fs.readFileSync(f, 'utf8');
      html = html.replace('<script src="console.js"', '<script src="/demo-mock.js"></script><script src="console.js"');
      res.writeHead(200, { 'Content-Type': mime['.html'] });
      res.end(html);
      return;
    }
    res.writeHead(200, { 'Content-Type': mime[path.extname(f)] || 'application/octet-stream' });
    fs.createReadStream(f).pipe(res);
  });

  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  const cdp = await launchChromeCdp(chromeBin);

  const assertSameRow = (items, label, { checkCy = true, expectedH = null } = {}) => {
    assert.ok(items.length >= 2, `${label}: expected >= 2 visible controls (got ${items.length})`);
    const h0 = items[0].h;
    const cy0 = items[0].cy;
    for (const it of items) {
      if (expectedH != null) {
        assert.ok(Math.abs(it.h - expectedH) <= 1, `${label} (${it.cls || it.tag}): height ${it.h}px != ${expectedH}px`);
      } else {
        assert.ok(Math.abs(it.h - h0) <= 1, `${label} (${it.cls || it.tag}): height ${it.h}px vs ${h0}px`);
      }
      if (checkCy) {
        assert.ok(Math.abs(it.cy - cy0) <= 1, `${label} (${it.cls || it.tag}): centerY ${it.cy}px vs ${cy0}px`);
      }
    }
  };

  try {
    const { targetId } = await cdp.send('Target.createTarget', { url: 'about:blank' });
    const { sessionId } = await cdp.send('Target.attachToTarget', { targetId, flatten: true });
    await cdp.send('Page.enable', {}, sessionId);
    await cdp.send('Runtime.enable', {}, sessionId);

    const evalJS = async (expression) => {
      const r = await cdp.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }, sessionId);
      return r.result ? r.result.value : null;
    };

    await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false }, sessionId);
    await cdp.send('Page.navigate', { url: `http://127.0.0.1:${port}${basePrefix}/` }, sessionId);
    await new Promise((r) => setTimeout(r, 2200));

    // Authenticate into demo as manager if on login landing
    await evalJS(`(() => {
      const b = [...document.querySelectorAll('button, md-filled-button, md-outlined-button')]
        .find(x => /관리자로 체험|Try as Manager/i.test(x.textContent || ''));
      if (b) b.click();
      return !!b;
    })()`);
    await new Promise((r) => setTimeout(r, 2200));

    const navTo = async (route) => {
      await evalJS(`(() => {
        const target = ${JSON.stringify(basePrefix)} + ${JSON.stringify(route)};
        history.pushState(null, '', target);
        window.dispatchEvent(new PopStateEvent('popstate'));
      })()`);
      await new Promise((r) => setTimeout(r, 1200));
    };

    for (const vp of [
      { name: 'full-1440-dark-ko', w: 1440, h: 900, scheme: 'dark', mobile: false, lang: 'ko' },
      { name: 'full-1440-dark-en', w: 1440, h: 900, scheme: 'dark', mobile: false, lang: 'en' },
      { name: 'full-390-light-en', w: 390, h: 844, scheme: 'light', mobile: true, lang: 'en' },
    ]) {
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: vp.w, height: vp.h, deviceScaleFactor: 2, mobile: vp.mobile }, sessionId);
      await cdp.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: vp.scheme }] }, sessionId);
      await evalJS(`NervConsole.setLang(${JSON.stringify(vp.lang)})`);
      assert.equal(await evalJS('NervConsole.getLang()'), vp.lang);
      if (await evalJS('NervConsole.getTheme()') !== vp.scheme) await evalJS('NervConsole.toggleTheme()');
      assert.equal(await evalJS('NervConsole.getTheme()'), vp.scheme);

      const dumpSel = `const dump = (sel) => [...document.querySelectorAll(sel)]
        .filter(e => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; })
        .map(e => {
          const r = e.getBoundingClientRect();
          return { tag: e.tagName.toLowerCase(), cls: String(e.className || ''), h: Math.round(r.height * 10) / 10, top: Math.round(r.top * 10) / 10, cy: Math.round((r.top + r.height / 2) * 10) / 10 };
        });`;

      // 1. /dashboard
      await navTo('/dashboard');
      const dash = await evalJS(`(() => {
        ${dumpSel}
        const boxes = dump('.dash-grid > .dash-box:not(.dash-span-f)');
        const byTop = new Map();
        for (const b of boxes) {
          const k = Math.round(b.top / 2) * 2;
          if (!byTop.has(k)) byTop.set(k, []);
          byTop.get(k).push(b);
        }
        const pairedRow = [...byTop.values()].find(row => row.length >= 2) || [];
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          topCtrls: dump('.dash-top > a, .dash-top > button, .dash-top > md-outlined-button, .dash-top > md-filled-tonal-button'),
          gridRow: pairedRow
        };
      })()`);
      assert.ok(dash.overflow <= 1, `${vp.name} /dashboard overflow ${dash.overflow}`);
      if (dash.topCtrls.length >= 2) assertSameRow(dash.topCtrls, `${vp.name} /dashboard .dash-top`, { checkCy: !vp.mobile, expectedH: vp.mobile ? 44 : 36 });
      if (!vp.mobile && dash.gridRow.length >= 2) assertSameRow(dash.gridRow, `${vp.name} /dashboard .dash-grid`);

      // 2. /work
      await navTo('/work');
      const work = await evalJS(`(() => {
        ${dumpSel}
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          ctrls: dump('.work-search-field, .work-search-btn, .work-filter-select, .work-archive, .work-create-menu')
        };
      })()`);
      assert.ok(work.overflow <= 1, `${vp.name} /work overflow ${work.overflow}`);
      if (work.ctrls.length >= 2) assertSameRow(work.ctrls, `${vp.name} /work .work-tools`, { checkCy: !vp.mobile, expectedH: 44 });

      // 3. /releases & /releases/new
      await navTo('/releases');
      const rel = await evalJS(`(() => {
        ${dumpSel}
        const footers = [...document.querySelectorAll('.ms-card-footer')].map(f =>
          [...f.querySelectorAll('button, md-text-button, md-outlined-button, md-filled-tonal-button')]
            .filter(e => e.getBoundingClientRect().height > 0)
            .map(e => { const r = e.getBoundingClientRect(); return { tag: e.tagName.toLowerCase(), cls: String(e.className || ''), h: Math.round(r.height * 10) / 10, cy: Math.round((r.top + r.height / 2) * 10) / 10 }; })
        ).filter(a => a.length >= 2);
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          msFooter: footers[0] || [],
          bumpBtns: dump('.rel-bump-row > md-outlined-button, .rel-bump-row > md-filled-tonal-button, .rel-bump-row > button')
        };
      })()`);
      assert.ok(rel.overflow <= 1, `${vp.name} /releases overflow ${rel.overflow}`);
      assertSameRow(rel.msFooter, `${vp.name} /releases .ms-card-footer`, { checkCy: !vp.mobile, expectedH: vp.mobile ? null : 32 });
      if (rel.bumpBtns.length >= 2) assertSameRow(rel.bumpBtns, `${vp.name} /releases .rel-bump-row`, { checkCy: !vp.mobile, expectedH: vp.mobile ? null : 28 });

      // 3b. /releases/new — add a real manual step and verify .rel-step-row & .rel-steps-add-row
      await navTo('/releases/new');
      const relNew = await evalJS(`(async () => {
        if (!document.querySelector('.rel-step-row')) {
          const inp = document.querySelector('.rel-steps-add-row md-outlined-text-field');
          if (inp) {
            inp.value = '스테이징 스모크 검증';
            inp.dispatchEvent(new Event('input', { bubbles: true }));
          }
          const btn = document.querySelector('.rel-steps-add-row md-outlined-button, .rel-steps-add-row button');
          if (btn) btn.click();
          await new Promise(r => setTimeout(r, 300));
        }
        ${dumpSel}
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          stepCtrls: dump('.rel-step-row > .rel-step-stage, .rel-step-row > .rel-step-input, .rel-step-row > .rel-step-meta-input, .rel-step-row > .rel-step-del'),
          addCtrls: dump('.rel-steps-add-row > .rel-step-stage, .rel-steps-add-row > md-outlined-text-field, .rel-steps-add-row > md-outlined-button')
        };
      })()`);
      assert.ok(relNew.overflow <= 1, `${vp.name} /releases/new overflow ${relNew.overflow}`);
      assertSameRow(relNew.stepCtrls, `${vp.name} /releases/new .rel-step-row`, { checkCy: true, expectedH: 36 });
      if (!vp.mobile && relNew.addCtrls.length >= 2) {
        assertSameRow(relNew.addCtrls, `${vp.name} /releases/new .rel-steps-add-row`, { checkCy: true, expectedH: 56 });
      }

      // 4. /inbox
      await navTo('/inbox');
      const inbox = await evalJS(`(() => {
        ${dumpSel}
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          batch: dump('.inbox-batch-bar > md-text-button, .inbox-batch-bar > md-filled-tonal-button, .inbox-batch-bar > md-outlined-button, .inbox-batch-bar > button')
        };
      })()`);
      assert.ok(inbox.overflow <= 1, `${vp.name} /inbox overflow ${inbox.overflow}`);
      if (inbox.batch.length >= 2) assertSameRow(inbox.batch, `${vp.name} /inbox .inbox-batch-bar`, { checkCy: !vp.mobile, expectedH: vp.mobile ? null : 40 });

      // 5. /settings (접근·환경 tab)
      await navTo('/settings');
      const settings = await evalJS(`(async () => {
        const tab = [...document.querySelectorAll('[role=tab], md-primary-tab, .tab-btn, button')]
          .find(e => /접근·환경|Access|Preferences/i.test(e.textContent || ''));
        if (tab) tab.click();
        await new Promise(r => setTimeout(r, 400));
        ${dumpSel}
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          prefs: dump('.prefs-controls-row > *')
        };
      })()`);
      assert.ok(settings.overflow <= 1, `${vp.name} /settings overflow ${settings.overflow}`);
      if (settings.prefs.length >= 2) assertSameRow(settings.prefs, `${vp.name} /settings .prefs-controls-row`, { checkCy: !vp.mobile, expectedH: 56 });
    }
  } finally {
    await cdp.close();
    server.close();
  }
});
