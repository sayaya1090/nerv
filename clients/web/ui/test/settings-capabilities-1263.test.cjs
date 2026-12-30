'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const modelSrc = fs.readFileSync(
  path.resolve(__dirname, '../shell-ui/src/main/webapp/js/20b-settings-capabilities-model.js'),
  'utf8'
);

function loadModel() {
  const ctx = vm.createContext({console, URLSearchParams, globalThis: {}});
  ctx.globalThis = ctx;
  vm.runInContext(modelSrc, ctx, {filename: '20b-settings-capabilities-model.js'});
  return ctx.NervSettingsCapabilitiesModel;
}

test('CASE-NERV-1263: buildEndpoints & buildChangePayload align with #1258/#1259/#1261 without cascading', () => {
  const m = loadModel();
  const ep = m.buildEndpoints({zone: 'secure', workspaceId: 'team', mode: 'workspace'});
  assert.equal(ep.catalog, '/api/capabilities?zone=secure&workspace_id=team&mode=workspace');
  assert.equal(ep.preview, '/api/capabilities/preview?zone=secure&workspace_id=team');
  assert.equal(ep.apply, '/api/capabilities?zone=secure&workspace_id=team');

  const payload = m.buildChangePayload({
    revision: 'rev-10',
    draftChanges: {
      repo: {enabled: false},
      connector: {enabled: true, providers: {'pr.provider': 'gitlab-orders'}},
    },
  });
  assert.equal(payload.contract_version, 1);
  assert.equal(payload.expected_revision, 'rev-10');
  assert.equal(payload.changes.repo.enabled, false);
  assert.equal(payload.changes.connector.providers['pr.provider'], 'gitlab-orders');
  assert.equal('stages' in payload.changes, false, 'must NOT cascade-disable stages automatically');
});

test('CASE-NERV-1263: parseCatalog normalizes affected features, diagnostics, candidates, and legacy rejection', () => {
  const m = loadModel();
  assert.equal(m.parseCatalog(null).supported, false);
  assert.equal(m.parseCatalog({contract_version: 2, features: []}).supported, false);

  const parsed = m.parseCatalog({
    contract_version: 1,
    revision: 'rev-22',
    valid: false,
    applied: false,
    affected: ['stages', 'pr'],
    granted_permissions: ['repository.read'],
    diagnostics: [
      {
        code: 'provider_required',
        severity: 'error',
        feature_id: 'connector',
        capability: 'source_host.pull_request',
        candidates: ['github-orders', 'gitlab-orders'],
        message: 'Choose one of the available providers.',
      },
    ],
    features: [
      {id: 'stages', order: 40, effective_state: 'blocked', ui_extension_ids: ['releases'], permissions: []},
      {id: 'repo', order: 10, effective_state: 'enabled', ui_extension_ids: [], permissions: ['repository.read']},
      {id: 'connector', order: 30, effective_state: 'enabled', ui_extension_ids: [], permissions: ['pull_request.write']},
    ],
  });
  assert.equal(parsed.supported, true);
  assert.equal(parsed.valid, false);
  assert.deepEqual(Array.from(parsed.affected), ['stages', 'pr']);
  assert.deepEqual(Array.from(parsed.features, f => f.id), ['repo', 'connector', 'stages']);

  const groups = m.providerGroupsForFeature(parsed.featureById.get('connector'), parsed.diagnostics);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].capability, 'source_host.pull_request');
  assert.deepEqual(Array.from(groups[0].candidates, c => c.id), ['github-orders', 'gitlab-orders']);
});

test('CASE-NERV-1263: computeExtensionSyncPlan enforces multi-owner AND rule and protects core/unknown extensions', () => {
  const m = loadModel();
  const cat = m.parseCatalog({
    contract_version: 1,
    features: [
      {id: 'stages', order: 40, effective_state: 'disabled', ui_extension_ids: ['releases']},
      {id: 'seats', order: 20, effective_state: 'enabled', ui_extension_ids: ['seats']},
      {id: 'core_guard', order: 50, effective_state: 'disabled', ui_extension_ids: ['settings', 'dashboard']},
      {id: 'uneval', order: 60, effective_state: 'unknown', ui_extension_ids: ['hub']},
      {id: 'shared_a', order: 70, effective_state: 'enabled', ui_extension_ids: ['shared_ext']},
      {id: 'shared_b', order: 80, effective_state: 'disabled', ui_extension_ids: ['shared_ext']},
    ],
  });
  const plan = m.computeExtensionSyncPlan(cat);
  const byId = Object.fromEntries(plan.map(p => [p.extensionId, p.enabled]));
  assert.equal(byId.releases, false, 'disabled stages disables releases extension');
  assert.equal(byId.seats, true, 'enabled seats keeps seats extension enabled');
  assert.equal(byId.shared_ext, false, 'multi-owner extension requires ALL owners enabled');
  assert.equal('settings' in byId, false, 'protected settings route must never be disabled');
  assert.equal('dashboard' in byId, false, 'protected dashboard route must never be disabled');
  assert.equal('hub' in byId, false, 'unknown/unevaluated feature must not alter existing menu');
});

