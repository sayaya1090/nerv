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

test('control height tokens defined and MD3 multi-button token omissions fixed', () => {
  const tokens = fs.readFileSync(path.join(cssDir, '00-tokens.css'), 'utf8');
  for (const tok of ['--nerv-ctrl-xs', '--nerv-ctrl-sm', '--nerv-ctrl-md', '--nerv-ctrl-lg', '--nerv-ctrl-touch', '--nerv-ctrl-field']) {
    assert.ok(tokens.includes(tok), `00-tokens.css must define ${tok}`);
  }

  const shellLayout = fs.readFileSync(path.join(cssDir, '01-shell-layout.css'), 'utf8');
  assert.ok(!shellLayout.includes('height: 48px;'), '01-shell-layout.css must not hardcode global input height: 48px');

  const graphs = fs.readFileSync(path.join(cssDir, '10-graphs-and-matrix.css'), 'utf8');
  assert.ok(graphs.includes('--md-outlined-button-container-height: var(--nerv-ctrl-sm'), '.ms-card-footer must align outlined button height');
  assert.ok(graphs.includes('--md-filled-tonal-button-container-height: var(--nerv-ctrl-sm'), '.ms-card-footer must align tonal button height');

  const releases = fs.readFileSync(path.join(cssDir, '30-releases.css'), 'utf8');
  assert.ok(releases.includes('--md-filled-tonal-button-container-height: var(--nerv-ctrl-xs'), '.rel-bump-row must align tonal button height');

  const dock = fs.readFileSync(path.join(cssDir, '40-agent-dock.css'), 'utf8');
  assert.ok(!dock.includes('#refresh {\n    width: 40px;'), '40-agent-dock.css must not override #refresh alone at <= 720px');
});

test('browser regression (1440px, 700px, 390px, dark/light): same-row control height and vertical alignment <= 1px', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) {
    t.skip('Chrome binary not available in test environment');
    return;
  }

  const harnessHtml = `<!doctype html>
<html lang="ko">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <link rel="stylesheet" href="/packages/cases/bundle.css" />
  <link rel="stylesheet" href="/packages/releases/bundle.css" />
  <link rel="stylesheet" href="/packages/projects/bundle.css" />
</head>
<body style="padding:16px;">
  <div class="page-heading-actions" style="display:flex;align-items:center;gap:8px;">
    <button id="page-help-tour" class="page-help-btn" type="button" aria-label="도움말">?</button>
    <button id="refresh" class="page-icon-btn" type="button" aria-label="새로고침">R</button>
  </div>

  <div class="work-tools" style="display:flex;align-items:center;gap:8px;margin-top:12px;">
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

  <div style="display:flex;align-items:center;gap:8px;margin-top:12px;">
    <input id="wp-search" class="wp-search-input" type="search" placeholder="프로젝트 검색" style="width:200px;" />
    <input id="wp-in" class="wp-input" type="text" value="repo-a" style="width:200px;" />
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
    const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 10000);
    chrome.stderr.on('data', (chunk) => {
      const m = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) {
        wsUrl = m[1];
        clearTimeout(timer);
        resolve();
      }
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

  try {
    const { targetId } = await send('Target.createTarget', { url: `http://127.0.0.1:${port}/__align-test.html` });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    await send('Page.enable', {}, sessionId);
    await send('Runtime.enable', {}, sessionId);
    await new Promise((r) => setTimeout(r, 400));

    for (const vp of [
      { name: 'desktop-dark', w: 1440, h: 900, scheme: 'dark', mobile: false },
      { name: 'desktop-light', w: 1440, h: 900, scheme: 'light', mobile: false },
      { name: 'tablet-700', w: 700, h: 900, scheme: 'dark', mobile: true },
      { name: 'mobile-390', w: 390, h: 844, scheme: 'dark', mobile: true },
    ]) {
      await send('Emulation.setDeviceMetricsOverride', { width: vp.w, height: vp.h, deviceScaleFactor: 2, mobile: vp.mobile }, sessionId);
      await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: vp.scheme }] }, sessionId);
      await new Promise((r) => setTimeout(r, 120));

      const evalRes = await send('Runtime.evaluate', {
        returnByValue: true,
        expression: `(() => {
          const m = (id) => {
            const r = document.getElementById(id).getBoundingClientRect();
            return { w: Math.round(r.width), h: Math.round(r.height), top: Math.round(r.top), bottom: Math.round(r.bottom), cy: Math.round((r.top + r.bottom) / 2) };
          };
          const inp = document.getElementById('dock-input');
          inp.style.height = '36px';
          const dock1 = { toggle: m('dock-toggle'), seat: m('dock-seat'), ctx: m('dock-context'), send: m('dock-send'), stop: m('dock-stop') };
          inp.style.height = '96px';
          const dock3 = { toggle: m('dock-toggle'), seat: m('dock-seat'), ctx: m('dock-context'), send: m('dock-send'), stop: m('dock-stop') };
          inp.style.height = '';
          return {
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

      // 1. Page header help vs refresh (mobile/tablet <= 720px: 44x44)
      if (vp.w <= 720) {
        assert.equal(d.help.w, 44, `${vp.name}: #page-help-tour width 44`);
        assert.equal(d.refresh.w, 44, `${vp.name}: #refresh width 44`);
        assert.equal(d.help.h, d.refresh.h, `${vp.name}: header icon height delta 0`);
      }

      // 2. Work filter bar (.work-tools): all 44px
      for (const item of d.wt) {
        assert.equal(item.h, 44, `${vp.name}: .work-tools item height 44`);
      }

      // 3. Release step row (.rel-step-row): all 36px & aligned center
      for (const item of d.rs) {
        assert.equal(item.h, 36, `${vp.name}: .rel-step-row control height 36`);
        assert.ok(Math.abs(item.cy - d.rs[0].cy) <= 1, `${vp.name}: .rel-step-row vertical center aligned`);
      }

      // 4. Workspace project inputs: 40px (not 48px!)
      assert.equal(d.wp[0].h, 40, `${vp.name}: .wp-search-input height 40`);
      assert.equal(d.wp[1].h, 40, `${vp.name}: .wp-input height 40`);

      // 5. Dashboard cards stretched equal height on desktop
      if (vp.w >= 1000) {
        assert.equal(d.dashLeft.h, d.dashRight.h, `${vp.name}: .dash-grid cards equal height`);
        assert.equal(d.dashMore.h, d.dashBtn.h, `${vp.name}: .dash-top link & button equal height (36px)`);
      }

      // 6. Agent dock bar 1-line & 3-line expanded bottom alignment (desktop)
      if (vp.w >= 1000) {
        for (const k of ['toggle', 'seat', 'ctx', 'send', 'stop']) {
          assert.equal(d.dock1[k].h, 36, `${vp.name}: dock1 ${k} height 36`);
          assert.ok(Math.abs(d.dock3[k].bottom - d.dock3.send.bottom) <= 1, `${vp.name}: dock3 ${k} bottom aligned with send`);
        }
      }

      // 7. Mobile dock icon buttons standardized
      if (vp.w <= 720) {
        for (const icon of d.dockIcons) {
          assert.equal(icon.w, 44, `${vp.name}: primary dock icon width 44`);
          assert.equal(icon.h, 44, `${vp.name}: primary dock icon height 44`);
        }
        for (const mini of d.dockMinis) {
          assert.equal(mini.w, 40, `${vp.name}: mini dock icon width 40`);
          assert.equal(mini.h, 40, `${vp.name}: mini dock icon height 40`);
        }
      }
    }
  } finally {
    ws.close();
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    server.close();
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  }
});
