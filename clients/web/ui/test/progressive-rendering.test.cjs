'use strict';

// CASE-NERV-1376: Unit + Headless Chromium browser regression for progressive rendering
// (shell-first component mount, per-API streaming partial updates, isolated section errors,
// CLS-safe local skeletons, desktop 1440px & mobile 390px).
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const webappDir = path.join(uiRoot, 'shell-ui/src/main/webapp');
const i18nDir = path.join(uiRoot, 'shell-ui/src/main/i18n');
const modelSrc = fs.readFileSync(path.join(webappDir, 'js/15c-dashboard-model.js'), 'utf8');

function loadDashboardModel() {
  const sandbox = { globalThis: {} };
  vm.runInNewContext(modelSrc, sandbox);
  return sandbox.globalThis.NervDashboardModel;
}

test('CASE-NERV-1376: buildSectionSignatures tracks per-section pending loading flags independently', () => {
  const M = loadDashboardModel();
  assert.ok(M, 'NervDashboardModel must be exported');

  const baseArgs = {
    model: { work: [], actions: [], deployed: [], pipeline: [], owners: [] },
    list: false,
    filters: { type: '', seat_id: '', status: '' },
    incomplete: false,
    hasWorkloads: false,
    seatName: id => id,
    hasWorkMenu: true,
    hasReleasesMenu: true,
    label: k => k,
    lang: 'ko',
  };

  const allLoading = M.buildSectionSignatures({
    ...baseArgs,
    data: { errors: [], pending: ['agents', 'cases', 'routines', 'releases', 'inbox'] },
  });
  assert.equal(allLoading.workloadsLoading, true);
  assert.equal(allLoading.flowLoading, true);
  assert.equal(allLoading.actionsLoading, true);
  assert.equal(allLoading.releasesLoading, true);

  const onlyReleasesPending = M.buildSectionSignatures({
    ...baseArgs,
    data: { errors: [], pending: ['releases'] },
  });
  assert.equal(onlyReleasesPending.workloadsLoading, false);
  assert.equal(onlyReleasesPending.flowLoading, false);
  assert.equal(onlyReleasesPending.actionsLoading, true);
  assert.equal(onlyReleasesPending.releasesLoading, true);
  assert.notEqual(onlyReleasesPending.flowSig, allLoading.flowSig, 'flowSig must change when cases/routines settle');
  assert.equal(onlyReleasesPending.releasesSig, allLoading.releasesSig, 'releasesSig must stay stable while releases is still pending');

  const settled = M.buildSectionSignatures({
    ...baseArgs,
    data: { errors: [], pending: [] },
  });
  assert.equal(settled.workloadsLoading, false);
  assert.equal(settled.flowLoading, false);
  assert.equal(settled.actionsLoading, false);
  assert.equal(settled.releasesLoading, false);
  assert.notEqual(settled.releasesSig, onlyReleasesPending.releasesSig);
});

