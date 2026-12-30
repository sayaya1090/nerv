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
  t.signal?.addEventListener('abort', () => { browser.close().catch(() => {}); });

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
        const flow = document.querySelector('.dash-flow, .dash-signal-strip');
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
        const flow = document.querySelector('.dash-flow, .dash-signal-strip');
        const rel = document.querySelector('.dash-releases');
        return flow && flow.dataset.dashLoading !== 'true' && rel && rel.dataset.dashLoading !== 'true';
      }, { timeout: 8000 });

      const finalState = await page.evaluate(() => {
        const rel = document.querySelector('.dash-releases');
        const runKpi = document.querySelector('.dash-kpi[data-flow="running"] .dash-kpi-count, .dash-signal-item[data-signal="running"] .dash-signal-count');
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
      releaseCases?.();
      releaseRoutines?.();
      releaseReleases?.();
      await page.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {});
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

test('CASE-NERV-1376 (Browser): /work progressive streaming, /releases·/companions·/inbox shell-first mount, fast route switch & workspace switch race guards (desktop & mobile)', async (t) => {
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
  t.signal?.addEventListener('abort', () => { browser.close().catch(() => {}); });

  const origin = 'http://127.0.0.1:19377';

  async function runOtherScreensAndRace({ width, height, tag }) {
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

    let workCasesGate = null;
    let releaseWorkCases = null;
    let workHistoryGate = null;
    let releaseWorkHistory = null;
    let slowReleasesGate = null;
    let releaseSlowReleases = null;
    let slowSeatsGate = null;
    let releaseSlowSeats = null;
    let slowInboxGate = null;
    let releaseSlowInbox = null;
    let wsAAgentsGate = null;
    let releaseWsAAgents = null;

    const resetWorkGates = () => {
      workCasesGate = new Promise(r => { releaseWorkCases = r; });
      workHistoryGate = new Promise(r => { releaseWorkHistory = r; });
    };
    resetWorkGates();

    await page.route('**/*', async (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== origin) return route.abort().catch(() => {});
      const send = (json, status = 200) => route.fulfill({ status, json }).catch(() => {});
      const wsParam = u.searchParams.get('workspace_id') || route.request().headers()['x-nerv-workspace'] || 'ws-a';

      if (u.pathname === '/auth/options') return send({});
      if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1376-2' });
      if (u.pathname === '/api/menus') {
        return send({
          zone: 'secure',
          role: 'admin',
          manager: true,
          can_operate: true,
          workspace: { workspace_id: wsParam, name: wsParam, role: 'admin' },
          workspaces: [
            { workspace_id: 'ws-a', name: 'ws-a' },
            { workspace_id: 'ws-b', name: 'ws-b' },
          ],
          menus: [
            { id: 'dashboard', path: '/dashboard', title: '대시보드' },
            { id: 'cases', path: '/work', title: '업무' },
            { id: 'releases', path: '/releases', title: '릴리즈' },
            { id: 'seats', path: '/companions', title: '컴패니언' },
            { id: 'inbox', path: '/inbox', title: '결정 수신함' },
            { id: 'agents', path: '/agents', title: '에이전트' },
          ],
        });
      }
      if (u.pathname === '/api/cases') {
        const g = workCasesGate; workCasesGate = null;
        if (g) await g;
        const nowIso = new Date().toISOString();
        return send({
          zone: 'secure',
          workspace_id: wsParam,
          cases: [{
            case_id: 'CASE-W1',
            goal: '선도착 업무 케이스',
            state: 'cell_running',
            zone: 'secure',
            workspace_id: wsParam,
            assigned_seat: 'dev-1',
            created_at: nowIso,
            updated_at: nowIso,
          }],
          seats: { 'dev-1': { seat_id: 'dev-1', display_name: 'Dev 1' } },
        });
      }
      if (u.pathname === '/api/work') {
        const g = workHistoryGate; workHistoryGate = null;
        if (g) await g;
        const nowIso = new Date().toISOString();
        const nextIso = new Date(Date.now() + 3600000).toISOString();
        return send({
          zone: 'secure',
          workspace_id: wsParam,
          items: [
            { type: 'case', id: 'CASE-W1', title: '선도착 업무 케이스', seat_id: 'dev-1', status: 'cell_running', created_at: nowIso },
            { type: 'routine', id: 'RT-SLOW-1', title: '후도착 정기 루틴', seat_id: 'dev-1', status: 'scheduled', next_run_at: nextIso },
          ],
          routines: [{
            id: 'RT-SLOW-1',
            routine_id: 'RT-SLOW-1',
            title: '후도착 정기 루틴',
            seat_id: 'dev-1',
            enabled: true,
            last_status: 'idle',
            next_run_at: nextIso,
          }],
          runs: [],
          seat_names: { 'dev-1': 'Dev 1' },
        });
      }
      if (u.pathname === '/api/releases') {
        const g = slowReleasesGate; slowReleasesGate = null;
        if (g) await g;
        return send({ zone: 'secure', workspace_id: wsParam, releases: [] });
      }
      if (u.pathname === '/api/seats') {
        const g = slowSeatsGate; slowSeatsGate = null;
        if (g) await g;
        return send({ zone: 'secure', workspace_id: wsParam, seats: [], active_runs: [] });
      }
      if (u.pathname === '/api/inbox') {
        const g = slowInboxGate; slowInboxGate = null;
        if (g) await g;
        return send({ zone: 'secure', workspace_id: wsParam, items: [] });
      }
      if (u.pathname === '/api/agents') {
        if (wsParam === 'ws-a' && wsAAgentsGate) {
          const g = wsAAgentsGate; wsAAgentsGate = null;
          await g;
        }
        const sid = wsParam === 'ws-b' ? 'dev-fresh-ws-b' : 'dev-stale-ws-a';
        return send({
          zone: 'secure',
          workspace_id: wsParam,
          agents: [],
          active_runs: [],
          companion_workloads: [{
            seat_id: sid,
            display_name: sid,
            delegate: 'codex',
            model: 'gpt-5',
            status: 'idle',
            current_work: [],
            recent_work: [],
            upcoming_work: [],
          }],
        });
      }
      if (u.pathname === '/api/routines/runs') return send({ routines: [], runs: [], seats: [] });
      if (u.pathname.startsWith('/api/')) return send({});
      if (u.pathname.startsWith('/i18n/')) {
        const f = path.join(i18nDir, path.basename(u.pathname));
        if (fs.existsSync(f)) return route.fulfill({ path: f });
      }
      if (u.pathname === '/shell/shell.nocache.js') {
        return route.fulfill({
          contentType: 'application/javascript',
          body: [
            'window.NervConsole && window.NervConsole.register("cases", function(){});',
            'window.NervConsole && window.NervConsole.register("releases", function(){ const v=document.getElementById("nerv-view"); if(v) v.innerHTML="<section data-rendered=\\"releases\\">Releases Ready</section>"; });',
            'window.NervConsole && window.NervConsole.register("seats", function(){ const v=document.getElementById("nerv-view"); if(v) v.innerHTML="<section data-rendered=\\"seats\\">Companions Ready</section>"; });',
            'window.NervConsole && window.NervConsole.register("inbox", function(){ const v=document.getElementById("nerv-view"); if(v) v.innerHTML="<section data-rendered=\\"inbox\\">Inbox Ready</section>"; });',
            'window.NervConsole && window.NervConsole.start();'
          ].join('\n'),
        });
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
      // Login directly on /work so /work progressive streaming runs on entry
      await page.goto(origin + '/work', { waitUntil: 'load' });
      await page.waitForFunction(() => {
        const b = document.getElementById('connect');
        return Boolean(b && !b.disabled && window.NervConsole);
      }, { timeout: 8000 });
      await page.evaluate(() => {
        const tok = document.getElementById('token');
        if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
        document.getElementById('login-form')?.requestSubmit();
      });

      // 1. /work shell-first mount BEFORE either /api/cases or /api/work resolves
      await page.waitForSelector('.work-view-host [data-work-loading="true"]', { timeout: 8000 });
      // Release /api/cases first -> case row must render WHILE /api/work is still pending
      releaseWorkCases();
      await page.waitForSelector('.work-card[data-work-card-key="case:CASE-W1"]', { timeout: 8000 });
      const workMid = await page.evaluate(() => ({
        hasCase: Boolean(document.querySelector('.work-card[data-work-card-key="case:CASE-W1"]')),
        stillPartialLoading: Boolean(document.querySelector('[data-work-loading-partial="true"]')),
      }));
      assert.equal(workMid.hasCase, true, `[${tag}] /work must render arrived cases before /api/work finishes`);
      assert.equal(workMid.stillPartialLoading, true, `[${tag}] /work must show partial loading indicator while /api/work is pending`);

      // Release /api/work -> routine appears and partial loading clears
      releaseWorkHistory();
      await page.waitForSelector('.work-card[data-work-card-key="routine:RT-SLOW-1"]', { timeout: 8000 });
      await page.waitForFunction(() => !document.querySelector('[data-work-loading-partial="true"]'), { timeout: 5000 });
      workCasesGate = null;
      workHistoryGate = null;

      // 2. /releases, /companions, /inbox shell-first immediate mount while API is delayed
      slowReleasesGate = new Promise(r => { releaseSlowReleases = r; });
      await page.evaluate(() => { window.NervConsole.go('/releases'); });
      await page.waitForSelector('[data-progressive-shell="releases"] [data-shell-region="releases-list"]', { timeout: 5000 });
      releaseSlowReleases();
      await page.waitForSelector('[data-rendered="releases"]', { timeout: 5000 });
      slowReleasesGate = null;

      slowSeatsGate = new Promise(r => { releaseSlowSeats = r; });
      await page.evaluate(() => { window.NervConsole.go('/companions'); });
      await page.waitForSelector('[data-progressive-shell="seats"] [data-shell-region="companions-workloads"]', { timeout: 5000 });
      releaseSlowSeats();
      await page.waitForSelector('[data-rendered="seats"]', { timeout: 5000 });
      slowSeatsGate = null;

      // Reopening the same list replaces the native view with a new shell.
      // An unchanged payload must still bring the interactive view back.
      slowSeatsGate = new Promise(r => { releaseSlowSeats = r; });
      await page.evaluate(() => { window.NervConsole.go('/companions'); });
      await page.waitForSelector('[data-progressive-shell="seats"]', { timeout: 5000 });
      releaseSlowSeats();
      await page.waitForSelector('[data-rendered="seats"]', { timeout: 5000 });
      slowSeatsGate = null;

      slowInboxGate = new Promise(r => { releaseSlowInbox = r; });
      await page.evaluate(() => { window.NervConsole.go('/inbox'); });
      await page.waitForSelector('[data-progressive-shell="inbox"] [data-shell-region="inbox-decisions"]', { timeout: 5000 });
      releaseSlowInbox();
      await page.waitForSelector('[data-rendered="inbox"]', { timeout: 5000 });
      slowInboxGate = null;

      // 3. Fast route switch race guard: start slow /dashboard -> switch to /work -> late /dashboard settles -> must NOT overwrite /work
      wsAAgentsGate = new Promise(r => { releaseWsAAgents = r; });
      await page.evaluate(() => { window.NervConsole.go('/dashboard'); });
      await page.waitForSelector('.dash', { timeout: 5000 });
      await page.evaluate(() => { window.NervConsole.go('/work'); });
      await page.waitForSelector('.work-card[data-work-card-key="case:CASE-W1"]', { timeout: 5000 });
      // Now resolve the stale /dashboard /api/agents response!
      releaseWsAAgents();
      await page.waitForTimeout(150);
      const afterFastSwitch = await page.evaluate(() => ({
        screen: document.getElementById('nerv-view')?.dataset?.screen || '',
        hasWorkCard: Boolean(document.querySelector('.work-card[data-work-card-key="case:CASE-W1"]')),
        hasDash: Boolean(document.querySelector('.dash')),
      }));
      assert.equal(afterFastSwitch.hasWorkCard, true, `[${tag}] stale /dashboard response must not overwrite /work`);
      assert.equal(afterFastSwitch.hasDash, false, `[${tag}] stale /dashboard DOM must not appear on /work`);

      // 4. Workspace switch (epoch) race guard: slow ws-a /dashboard -> switch workspace to ws-b -> late ws-a settles -> ws-b stays intact
      wsAAgentsGate = new Promise(r => { releaseWsAAgents = r; });
      await page.evaluate(() => { window.NervConsole.go('/dashboard'); });
      await page.waitForSelector('.dash', { timeout: 5000 });
      await page.evaluate(() => {
        history.pushState(null, '', '/dashboard?ws=ws-b');
        window.dispatchEvent(new PopStateEvent('popstate'));
      });
      await page.waitForSelector('tr[data-seat-workload="dev-fresh-ws-b"]', { timeout: 5000 });
      // Resolve stale ws-a /api/agents late
      releaseWsAAgents();
      await page.waitForTimeout(250);
      const afterWsSwitch = await page.evaluate(() => ({
        hasFreshWsB: Boolean(document.querySelector('tr[data-seat-workload="dev-fresh-ws-b"]')),
        hasStaleWsA: Boolean(document.querySelector('tr[data-seat-workload="dev-stale-ws-a"]')),
        overflowPx: Math.max(0, document.documentElement.scrollWidth - window.innerWidth),
      }));
      assert.equal(afterWsSwitch.hasFreshWsB, true, `[${tag}] ws-b workload must remain rendered`);
      assert.equal(afterWsSwitch.hasStaleWsA, false, `[${tag}] stale ws-a response must never overwrite ws-b`);
      assert.ok(afterWsSwitch.overflowPx <= 1, `[${tag}] horizontal overflow detected: ${afterWsSwitch.overflowPx}px`);
    } finally {
      releaseWorkCases?.();
      releaseWorkHistory?.();
      releaseSlowReleases?.();
      releaseSlowSeats?.();
      releaseSlowInbox?.();
      releaseWsAAgents?.();
      await page.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {});
      await context.close();
    }
  }

  try {
    await runOtherScreensAndRace({ width: 1440, height: 900, tag: 'desktop-1440' });
    await runOtherScreensAndRace({ width: 390, height: 844, tag: 'mobile-390' });
  } finally {
    await browser.close();
  }
});

test('CASE-NERV-1376 (Browser): /releases, /companions, /inbox independent per-region updates, isolated 500 errors, and individual Retry (desktop 1440px & mobile 390px)', async (t) => {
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
  t.signal?.addEventListener('abort', () => { browser.close().catch(() => {}); });

  const origin = 'http://127.0.0.1:19378';

  async function verifyThreeRoutes({ width, height, tag }) {
    const context = await browser.newContext({
      locale: 'ko-KR',
      viewport: { width, height },
      hasTouch: width <= 720,
      reducedMotion: 'reduce',
    });
    const page = await context.newPage();
    page.setDefaultTimeout(10000);

    await page.addInitScript(() => {
      localStorage.setItem('nerv.theme', 'light');
      localStorage.setItem('nerv.lang', 'ko');
    });
    await page.routeWebSocket('**/api/stream?*', (ws) => {
      ws.onMessage(() => {
        ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} }));
      });
    });

    const summaryReads = new Set();
    const counts = { releases: 0, cases: 0, seats: 0, agents: 0, inbox: 0 };
    let failCasesOnce = false;
    let failAgentsOnce = false;
    let casesGate = null, releaseCases = null;
    let agentsGate = null, releaseAgents = null;

    await page.route('**/*', async (route) => {
      const u = new URL(route.request().url());
      if (u.searchParams.get('view') === 'summary') {
        const board = u.searchParams.get('board') === '1';
        if (board || ['/api/cases', '/api/seats'].includes(u.pathname)) summaryReads.add(u.pathname);
      }
      if (u.origin !== origin) return route.abort().catch(() => {});
      const send = (json, status = 200) => route.fulfill({ status, json }).catch(() => {});

      if (u.pathname === '/auth/options') return send({});
      if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1376-3' });
      if (u.pathname === '/api/menus') {
        return send({
          zone: 'secure', role: 'admin', manager: true, can_operate: true,
          workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
          workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
          menus: [
            { id: 'dashboard', path: '/dashboard', title: '대시보드' },
            { id: 'releases', path: '/releases', title: '릴리즈' },
            { id: 'seats', path: '/companions', title: '컴패니언' },
            { id: 'inbox', path: '/inbox', title: '결정 수신함' },
            { id: 'cases', path: '/work', title: '업무' },
          ],
        });
      }
      if (u.pathname === '/api/releases') {
        counts.releases++;
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          releases: [{ release: { release_id: 'REL-FAST-1', version: 'v0.10.109', state: 'testing' } }],
        });
      }
      if (u.pathname === '/api/cases') {
        counts.cases++;
        const g = casesGate; casesGate = null;
        if (g) await g;
        if (failCasesOnce) {
          failCasesOnce = false;
          return send({ error: 'cases_500' }, 500);
        }
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          cases: [{ case_id: 'CASE-RET-1', goal: '재시도로 복구된 케이스', state: 'cell_running' }],
          seats: {},
        });
      }
      if (u.pathname === '/api/seats') {
        counts.seats++;
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          seats: [{ seat_id: 'dev-fast-1', display_name: 'Fast Companion', delegate: 'codex' }],
          active_runs: [],
        });
      }
      if (u.pathname === '/api/agents') {
        counts.agents++;
        const g = agentsGate; agentsGate = null;
        if (g) await g;
        if (failAgentsOnce) {
          failAgentsOnce = false;
          return send({ error: 'agents_500' }, 500);
        }
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          agents: [], active_runs: [],
          companion_workloads: [{ seat_id: 'dev-fast-1', display_name: 'Fast Companion', status: 'running' }],
        });
      }
      if (u.pathname === '/api/inbox') {
        counts.inbox++;
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          items: [{ decision_id: 'DEC-FAST-1', case_id: 'CASE-RET-1', headline: '빠르게 도착한 승인 요청' }],
        });
      }
      if (u.pathname.startsWith('/api/')) return send({});
      if (u.pathname.startsWith('/i18n/')) {
        const f = path.join(i18nDir, path.basename(u.pathname));
        if (fs.existsSync(f)) return route.fulfill({ path: f }).catch(() => {});
      }
      if (u.pathname === '/shell/shell.nocache.js') {
        return route.fulfill({
          contentType: 'application/javascript',
          body: 'window.NervConsole && window.NervConsole.start();',
        }).catch(() => {});
      }
      const file = path.join(webappDir, u.pathname);
      if (u.pathname !== '/' && fs.existsSync(file) && fs.statSync(file).isFile()) {
        return route.fulfill({ path: file }).catch(() => {});
      }
      if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
        return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' }).catch(() => {});
      }
      return route.fulfill({ path: path.join(webappDir, 'index.html') }).catch(() => {});
    });

    try {
      await page.goto(origin + '/dashboard', { waitUntil: 'load' });
      await page.waitForFunction(() => {
        const b = document.getElementById('connect');
        return Boolean(b && !b.disabled && window.NervConsole);
      }, { timeout: 8000 });
      await page.evaluate(() => {
        const tok = document.getElementById('token');
        if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
        document.getElementById('login-form')?.requestSubmit();
      });
      await page.waitForSelector('.dash', { timeout: 8000 });

      // A) /releases: fast releases-list renders while slow releases-dependencies is loading -> fails 500 -> individual retry recovers ONLY releases-dependencies
      failCasesOnce = true;
      casesGate = new Promise(r => { releaseCases = r; });
      const relBefore = counts.releases;
      await page.evaluate(() => { window.NervConsole.go('/releases'); });
      await page.waitForSelector('[data-shell-region="releases-list"] [data-prog-item-id="REL-FAST-1"]', { timeout: 5000 });
      const relMid = await page.evaluate(() => ({
        listReady: document.querySelector('[data-shell-region="releases-list"]')?.dataset?.regionState,
        depLoading: document.querySelector('[data-shell-region="releases-dependencies"]')?.dataset?.dashLoading,
        relHref: document.querySelector('[data-shell-region="releases-list"] [data-prog-item-id="REL-FAST-1"]')?.getAttribute('href'),
      }));
      assert.equal(relMid.listReady, 'ready', `[${tag}] /releases fast region must be ready before slow region`);
      assert.equal(relMid.depLoading, 'true', `[${tag}] /releases slow region must remain loading`);
      assert.match(relMid.relHref || '', /\/releases\/REL-FAST-1/, `[${tag}] /releases fast item link must be interactive`);
      releaseCases();
      await page.waitForSelector('[data-region-retry="releases-dependencies"]', { timeout: 5000 });
      assert.equal(await page.locator('[data-shell-region="releases-list"] [data-prog-item-id="REL-FAST-1"]').count(), 1, `[${tag}] fast region must remain intact on sibling 500`);
      const relCountBeforeRetry = counts.releases;
      await page.locator('[data-region-retry="releases-dependencies"]').click();
      await page.waitForSelector('[data-shell-region="releases-dependencies"] [data-prog-item-id="CASE-RET-1"]', { timeout: 5000 });
      assert.equal(counts.releases, relCountBeforeRetry, `[${tag}] retrying releases-dependencies must NOT re-fetch releases-list`);
      assert.ok(counts.releases > relBefore);

      // B) /companions: fast companions-list renders while slow companions-workloads fails 500 -> individual retry recovers ONLY companions-workloads
      failAgentsOnce = true;
      agentsGate = new Promise(r => { releaseAgents = r; });
      await page.evaluate(() => { window.NervConsole.go('/companions'); });
      await page.waitForSelector('[data-shell-region="companions-list"] [data-prog-item-id="dev-fast-1"]', { timeout: 5000 });
      assert.equal(
        await page.evaluate(() => document.querySelector('[data-shell-region="companions-workloads"]')?.dataset?.dashLoading),
        'true',
        `[${tag}] /companions workloads region must still be loading while list is ready`
      );
      releaseAgents();
      await page.waitForSelector('[data-region-retry="companions-workloads"]', { timeout: 5000 });
      const seatsBeforeRetry = counts.seats;
      await page.locator('[data-region-retry="companions-workloads"]').click();
      await page.waitForSelector('[data-shell-region="companions-workloads"] [data-prog-item-id="wl:dev-fast-1"]', { timeout: 5000 });
      assert.equal(counts.seats, seatsBeforeRetry, `[${tag}] retrying companions-workloads must NOT re-fetch companions-list`);

      // C) /inbox: fast inbox-decisions renders while slow inbox-cases fails 500 -> individual retry recovers ONLY inbox-cases
      failCasesOnce = true;
      casesGate = new Promise(r => { releaseCases = r; });
      await page.evaluate(() => { window.NervConsole.go('/inbox'); });
      await page.waitForSelector('[data-shell-region="inbox-decisions"] [data-prog-item-id="DEC-FAST-1"]', { timeout: 5000 });
      assert.equal(
        await page.evaluate(() => document.querySelector('[data-shell-region="inbox-cases"]')?.dataset?.dashLoading),
        'true',
        `[${tag}] /inbox cases region must still be loading while decisions is ready`
      );
      releaseCases();
      await page.waitForSelector('[data-region-retry="inbox-cases"]', { timeout: 5000 });
      const inboxBeforeRetry = counts.inbox;
      await page.locator('[data-region-retry="inbox-cases"]').click();
      await page.waitForSelector('[data-shell-region="inbox-cases"] [data-prog-item-id="CASE-RET-1"]', { timeout: 5000 });
      assert.equal(counts.inbox, inboxBeforeRetry, `[${tag}] retrying inbox-cases must NOT re-fetch inbox-decisions`);
      for (const path of ['/api/releases', '/api/cases', '/api/seats', '/api/agents', '/api/inbox']) {
        assert.ok(summaryReads.has(path), `[${tag}] progressive route missing summary request for ${path}`);
      }

      const overflowPx = await page.evaluate(() => Math.max(0, document.documentElement.scrollWidth - window.innerWidth));
      assert.ok(overflowPx <= 1, `[${tag}] horizontal overflow detected: ${overflowPx}px`);
    } finally {
      releaseCases?.();
      releaseAgents?.();
      await page.unrouteAll({ behavior: 'ignoreErrors' }).catch(() => {});
      await context.close();
    }
  }

  try {
    await verifyThreeRoutes({ width: 1440, height: 900, tag: 'desktop-1440' });
    await verifyThreeRoutes({ width: 390, height: 844, tag: 'mobile-390' });
  } finally {
    await browser.close();
  }
});
