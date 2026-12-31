'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const os = require('node:os');
const { spawn } = require('node:child_process');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const cssDir = path.join(webappDir, 'css');
const pkgDir = path.join(webappDir, 'packages');

function findChrome() {
  const candidates = [
    process.env.CHROME_BIN,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/usr/bin/chromium',
    '/usr/bin/google-chrome',
  ].filter(Boolean);
  for (const c of candidates) {
    if (fs.existsSync(c)) return c;
  }
  return null;
}

test('CASE-NERV-1395: shared .form-grid & MD3 field bounds live in core console.css, and release milestone/stage CSS lives in releases bundle', () => {
  const consoleCss = fs.readFileSync(path.join(webappDir, 'console.css'), 'utf8');
  const settingsPkgCss = fs.readFileSync(path.join(pkgDir, 'settings/bundle.css'), 'utf8');
  const casesPkgCss = fs.readFileSync(path.join(pkgDir, 'cases/bundle.css'), 'utf8');
  const releasesPkgCss = fs.readFileSync(path.join(pkgDir, 'releases/bundle.css'), 'utf8');
  const graphsCss = fs.readFileSync(path.join(cssDir, '10-graphs-and-matrix.css'), 'utf8');
  const drawersCss = fs.readFileSync(path.join(cssDir, '18-domain-hubs-and-drawers.css'), 'utf8');
  const workCss = fs.readFileSync(path.join(cssDir, '23-work.css'), 'utf8');
  const modalJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java'),
    'utf8'
  );

  // 1. Core console.css owns cross-screen .form-grid, .form-actions, #local-login, and MD3 select/field width bounds
  assert.match(consoleCss, /\.form-grid\s*\{[^}]*display:\s*grid;/s, 'core console.css must define .form-grid');
  assert.match(consoleCss, /\.form-grid\s+\.form-span-full\s*\{[^}]*grid-column:\s*1\s*\/\s*-1;/s);
  assert.match(consoleCss, /#local-login:not\(\[hidden\]\)\s*\{[^}]*display:\s*grid;/s, 'core console.css must define #local-login layout');
  assert.match(consoleCss, /#local-login\s+md-outlined-text-field:not\(\[hidden\]\)\s*\{[^}]*display:\s*block;[^}]*width:\s*100%;/s, 'core console.css must style #local-login text fields full-width block');
  assert.doesNotMatch(casesPkgCss, /#local-login:not\(\[hidden\]\)/, 'packages/cases/bundle.css must not trap #local-login');
  assert.doesNotMatch(settingsPkgCss, /^\.form-grid\s*\{/m, 'packages/settings/bundle.css must not own cross-screen .form-grid');

  // 2. Releases bundle owns .proj-form-grid & milestone MD3 overrides (not trapped in cases bundle)
  assert.match(releasesPkgCss, /\.proj-form-grid\s*\{[^}]*display:\s*grid;/s, 'packages/releases/bundle.css must define .proj-form-grid');
  assert.match(releasesPkgCss, /md-outlined-text-field\.ms-owner-input[\s\S]*?height:\s*auto;/, 'packages/releases/bundle.css must override md-outlined-text-field.ms-owner-input height');
  assert.match(releasesPkgCss, /md-outlined-select\.ms-owner-input[\s\S]*?height:\s*auto;/, 'packages/releases/bundle.css must override md-outlined-select.ms-owner-input height');
  assert.doesNotMatch(casesPkgCss, /^\.proj-form-grid\s*\{/m, 'packages/cases/bundle.css must not trap .proj-form-grid');
  assert.doesNotMatch(casesPkgCss, /md-outlined-text-field\.ms-owner-input/, 'packages/cases/bundle.css must not trap release milestone MD3 overrides');

  // 2b. CASE-NERV-1444: Releases bundle owns .rel-tabs-bar, compact .rel-tabs, and .rel-tab-count (not trapped in cases bundle)
  assert.match(releasesPkgCss, /\.rel-tabs-bar\s*\{[^}]*grid-column:\s*1\s*\/\s*-1;[^}]*display:\s*flex;/s, 'packages/releases/bundle.css must define .rel-tabs-bar full-width flex row');
  assert.match(releasesPkgCss, /\.rel-tabs\s*\{[^}]*flex:\s*0\s+1\s+auto;/s, 'packages/releases/bundle.css must keep desktop .rel-tabs compact');
  assert.match(releasesPkgCss, /\.rel-tab-count\s*\{/, 'packages/releases/bundle.css must define .rel-tab-count');
  assert.doesNotMatch(casesPkgCss, /^\.rel-tabs-bar\s*\{/m, 'packages/cases/bundle.css must not trap .rel-tabs-bar');
  assert.doesNotMatch(casesPkgCss, /^\.rel-tab-count\s*\{/m, 'packages/cases/bundle.css must not trap .rel-tab-count');

  // 3. Legacy 24-26px native input rules in 10-graphs-and-matrix.css never match MD3 web components
  assert.match(graphsCss, /\.ms-owner-input:not\(md-outlined-text-field\):not\(md-outlined-select\)\s*\{/);
  assert.match(graphsCss, /\.ms-chk-add:not\(md-outlined-text-field\)\s*\{/);
  assert.match(graphsCss, /\.proj-chk-edit:not\(md-outlined-text-field\)\s*\{/);

  // 4. Toolbar inbox badge uses defined --nerv-amber token instead of undefined --nerv-tone-warn
  assert.doesNotMatch(drawersCss, /--nerv-tone-warn/, '18-domain-hubs-and-drawers.css must not reference undefined --nerv-tone-warn');
  assert.match(drawersCss, /\.inbox-drawer-badge\.has-pending\s*\{[^}]*var\(--nerv-amber/s);

  // 5. Work create button uses NERV HUD sharp corner token (not full pill)
  assert.match(workCss, /\.work-create-menu summary\s*\{[^}]*border-radius:\s*var\(--md-sys-shape-corner-small/s);

  // 6. MilestoneDetailModal explicitly sets initial value on stage md-outlined-select
  assert.match(modalJava, /setFieldValue\(stSel,\s*stageId\s*==\s*null\s*\?\s*""\s*:\s*stageId\)/);
});

test('CASE-NERV-1395 (Browser): cold-load .form-grid, release milestone fields, settings mobile cards, and toolbar alignment on desktop 1440px & mobile 390px', async (t) => {
  const chromeBin = findChrome();
  if (!chromeBin) {
    t.skip('Chrome binary not available');
    return;
  }

  const server = http.createServer((req, res) => {
    const clean = new URL(req.url, 'http://127.0.0.1').pathname;
    if (clean === '/console.css' || clean === '/packages/releases/bundle.css' || clean === '/packages/settings/bundle.css') {
      res.writeHead(200, { 'Content-Type': 'text/css; charset=utf-8' });
      fs.createReadStream(path.join(webappDir, clean.slice(1))).pipe(res);
      return;
    }
    if (clean === '/cold-releases.html') {
      // Loads ONLY console.css + packages/releases/bundle.css (NO settings or cases bundle!)
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(`<!doctype html>
<html lang="ko" color-theme="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <link rel="stylesheet" href="/packages/releases/bundle.css" />
  <style>
    md-outlined-text-field, md-outlined-select { display: inline-flex; align-items: center; min-height: 44px; padding: 8px 12px; border: 1px solid var(--md-sys-color-outline); box-sizing: border-box; color: var(--md-sys-color-on-surface); }
  </style>
</head>
<body style="margin:0;padding:16px;background:var(--md-sys-color-surface);color:var(--md-sys-color-on-surface);">
  <header class="toolbar">
    <button id="inbox-drawer-toggle" class="inbox-drawer-toggle has-pending" type="button">결재 <span id="inbox-badge" class="inbox-drawer-badge has-pending">5</span></button>
  </header>
  <div id="shared-fg" class="form-grid">
    <md-outlined-text-field id="fg-a">Field A</md-outlined-text-field>
    <md-outlined-text-field id="fg-b">Field B</md-outlined-text-field>
  </div>
  <div id="stage-fg" class="proj-form-grid" style="margin-top:16px;">
    <md-outlined-text-field id="pf-a">Stage A</md-outlined-text-field>
    <md-outlined-text-field id="pf-b">Stage B</md-outlined-text-field>
  </div>
  <div class="ms-owner-row" style="margin-top:16px;max-width:260px;">
    <md-outlined-text-field id="ms-owner" class="ms-owner-input" value="orders-api">orders-api</md-outlined-text-field>
  </div>
  <div class="lineage-bar" style="margin-top:12px;">
    <span>GitHub #142</span><span>→</span><span>GitHub PR #148</span><span>→</span><span>CASE-11</span><span>→</span><span>v1.8.0 (release/v1.8.0)</span>
  </div>
</body>
</html>`);
      return;
    }
    if (clean === '/cold-settings.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(`<!doctype html>
<html lang="ko" color-theme="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <link rel="stylesheet" href="/console.css" />
  <link rel="stylesheet" href="/packages/settings/bundle.css" />
  <style>
    md-outlined-select { display: inline-flex; align-items: center; min-height: 44px; padding: 8px 12px; border: 1px solid var(--md-sys-color-outline); box-sizing: border-box; overflow: hidden; text-overflow: ellipsis; }
    md-switch { display: inline-block; width: 52px; height: 32px; background: var(--md-sys-color-primary); border-radius: 16px; flex: 0 0 auto; }
  </style>
</head>
<body style="margin:0;padding:12px;background:var(--md-sys-color-surface);color:var(--md-sys-color-on-surface);">
  <div class="settings-cap-list">
    <div id="cap-card" class="settings-cap-card">
      <div class="settings-cap-card-top">
        <div class="settings-cap-title-group"><strong>외부 커넥터 (GitHub / GitLab)</strong></div>
        <md-switch id="cap-switch" selected></md-switch>
      </div>
      <div class="settings-cap-providers">
        <md-outlined-select id="cap-sel">GitHub (acme/very-long-repository-name-orders-service) (github-orders-provider)</md-outlined-select>
      </div>
    </div>
  </div>
</body>
</html>`);
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const port = server.address().port;
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-1395-'));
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

  const wsUrl = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('Chrome DevTools timeout')), 12000);
    chrome.stderr.on('data', (chunk) => {
      const m = String(chunk).match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve(m[1]); }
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
      const p = pend.get(m.id);
      pend.delete(m.id);
      m.error ? p.reject(new Error(m.error.message)) : p.resolve(m.result);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const id = ++seq;
      pend.set(id, { resolve, reject });
      ws.send(JSON.stringify(sessionId ? { id, method, params, sessionId } : { id, method, params }));
    });
  const evalJs = async (sessionId, expression) => {
    const r = await send('Runtime.evaluate', { returnByValue: true, awaitPromise: true, expression }, sessionId);
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.text || 'eval error');
    return r.result.value;
  };
  const waitReady = async (sessionId) => {
    for (let i = 0; i < 40; i++) {
      const ok = await evalJs(sessionId, `document.readyState === 'complete' && document.styleSheets.length >= 2`);
      if (ok) return;
      await new Promise((r) => setTimeout(r, 50));
    }
  };

  try {
    // 1. Cold-load releases page (Desktop 1440px & Mobile 390px)
    const { targetId } = await send('Target.createTarget', { url: `http://127.0.0.1:${port}/cold-releases.html` });
    const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true });
    await send('Page.enable', {}, sessionId);
    await send('Runtime.enable', {}, sessionId);
    await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false }, sessionId);
    await waitReady(sessionId);

    const deskRel = await evalJs(sessionId, `(() => {
      const fg = getComputedStyle(document.getElementById('shared-fg'));
      const pf = getComputedStyle(document.getElementById('stage-fg'));
      const ownerRect = document.getElementById('ms-owner').getBoundingClientRect();
      const badgeBg = getComputedStyle(document.getElementById('inbox-badge')).backgroundColor;
      const toggleH = Math.round(document.getElementById('inbox-drawer-toggle').getBoundingClientRect().height);
      const aTop = Math.round(document.getElementById('fg-a').getBoundingClientRect().top);
      const bTop = Math.round(document.getElementById('fg-b').getBoundingClientRect().top);
      const paTop = Math.round(document.getElementById('pf-a').getBoundingClientRect().top);
      const pbTop = Math.round(document.getElementById('pf-b').getBoundingClientRect().top);
      return { fgDisplay: fg.display, pfDisplay: pf.display, aTop, bTop, paTop, pbTop, ownerH: Math.round(ownerRect.height), badgeBg, toggleH };
    })()`);
    assert.equal(deskRel.fgDisplay, 'grid', 'cold-load .form-grid must render as grid without settings bundle');
    assert.equal(deskRel.pfDisplay, 'grid', 'cold-load .proj-form-grid must render as grid without cases bundle');
    assert.equal(deskRel.aTop, deskRel.bTop, 'same-group .form-grid fields align on same row on desktop');
    assert.equal(deskRel.paTop, deskRel.pbTop, 'same-group .proj-form-grid fields align on same row on desktop');
    assert.ok(deskRel.ownerH >= 36, `md-outlined-text-field.ms-owner-input must not be crushed to 26px (got ${deskRel.ownerH}px)`);
    assert.notEqual(deskRel.badgeBg, 'rgba(0, 0, 0, 0)', 'pending inbox badge must have visible background');
    assert.equal(deskRel.toggleH, 44, 'inbox drawer toggle matches 44px toolbar control height');

    // Mobile 390px lineage bar overflow check
    await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true }, sessionId);
    await new Promise((r) => setTimeout(r, 120));
    const mobRel = await evalJs(sessionId, `({ overflow: document.documentElement.scrollWidth - window.innerWidth })`);
    assert.ok(mobRel.overflow <= 1, `mobile cold-releases horizontal overflow <= 1px (got ${mobRel.overflow})`);

    // 2. Cold-load settings page on Mobile 390px
    await send('Page.navigate', { url: `http://127.0.0.1:${port}/cold-settings.html` }, sessionId);
    await waitReady(sessionId);
    const mobSet = await evalJs(sessionId, `(() => {
      const card = document.getElementById('cap-card').getBoundingClientRect();
      const sw = document.getElementById('cap-switch').getBoundingClientRect();
      const sel = document.getElementById('cap-sel').getBoundingClientRect();
      return {
        overflow: document.documentElement.scrollWidth - window.innerWidth,
        cardRight: Math.round(card.right),
        swRight: Math.round(sw.right),
        selRight: Math.round(sel.right),
      };
    })()`);
    assert.ok(mobSet.overflow <= 1, `mobile settings horizontal overflow <= 1px (got ${mobSet.overflow})`);
    assert.ok(mobSet.cardRight <= 390, `settings card stays within 390px viewport (got ${mobSet.cardRight})`);
    assert.ok(mobSet.swRight <= 390, `md-switch toggle stays visible within 390px viewport (got ${mobSet.swRight})`);
    assert.ok(mobSet.selRight <= 390, `provider md-outlined-select stays within 390px viewport (got ${mobSet.selRight})`);
  } finally {
    ws.close();
    chrome.kill('SIGKILL');
    await new Promise((r) => chrome.once('exit', r));
    server.close();
    try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch {}
  }
});

test('CASE-NERV-1395: 5 lazy feature packages cross-reference audit & console-wide MD3 initial value binding guards', () => {
  const assembleSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/assemble-assets.mjs'), 'utf8');
  const manifest = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/manifest.json'), 'utf8'));
  const coreCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  const casesBundle = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/cases/bundle.css'), 'utf8');
  const settingsBundle = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/settings/bundle.css'), 'utf8');
  const releasesBundle = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/releases/bundle.css'), 'utf8');
  const viewJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'), 'utf8');
  const settingsJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  const modalJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java'), 'utf8');
  const panelEngine = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');

  // 1. All 5 lazy feature packages exist in assemble-assets.mjs and manifest.json
  for (const pkg of ['releases', 'cases', 'settings', 'projects', 'onboarding']) {
    assert.ok(assembleSrc.includes(pkg), `assemble-assets.mjs must declare package ${pkg}`);
    assert.ok(manifest.packages && manifest.packages[pkg], `packages/manifest.json must declare ${pkg}`);
  }

  // 2. Shared form-grid is in core console.css (not isolated in settings) and release/stage form rules are in releases bundle (not isolated in cases)
  assert.match(coreCss, /\.form-grid\s*\{[^}]*display:\s*grid;/s, 'core console.css must provide shared .form-grid');
  assert.doesNotMatch(settingsBundle, /^\.form-grid\s*\{/m, 'settings lazy bundle must not trap shared .form-grid');
  assert.match(releasesBundle, /\.proj-form-grid\s*\{[^}]*display:\s*grid;/s, 'releases bundle must provide .proj-form-grid');
  assert.match(releasesBundle, /md-outlined-text-field\.ms-owner-input/, 'releases bundle must provide MD3 ms-owner-input override');
  assert.doesNotMatch(casesBundle, /^\.proj-form-grid\s*\{/m, 'cases lazy bundle must not trap .proj-form-grid');
  assert.doesNotMatch(casesBundle, /md-outlined-text-field\.ms-owner-input/, 'cases lazy bundle must not trap ms-owner-input override');

  // 3. Console-wide MD3 initial value binding guards (Java View + Settings + MilestoneDetailModal + JS panel engine)
  assert.match(viewJava, /field\.setAttribute\("value",\s*safe\)/, 'View.setFieldValue must sync both JS property and HTML attribute');
  assert.match(viewJava, /"MD-SWITCH"\.equalsIgnoreCase\(el\.tagName\)/, 'View.setChecked must sync selected property/attribute on md-switch');
  assert.match(settingsJava, /if\s*\(selected\)\s*setFieldValue\(select,\s*val\)/, 'Settings.appendOption must sync selected initial value');
  assert.match(modalJava, /setFieldValue\(stSel,\s*stageId/, 'MilestoneDetailModal must bind stSel initial stageId');
  assert.match(panelEngine, /function syncMd3InitialValues\(/, '02-core-panel-engine.js must run syncMd3InitialValues on commitPanels');

  // 4. Exhaustive 5-lazy-bundle CSS class cross-reference audit (all exclusive classes + regression ratchet)
  const coreClasses = new Set([...coreCss.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)].map(m => m[1]));
  const mods = ['cases-ui', 'releases-ui', 'settings-ui', 'seats-ui', 'hub-ui', 'inbox-ui', 'cost-ui', 'agents-ui'];
  const moduleSources = {};
  const walkJava = (d, out = []) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, e.name);
      if (e.isDirectory()) walkJava(p, out);
      else if (e.name.endsWith('.java')) out.push({ path: p, src: fs.readFileSync(p, 'utf8') });
    }
    return out;
  };
  for (const mod of mods) {
    const modDir = path.join(uiRoot, mod, 'src/main/java');
    if (!fs.existsSync(modDir)) continue;
    moduleSources[mod] = walkJava(modDir).map(x => x.src).join('\n');
  }
  const pkgOwners = {
    releases: ['releases-ui'],
    cases: ['cases-ui'],
    settings: ['settings-ui'],
    projects: ['releases-ui', 'settings-ui'],
    onboarding: []
  };
  // Baseline ratchet caps for legacy cross-module references (must never grow; shared form/release primitives must be 0)
  // Note: cases cap includes 37-case-project-settings.css moved into packages/cases/bundle.css in CASE-493/494 (743f4853).
  const legacyCrossRefCap = { onboarding: 0, releases: 4, projects: 7, settings: 39, cases: 85 };
  const sharedFormPrimitives = ['form-grid', 'form-span-full', 'form-span-2', 'proj-form-grid', 'ms-modal-dialog', 'ms-owner-input', 'ms-chk-add', 'proj-chk-edit', 'rel-step-input', 'rel-step-stage'];
  let totalExclusiveClasses = 0;
  for (const pkg of ['releases', 'cases', 'settings', 'projects', 'onboarding']) {
    const cssFile = path.join(uiRoot, 'shell-ui/src/main/webapp/packages', pkg, 'bundle.css');
    assert.ok(fs.existsSync(cssFile), `lazy bundle ${pkg}/bundle.css must exist`);
    const pkgCss = fs.readFileSync(cssFile, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const exclusive = [...new Set([...pkgCss.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)].map(m => m[1]))]
      .filter(c => !coreClasses.has(c) && !/^(is-|has-|md-|fa-)/.test(c));
    totalExclusiveClasses += exclusive.length;
    for (const cls of sharedFormPrimitives) {
      if (exclusive.includes(cls) && (pkg !== 'releases' || cls.startsWith('form-'))) {
        assert.fail(`Shared layout/form class .${cls} must not be trapped solely in lazy bundle "${pkg}"`);
      }
    }
    const crossRefs = [];
    for (const c of exclusive) {
      const re = new RegExp(`["\\s.]${c.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}["\\s.]`);
      const usedIn = mods.filter(m => !pkgOwners[pkg].includes(m) && re.test(moduleSources[m] || ''));
      if (usedIn.length) crossRefs.push({ cls: c, usedIn });
    }
    assert.ok(
      crossRefs.length <= legacyCrossRefCap[pkg],
      `Lazy bundle "${pkg}" cross-module class leak grew: ${crossRefs.length} > cap ${legacyCrossRefCap[pkg]} (${crossRefs.slice(0, 5).map(x => x.cls).join(', ')})`
    );
  }
  assert.ok(totalExclusiveClasses >= 700, `Expected >=700 total exclusive classes audited across 5 bundles (got ${totalExclusiveClasses})`);

  // 5. Console-wide MD3 initial value binding audit (all md-outlined-text-field, md-outlined-select, md-switch in Java UI)
  const casesJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
  assert.match(casesJava, /select\.appendChild\(opt\);\s*if\s*\(selected\)\s*setFieldValue\(select,\s*val\);/, 'Cases.appendSelectOption must sync selected initial value');
  let auditedFiles = 0;
  const unsyncedSelectFiles = [];
  for (const mod of ['ui-components', ...mods]) {
    const modDir = path.join(uiRoot, mod, 'src/main/java');
    if (!fs.existsSync(modDir)) continue;
    for (const { path: fp, src } of walkJava(modDir)) {
      const hasMd3 = /md-outlined-text-field|md-outlined-select|md-switch/.test(src);
      if (!hasMd3) continue;
      auditedFiles++;
      const hasSelect = /md-outlined-select/.test(src);
      if (hasSelect && src.includes('"selected"') && !/setFieldValue|setAttribute\("value"|appendOption\(|appendSelectOption\(|selectField\(|policySelect\(/.test(src)) {
        unsyncedSelectFiles.push(path.relative(uiRoot, fp));
      }
    }
  }
  assert.ok(auditedFiles >= 30, `Expected >=30 Java UI files with MD3 controls audited (got ${auditedFiles})`);
  assert.deepEqual(unsyncedSelectFiles, [], `All md-outlined-select files with selected options must sync initial value (unsynced: ${unsyncedSelectFiles.join(', ')})`);
});

test('CASE-NERV-1454: #nerv-view[data-screen="cost"] and .scheduler-grid are bundled in core console.css, not trapped in lazy settings bundle', () => {
  const uiRoot = path.resolve(__dirname, '..');
  const coreCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  const settingsLazyCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/settings/bundle.css'), 'utf8');

  assert.match(coreCss, /#nerv-view\[data-screen="cost"\]\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\);/s,
    'core console.css must define #nerv-view[data-screen="cost"] full-width grid');
  assert.match(coreCss, /\.scheduler-grid\s*\{[^}]*display:\s*grid;[^}]*grid-template-columns:\s*repeat\(auto-fit,/s,
    'core console.css must define .scheduler-grid responsive multi-column grid');
  assert.doesNotMatch(settingsLazyCss, /\.scheduler-grid\s*\{/,
    '.scheduler-grid must not be trapped in lazy packages/settings/bundle.css');
});