test('CASE-NERV-1263: classifyError handles 404 unsupported, 401/403 auth, 409 conflict, and save failures with refetch', () => {
  const m = loadModel();
  assert.equal(m.classifyError({status: 404}).kind, 'unsupported');
  assert.equal(m.classifyError({status: 404}).shouldRefetch, false);
  assert.equal(m.classifyError({status: 401}).kind, 'unauthenticated');
  assert.equal(m.classifyError({status: 401}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 403}).kind, 'forbidden');
  assert.equal(m.classifyError({status: 403}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 409, code: 'revision_conflict'}).kind, 'conflict');
  assert.equal(m.classifyError({status: 409}).shouldRefetch, true);
  assert.equal(m.classifyError({status: 500}).kind, 'save_failed');
  assert.equal(m.classifyError({status: 500}).shouldRefetch, true);
});

test('CASE-NERV-1355 (Browser): /settings capabilities toggle sits top-right in packages/settings/bundle.css and syncs md-switch selected attribute/property across desktop & mobile', async (t) => {
  const http = require('node:http');
  const os = require('node:os');
  const {spawn} = require('node:child_process');
  const chromeCandidates = [
    process.env.CHROME_BIN,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ].filter(Boolean);
  const chromeBin = chromeCandidates.find((p) => fs.existsSync(p));
  if (!chromeBin) { t.skip('Chrome binary not available'); return; }

  const webappDir = path.resolve(__dirname, '../shell-ui/src/main/webapp');
  const html = `<!doctype html><html lang="ko"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<link rel="stylesheet" href="/console.css">
<link rel="stylesheet" href="/packages/settings/bundle.css">
<script type="module" src="/vendor/sayaya-ui.js"></script>
</head><body style="padding:16px;background:var(--md-sys-color-background);color:var(--md-sys-color-on-background);">
<section id="settings-capabilities-panel" class="flow-panel settings-capabilities-panel"><div id="cap-mount"></div></section>
<script>
window.t = (k, fb) => fb || k;
window.__capMode = "normal";
window.request = async () => {
  if (window.__capMode === "empty") {
    return { contract_version: 1, revision: "rev-0", zone: "secure", workspace_id: "nerv", mode: "workspace", granted_permissions: [], features: [] };
  }
  if (window.__capMode === "error") {
    throw Object.assign(new Error("forbidden"), { status: 403 });
  }
  return {
    contract_version: 1, revision: "rev-1", zone: "secure", workspace_id: "nerv", mode: "workspace",
    granted_permissions: ["repository.read", "pull_request.write"],
    features: [
      { id: "repo", version: "1.0.0", order: 10, configurable: true, effective_state: "enabled", desired_state: "enabled", permissions: ["repository.read"], title_key: "t.repo", summary_key: "s.repo" },
      { id: "stages", version: "1.0.0", order: 20, configurable: true, effective_state: "disabled", desired_state: "disabled", permissions: ["stage.write"], title_key: "t.stages", summary_key: "s.stages" },
      { id: "releases", version: "1.0.0", order: 30, configurable: true, effective_state: "blocked", desired_state: "enabled", permissions: ["release.write"], title_key: "t.releases", summary_key: "s.releases", reasons: [{ code: "missing_dep", severity: "error", message: "선행 기능이 비활성화되어 있습니다." }] }
    ]
  };
};
</script>
<script src="/js/20b-settings-capabilities-model.js"></script>
<script src="/js/20c-settings-capabilities-view.js"></script>
<script>
window.__mountCap = () => window.NervSettingsCapabilities.mount(
  document.getElementById("cap-mount"),
  { zone: "secure", workspaceId: "nerv", canManage: true }
);
window.addEventListener("load", () => { window.__mountCap(); });
</script></body></html>`;

  const MIME = {'.css': 'text/css; charset=utf-8', '.js': 'application/javascript; charset=utf-8', '.mjs': 'application/javascript; charset=utf-8', '.svg': 'image/svg+xml'};
  const server = http.createServer((req, res) => {
    const clean = decodeURIComponent((req.url || '/').split('?')[0]);
    if (clean === '/__cap-1355.html') { res.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'}); res.end(html); return; }
    const fp = path.join(webappDir, clean.replace(/^\/+/, ''));
    if (fp.startsWith(webappDir) && fs.existsSync(fp) && fs.statSync(fp).isFile()) {
      res.writeHead(200, {'Content-Type': MIME[path.extname(fp)] || 'application/octet-stream'});
      fs.createReadStream(fp).pipe(res);
      return;
    }
    res.writeHead(404); res.end();
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-cap-1355-'));
  const chrome = spawn(chromeBin, [
    '--headless=new', '--no-sandbox', '--disable-gpu', '--disable-crash-reporter',
    '--remote-debugging-port=0', `--user-data-dir=${userDataDir}`, 'about:blank',
  ], {stdio: ['ignore', 'pipe', 'pipe']});

  try {
    const wsUrl = await new Promise((resolve, reject) => {
      let buf = '';
      const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 12000);
      chrome.stderr.on('data', (d) => {
        buf += String(d);
        const m = buf.match(/DevTools listening on (ws:\/\/[^\s]+)/);
        if (m) { clearTimeout(timer); resolve(m[1]); }
      });
    });
    const targets = await (await fetch(wsUrl.replace('ws://', 'http://').replace(/\/devtools\/browser\/.*/, '/json/list'))).json();
    const ws = new WebSocket(targets[0].webSocketDebuggerUrl);
    await new Promise((r) => ws.addEventListener('open', r, {once: true}));
    let seq = 0;
    const pend = new Map();
    ws.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data));
      if (m.id && pend.has(m.id)) { pend.get(m.id)(m); pend.delete(m.id); }
    });
    const send = (method, params = {}) => new Promise((r) => { const id = ++seq; pend.set(id, r); ws.send(JSON.stringify({id, method, params})); });
    const evalJS = async (expression) => {
      const r = await send('Runtime.evaluate', {expression, awaitPromise: true, returnByValue: true});
      return r.result?.result?.value;
    };

    await send('Page.navigate', {url: `http://127.0.0.1:${port}/__cap-1355.html`});
    await new Promise((r) => setTimeout(r, 700));

    for (const vp of [
      {name: 'desktop-1440-dark', w: 1440, h: 900, scheme: 'dark', mobile: false, lang: 'ko'},
      {name: 'mobile-390-light', w: 390, h: 844, scheme: 'light', mobile: true, lang: 'en'},
    ]) {
      await send('Emulation.setDeviceMetricsOverride', {width: vp.w, height: vp.h, deviceScaleFactor: 2, mobile: vp.mobile});
      await send('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value: vp.scheme}]});
      await new Promise((r) => setTimeout(r, 150));

      const data = await evalJS(`(() => {
        document.documentElement.lang = ${JSON.stringify(vp.lang)};
        const card = document.querySelector('.settings-cap-card[data-feature-id="repo"]');
        const topStyle = getComputedStyle(card.querySelector('.settings-cap-card-top'));
        const titleRect = card.querySelector('.settings-cap-title-group').getBoundingClientRect();
        const swRepo = document.getElementById('settings-cap-toggle-repo');
        const swStages = document.getElementById('settings-cap-toggle-stages');
        const swReleases = document.getElementById('settings-cap-toggle-releases');
        const swRect = swRepo.getBoundingClientRect();
        swRepo.focus();
        return {
          overflow: document.documentElement.scrollWidth - window.innerWidth,
          topDisplay: topStyle.display,
          titleRight: Math.round(titleRect.right),
          titleTop: Math.round(titleRect.top),
          swLeft: Math.round(swRect.left),
          swTop: Math.round(swRect.top),
          focused: document.activeElement === swRepo,
          repo: {attr: swRepo.hasAttribute('selected'), prop: Boolean(swRepo.selected)},
          stages: {attr: swStages.hasAttribute('selected'), prop: Boolean(swStages.selected)},
          releases: {attr: swReleases.hasAttribute('selected'), prop: Boolean(swReleases.selected)},
        };
      })()`);

      assert.ok(data.overflow <= 1, `${vp.name}: horizontal overflow ${data.overflow}`);
      assert.equal(data.topDisplay, 'flex', `${vp.name}: .settings-cap-card-top must be flex`);
      assert.ok(data.swLeft >= data.titleRight - 2, `${vp.name}: toggle (${data.swLeft}) must sit to the right of title (${data.titleRight})`);
      assert.ok(Math.abs(data.swTop - data.titleTop) <= 12, `${vp.name}: toggle top (${data.swTop}) must align with header top (${data.titleTop})`);
      assert.equal(data.focused, true, `${vp.name}: keyboard focus on md-switch`);
      assert.deepEqual(data.repo, {attr: true, prop: true}, `${vp.name}: enabled feature switch must be ON`);
      assert.deepEqual(data.stages, {attr: false, prop: false}, `${vp.name}: disabled feature switch must be OFF`);
      assert.deepEqual(data.releases, {attr: true, prop: true}, `${vp.name}: desired_state=enabled blocked feature switch must reflect ON`);

      if (process.env.NERV_CAPTURE_DIR) {
        const shot = await send('Page.captureScreenshot', {format: 'png'});
        fs.writeFileSync(path.join(process.env.NERV_CAPTURE_DIR, `cap-1355-after-${vp.name}.png`), Buffer.from(shot.result.data, 'base64'));
      }
    }

    // Empty & Error states
    await evalJS(`(async () => { window.__capMode = 'empty'; window.__mountCap(); await new Promise(r => setTimeout(r, 150)); })()`);
    const emptyText = await evalJS(`document.getElementById('settings-cap-list')?.textContent || ''`);
    assert.ok(emptyText.length > 0, 'empty state message must render');

    await evalJS(`(async () => { window.__capMode = 'error'; window.__mountCap(); await new Promise(r => setTimeout(r, 150)); })()`);
    const errEl = await evalJS(`Boolean(document.querySelector('.settings-cap-alert'))`);
    assert.equal(errEl, true, 'error alert must render on 403');
    ws.close();
  } finally {
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    server.close();
    try { fs.rmSync(userDataDir, {recursive: true, force: true}); } catch {}
  }
});