function resolveChrome() {
  const candidates = [
    process.env.CHROME_BIN,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/usr/bin/google-chrome',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return '';
}

function resolvePlaywright() {
  try { return require('playwright'); } catch (_) {}
  for (const home of [process.env.HOME, '/Users/sayaya'].filter(Boolean)) {
    const npxRoot = path.join(home, '.npm/_npx');
    if (fs.existsSync(npxRoot)) {
      for (const dir of fs.readdirSync(npxRoot)) {
        const cand = path.join(npxRoot, dir, 'node_modules/playwright');
        if (fs.existsSync(cand)) return require(cand);
      }
    }
  }
  return null;
}

test('CASE-NERV-1376 (Browser): dashboard mounts shell immediately, renders fast agents before slow cases/releases, isolates section errors on desktop & mobile', async (t) => {
  const pw = resolvePlaywright();
  if (!pw) {
    t.skip('playwright not installed in this environment');
    return;
  }
  const chromePath = resolveChrome();
  const browser = await pw.chromium.launch({
    headless: true,
    ...(chromePath ? { executablePath: chromePath } : {}),
  });

  const origin = 'http://127.0.0.1:19376';
  const captureDir = process.env.CAPTURE_DIR || '';

  async function runViewport({ width, height, tag }) {
    const context = await browser.newContext({
      locale: 'ko-KR',
      viewport: { width, height },
      hasTouch: width <= 720,
      reducedMotion: 'reduce',
    });
    const page = await context.newPage();
    page.setDefaultTimeout(12000);

    await page.addInitScript(() => {
      localStorage.setItem('nerv.theme', 'light');
      localStorage.setItem('nerv.lang', 'ko');
    });

    await page.routeWebSocket('**/api/stream?*', (ws) => {
      ws.onMessage(() => {
        ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} }));
      });
    });

    // Deferred gates so we can deterministically observe progressive partial rendering!
    let releaseCases;
    let releaseRoutines;
    let releaseReleases;
    const casesGate = new Promise(r => { releaseCases = r; });
    const routinesGate = new Promise(r => { releaseRoutines = r; });
    const releasesGate = new Promise(r => { releaseReleases = r; });

    await page.route('**/*', async (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== origin) return route.abort();
      const send = (json, status = 200) => route.fulfill({ status, json });

      if (u.pathname === '/auth/options') return send({});
      if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1376' });
      if (u.pathname === '/api/menus') {
        return send({
          zone: 'secure',
          role: 'admin',
          manager: true,
          can_operate: true,
          workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
          workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
          menus: [
            { id: 'dashboard', path: '/dashboard', title: '대시보드' },
            { id: 'agents', path: '/agents', title: '에이전트' },
            { id: 'work', path: '/work', title: '업무' },
            { id: 'releases', path: '/releases', title: '릴리즈' },
          ],
        });
      }
      if (u.pathname === '/api/agents') {
        // Fast endpoint (~20ms)
        return send({
          zone: 'secure',
          workspace_id: 'ws-nerv',
          agents: [],
          active_runs: [],
          companion_workloads: [{
            seat_id: 'dev-fast',
            display_name: 'Fast Dev',
            delegate: 'codex',
            model: 'gpt-5',
            status: 'running',
            cases_count_24h: 2,
            routines_count_24h: 0,
            current_work: [{ kind: 'case', id: 'CASE-FAST', title: '먼저 도착한 컴패니언 작업', status: 'running' }],
            recent_work: [],
            upcoming_work: [],
          }],
        });
      }
      if (u.pathname === '/api/cases') {
        await casesGate;
        const nowIso = new Date().toISOString();
        return send({
          cases: [{
            case_id: 'CASE-FAST',
            goal: '먼저 도착한 컴패니언 작업',
            state: 'cell_running',
            zone: 'secure',
            workspace_id: 'ws-nerv',
            assigned_seat: 'dev-fast',
            created_at: nowIso,
            updated_at: nowIso,
            active_runs: [{
              run_id: 'RUN-FAST-1',
              case_id: 'CASE-FAST',
              seat_id: 'dev-fast',
              started_at: nowIso,
              updated_at: nowIso,
            }],
          }],
          seats: { 'dev-fast': { seat_id: 'dev-fast', display_name: 'Fast Dev' } },
        });
      }
      if (u.pathname === '/api/routines/runs') {
        await routinesGate;
        return send({ routines: [], runs: [], seats: [] });
      }
      if (u.pathname === '/api/releases') {
        await releasesGate;
        // Simulate isolated releases failure while other sections succeed
        return send({ error: 'upstream_timeout' }, 500);
      }
      if (u.pathname === '/api/seats') return send({ seats: [], active_runs: [] });
      if (u.pathname.startsWith('/api/')) return send({});
      if (u.pathname.startsWith('/i18n/')) {
        const f = path.join(i18nDir, path.basename(u.pathname));
        if (fs.existsSync(f)) return route.fulfill({ path: f });
      }
      if (u.pathname === '/shell/shell.nocache.js') {
        return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.start();' });
      }
      const file = path.join(webappDir, u.pathname);
      if (u.pathname !== '/' && fs.existsSync(file) && fs.statSync(file).isFile()) {
        return route.fulfill({ path: file });
      }
      if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
        return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
      }
      return route.fulfill({ path: path.join(webappDir, 'index.html') });
    });

    try {
      await page.goto(origin + '/dashboard', { waitUntil: 'load' });
      await page.waitForFunction(() => {
        const b = document.getElementById('connect');
        return Boolean(b && !b.disabled && window.NervDashboardModel);
      }, { timeout: 8000 });
      await page.evaluate(() => {
        const tok = document.getElementById('token');
        if (tok) {
          tok.value = 'dev-token';
          tok.dispatchEvent(new Event('input', { bubbles: true }));
        }
        document.getElementById('login-form')?.requestSubmit();
      });

      // Phase 1: Fast /api/agents MUST render real companion row WHILE /api/cases & /api/releases are STILL pending!
      await page.waitForSelector('tr[data-seat-workload="dev-fast"]', { timeout: 8000 });
      const midState = await page.evaluate(() => {
        const rel = document.querySelector('.dash-releases');
        const flow = document.querySelector('.dash-flow');
        const sync = document.getElementById('dash-sync');
        return {
          hasFastWorkload: Boolean(document.querySelector('tr[data-seat-workload="dev-fast"]')),
          releasesStillLoading: rel?.dataset?.dashLoading === 'true',
          releasesHasSkeleton: Boolean(rel?.querySelector('.dash-section-skeleton')),
          flowStillLoading: flow?.dataset?.dashLoading === 'true',
          syncText: sync?.textContent || '',
        };
      });
      assert.equal(midState.hasFastWorkload, true, `[${tag}] fast agents section must render before slow APIs resolve`);
      assert.equal(midState.releasesStillLoading, true, `[${tag}] slow releases section must still be in local loading state`);
      assert.equal(midState.releasesHasSkeleton, true, `[${tag}] slow releases section must display local skeleton`);
      assert.equal(midState.flowStillLoading, true, `[${tag}] slow flow section must still be in local loading state`);

      if (captureDir) {
        await page.screenshot({ path: path.join(captureDir, `prog-1376-mid-${tag}.png`) });
      }

      // Phase 2: Settle remaining APIs (cases + routines succeed, releases returns 500)
      releaseCases();
      releaseRoutines();
      releaseReleases();

      await page.waitForFunction(() => {
        const flow = document.querySelector('.dash-flow');
        const rel = document.querySelector('.dash-releases');
        return flow && flow.dataset.dashLoading !== 'true' && rel && rel.dataset.dashLoading !== 'true';
      }, { timeout: 8000 });

      const finalState = await page.evaluate(() => {
        const rel = document.querySelector('.dash-releases');
        const runKpi = document.querySelector('.dash-kpi[data-flow="running"] .dash-kpi-count');
        return {
          hasFastWorkload: Boolean(document.querySelector('tr[data-seat-workload="dev-fast"]')),
          runningCount: runKpi?.textContent?.trim() || '',
          releasesHasInlineRetry: Boolean(rel?.querySelector('.dash-inline-retry')),
          overflowPx: Math.max(0, document.documentElement.scrollWidth - window.innerWidth),
        };
      });
      assert.equal(finalState.hasFastWorkload, true, `[${tag}] workloads must remain intact after releases 500`);
      assert.equal(finalState.runningCount, '1', `[${tag}] flow running KPI must update to 1 after cases settles`);
      assert.equal(finalState.releasesHasInlineRetry, true, `[${tag}] failed releases section must show isolated inline retry button`);
      assert.ok(finalState.overflowPx <= 1, `[${tag}] horizontal overflow detected: ${finalState.overflowPx}px`);

      if (captureDir) {
        await page.screenshot({ path: path.join(captureDir, `prog-1376-final-${tag}.png`) });
      }
    } finally {
      await context.close();
    }
  }

  try {
    await runViewport({ width: 1440, height: 900, tag: 'desktop-1440' });
    await runViewport({ width: 390, height: 844, tag: 'mobile-390' });
  } finally {
    await browser.close();
  }
});
