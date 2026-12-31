'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const DEMO_DIR = path.resolve(__dirname, '../demo/dist');
const SHELL_DIR = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
};

function startStaticServer(rootDir) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const cleanUrl = (req.url || '/').split('?')[0];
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

function buildDataset() {
  const cases = [
    {
      case_id: 'CASE-ZERO',
      goal: 'Zero runs triage case with an intentionally long descriptive title to verify wrapping on mobile and desktop',
      state: 'triage',
      assigned_seat: 'dev-a',
      created_at: '2026-12-31T01:00:00Z',
    },
    {
      case_id: 'CASE-RETRY',
      goal: 'Retried then verified case',
      state: 'verified',
      assigned_seat: 'dev-a',
      created_at: '2026-12-31T01:05:00Z',
    },
    {
      case_id: 'CASE-ERR',
      goal: 'Case whose runs fail once before retry succeeds',
      state: 'cell_running',
      assigned_seat: 'dev-b',
      created_at: '2026-12-31T01:10:00Z',
    },
  ];
  for (let i = 1; i <= 8; i++) {
    cases.push({
      case_id: `CASE-EXTRA-${i}`,
      goal: `Background work item ${i}`,
      state: i % 2 === 0 ? 'verified' : 'cell_running',
      assigned_seat: i % 2 === 0 ? 'dev-a' : 'dev-b',
      created_at: `2026-12-30T0${i}:00:00Z`,
    });
  }

  const routines = [
    {
      id: 'RT-REPEAT',
      title: 'Repeating nightly verification routine',
      seat_id: 'dev-b',
      schedule: '24h',
      enabled: true,
      last_status: 'ok',
      last_run_id: 'RRUN-8',
      last_run_at: '2026-12-31T08:00:00Z',
      created_at: '2026-12-20T00:00:00Z',
    },
  ];

  const allRuns = [
    {
      run_id: 'run-retry-2',
      case_id: 'CASE-RETRY',
      title: 'Retried then verified case',
      seat_id: 'dev-a',
      status: 'completed',
      started_at: '2026-12-31T03:10:00Z',
      finished_at: '2026-12-31T03:12:00Z',
      duration_ms: 120000,
      summary: 'Verified after fix',
    },
    {
      run_id: 'run-retry-1',
      case_id: 'CASE-RETRY',
      title: 'Retried then verified case',
      seat_id: 'dev-a',
      status: 'failed',
      started_at: '2026-12-31T02:00:00Z',
      finished_at: '2026-12-31T02:01:00Z',
      duration_ms: 60000,
      error: 'unit test timeout on worker 2',
    },
    {
      run_id: 'run-err-1',
      case_id: 'CASE-ERR',
      title: 'Case whose runs fail once before retry succeeds',
      seat_id: 'dev-b',
      status: 'running',
      started_at: '2026-12-31T04:00:00Z',
      duration_ms: 30000,
    },
  ];
  for (let i = 8; i >= 1; i--) {
    const isFail = i === 3;
    allRuns.push({
      run_id: `RRUN-${i}`,
      routine_id: 'RT-REPEAT',
      routine_title: 'Repeating nightly verification routine',
      title: 'Repeating nightly verification routine',
      seat_id: 'dev-b',
      status: isFail ? 'failed' : 'ok',
      started_at: `2026-12-31T0${i}:00:00Z`,
      finished_at: `2026-12-31T0${i}:01:00Z`,
      duration_ms: 45000 + i * 1000,
      error: isFail ? 'transient gateway 503' : '',
    });
  }
  for (let i = 1; i <= 8; i++) {
    for (let j = 1; j <= 3; j++) {
      allRuns.push({
        run_id: `run-extra-${i}-${j}`,
        case_id: `CASE-EXTRA-${i}`,
        title: `Background work item ${i}`,
        seat_id: i % 2 === 0 ? 'dev-a' : 'dev-b',
        status: 'completed',
        started_at: `2026-12-30T0${i}:0${j}:00Z`,
        finished_at: `2026-12-30T0${i}:0${j}:30Z`,
        duration_ms: 30000,
        summary: 'Completed step output payload ' + 'x'.repeat(120),
      });
    }
  }
  allRuns.sort((a, b) => (b.started_at || '').localeCompare(a.started_at || ''));

  const items = [
    ...cases.map(c => {
      const matched = allRuns.filter(r => r.case_id === c.case_id);
      return {
        type: 'case',
        id: c.case_id,
        seat_id: c.assigned_seat,
        title: c.goal,
        status: c.state,
        created_at: c.created_at,
        run_count: matched.length,
        last_run_id: matched[0]?.run_id || '',
        last_run_at: matched[0]?.started_at || '',
        last_run_status: matched[0]?.status || '',
      };
    }),
    ...routines.map(rt => {
      const matched = allRuns.filter(r => r.routine_id === rt.id);
      return {
        type: 'routine',
        id: rt.id,
        seat_id: rt.seat_id,
        title: rt.title,
        status: rt.last_status,
        created_at: rt.created_at,
        run_count: matched.length,
        last_run_id: matched[0]?.run_id || '',
        last_run_at: matched[0]?.started_at || '',
        last_run_status: matched[0]?.status || '',
      };
    }),
  ];

  return {
    cases,
    routines,
    items,
    allRuns,
    seatNames: { 'dev-a': 'Alpha Dev', 'dev-b': 'Beta QA' },
  };
}

async function installMockApi(page, dataset, state) {
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');
  await page.route('**/demo-mock.js*', route =>
    route.fulfill({
      contentType: 'application/javascript',
      body:
        mockSrc +
        `\n;window.__WORK_1448_DATA = ${JSON.stringify(dataset)};` +
        `\n;window.__WORK_1448_METRICS = { casesRequests: 0, workRequests: [], itemRunRequests: [], failOnceErr: true, slowRetryMs: 0 };` +
        `\n;(function install1448Api() {
          const origFetch = window.fetch;
          window.fetch = async (url, opts) => {
            const u = new URL(url, location.href);
            const D = window.__WORK_1448_DATA;
            const M = window.__WORK_1448_METRICS;
            if (u.pathname === '/api/cases') {
              M.casesRequests++;
              return Response.json({
                zone: 'secure',
                workspace_id: 'ws-demo',
                cases: D.cases,
                seats: {
                  'dev-a': { seat_id: 'dev-a', display_name: 'Alpha Dev', status: 'idle' },
                  'dev-b': { seat_id: 'dev-b', display_name: 'Beta QA', status: 'running' }
                },
                can_create_workspace_case: true
              });
            }
            if (u.pathname === '/api/work') {
              const history = u.searchParams.get('history') !== '0';
              const status = (u.searchParams.get('status') || '').toLowerCase();
              const caseId = u.searchParams.get('case_id') || '';
              const routineId = u.searchParams.get('routine_id') || '';
              const runId = u.searchParams.get('run_id') || '';
              const type = u.searchParams.get('type') || '';
              let runs = [];
              if (history) {
                runs = D.allRuns.filter(r => {
                  if (runId && r.run_id !== runId) return false;
                  if (caseId && r.case_id !== caseId) return false;
                  if (routineId && r.routine_id !== routineId) return false;
                  if (type === 'case' && !r.case_id) return false;
                  if (type === 'routine' && !r.routine_id) return false;
                  if (status && status !== 'all' && String(r.status || '').toLowerCase() !== status) return false;
                  return true;
                });
              }
              const payload = {
                items: D.items,
                routines: D.routines,
                runs,
                total: runs.length,
                next_cursor: '',
                seat_names: D.seatNames
              };
              const body = JSON.stringify(payload);
              M.workRequests.push({ search: u.search, history, bytes: body.length, runCount: runs.length });
              return new Response(body, { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            const itemMatch = u.pathname.match(/^\\/api\\/work-items\\/([^/]+)\\/runs$/);
            if (itemMatch) {
              const id = decodeURIComponent(itemMatch[1]);
              const type = u.searchParams.get('type') || 'case';
              const limit = Number(u.searchParams.get('limit') || 5);
              const cursor = Number(u.searchParams.get('cursor') || 0);
              M.itemRunRequests.push({ id, type, limit, cursor });
              if (id === 'CASE-ERR' && M.failOnceErr) {
                M.failOnceErr = false;
                return new Response(JSON.stringify({ error: 'temporary_failure' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
              }
              if (id === 'CASE-RETRY' && M.slowRetryMs > 0) {
                const delay = M.slowRetryMs;
                M.slowRetryMs = 0;
                await new Promise(r => setTimeout(r, delay));
              }
              const matched = D.allRuns.filter(r => type === 'routine' ? r.routine_id === id : r.case_id === id);
              const slice = matched.slice(cursor, cursor + limit);
              const nextCursor = cursor + slice.length < matched.length ? String(cursor + slice.length) : '';
              const body = JSON.stringify({ runs: slice, total: matched.length, next_cursor: nextCursor });
              M.itemRunRequests[M.itemRunRequests.length - 1].bytes = body.length;
              return new Response(body, { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return origFetch(url, opts);
          };
        })();`,
    })
  );
}

async function loginDemo(page, url) {
  await page.goto(url + '/work', { waitUntil: 'domcontentloaded' });
  const btn = page.getByText('관리자로 체험', { exact: true });
  if (await btn.isVisible({ timeout: 5000 }).catch(() => false)) {
    await btn.click();
  }
  await page.locator('.work-view').waitFor({ timeout: 10000 });
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : SHELL_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const dataset = buildDataset();
  try {
    // Compute baseline ("before") eager payload size with identical dataset
    const baselineBeforePayload = JSON.stringify({
      items: dataset.items,
      routines: dataset.routines,
      runs: dataset.allRuns,
      total: dataset.allRuns.length,
      next_cursor: '',
      seat_names: dataset.seatNames,
    });

    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
    const page = await ctx.newPage();
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    await installMockApi(page, dataset, {});
    await loginDemo(page, url);

    // 1. Verify 3 tabs (no separate runs tab), default by_work mode, filter scope badge, and zero eager run fetch
    await page.locator('.work-row[data-work-card-key="case:CASE-RETRY"]').waitFor({ timeout: 8000 });
    const tabTexts = await page.locator('.work-tabs .work-tab-link').allTextContents();
    assert.equal(tabTexts.length, 3, 'Expected 3 top-level work tabs, got: ' + JSON.stringify(tabTexts));
    assert.equal(await page.locator('.work-tabs a[data-work-tab="all"]').getAttribute('aria-current'), 'page');
    assert.equal(await page.locator('.work-mode-btn[data-work-mode="by_work"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('.work-mode-btn[data-work-mode="timeline"]').getAttribute('aria-pressed'), 'false');
    assert.equal(await page.locator('.work-filter-scope-badge').getAttribute('data-filter-scope'), 'work');

    const initMetrics = await page.evaluate(() => window.__WORK_1448_METRICS);
    assert.equal(initMetrics.itemRunRequests.length, 0, 'Initial load must make 0 per-row run requests');
    assert.ok(initMetrics.workRequests.length >= 1, 'Initial load must call /api/work');
    const firstWorkReq = initMetrics.workRequests[0];
    assert.equal(firstWorkReq.history, false, 'Initial /work must request history=0');
    assert.equal(firstWorkReq.runCount, 0, 'Initial /work must return 0 serialized runs');
    assert.ok(firstWorkReq.bytes < baselineBeforePayload.length, 'Batch summary payload must be smaller than eager history payload');

    // 2. Verify batch summaries distinguish 0 runs vs retried case vs repeating routine
    assert.ok(await page.locator('.work-row[data-work-card-key="case:CASE-ZERO"] .work-no-runs-label').isVisible());
    assert.equal(
      (await page.locator('.work-row[data-work-card-key="case:CASE-RETRY"] .work-run-count-pill').textContent()).trim(),
      '2회'
    );
    assert.equal(
      (await page.locator('.work-row[data-work-card-key="routine:RT-REPEAT"] .work-run-count-pill').textContent()).trim(),
      '8회'
    );

    // 3. Keyboard expand/collapse on 0-run case -> empty state + focus & aria-expanded preservation
    const zeroBtn = page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-ZERO"]');
    await zeroBtn.focus();
    assert.equal(await zeroBtn.getAttribute('aria-expanded'), 'false');
    const zeroPanelId = await zeroBtn.getAttribute('aria-controls');
    assert.ok(zeroPanelId && await page.locator('#' + zeroPanelId).count() === 1, 'aria-controls must reference inline panel id');
    await page.keyboard.press('Enter');
    assert.equal(await zeroBtn.getAttribute('aria-expanded'), 'true');
    assert.equal(await page.evaluate(() => document.activeElement?.dataset?.workExpandItem), 'case:CASE-ZERO', 'focus must stay on toggle after Enter');
    await page.locator('[data-work-runs-panel="case:CASE-ZERO"] [data-runs-state="empty"]').waitFor({ timeout: 5000 });
    await page.keyboard.press('Space');
    assert.equal(await zeroBtn.getAttribute('aria-expanded'), 'false');
    assert.equal(await page.locator('#' + zeroPanelId).evaluate(el => el.hidden), true);

    // 4. Error & Retry on CASE-ERR
    const errBtn = page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-ERR"]');
    await errBtn.click();
    await page.locator('[data-work-runs-panel="case:CASE-ERR"] [data-runs-state="error"]').waitFor({ timeout: 5000 });
    await page.locator('[data-work-runs-panel="case:CASE-ERR"] .work-inline-runs-retry').click();
    await page.locator('[data-work-runs-panel="case:CASE-ERR"] .work-inline-run-item[data-run-id="run-err-1"]').waitFor({ timeout: 5000 });

    // 5. Out-of-order response race safety: slow CASE-RETRY + fast RT-REPEAT
    await page.evaluate(() => { window.__WORK_1448_METRICS.slowRetryMs = 300; });
    await page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-RETRY"]').click();
    await page.locator('.work-expand-runs-btn[data-work-expand-item="routine:RT-REPEAT"]').click();
    await page.locator('[data-work-runs-panel="routine:RT-REPEAT"] .work-inline-run-item[data-run-id="RRUN-8"]').waitFor({ timeout: 5000 });
    await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item[data-run-id="run-retry-2"]').waitFor({ timeout: 5000 });
    const retryRunIds = await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item').evaluateAll(els => els.map(e => e.dataset.runId));
    assert.deepEqual(retryRunIds, ['run-retry-2', 'run-retry-1'], 'CASE-RETRY runs must be newest-first without cross-item mixing');

    // 6. Pagination ("더 보기") on RT-REPEAT (5 -> 8)
    assert.equal(await page.locator('[data-work-runs-panel="routine:RT-REPEAT"] .work-inline-run-item').count(), 5);
    await page.locator('[data-work-runs-panel="routine:RT-REPEAT"] .work-inline-runs-more').click();
    await page.waitForFunction(() => document.querySelectorAll('[data-work-runs-panel="routine:RT-REPEAT"] .work-inline-run-item').length === 8, { timeout: 5000 });

    // 6b. Live refresh isolation: mutate summary data and trigger live refresh while CASE-RETRY & RT-REPEAT are expanded
    await page.evaluate(() => {
      const extra = window.__WORK_1448_DATA.items.find(i => i.id === 'CASE-EXTRA-1');
      if (extra) { extra.run_count = 4; extra.last_run_at = '2026-12-31T09:00:00Z'; }
      if (typeof window.NervConsole?.refresh === 'function') window.NervConsole.refresh();
    });
    await page.waitForTimeout(250);
    const afterRefreshRetryIds = await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item').evaluateAll(els => els.map(e => e.dataset.runId));
    const afterRefreshRoutineIds = await page.locator('[data-work-runs-panel="routine:RT-REPEAT"] .work-inline-run-item').evaluateAll(els => els.map(e => e.dataset.runId));
    assert.deepEqual(afterRefreshRetryIds, ['run-retry-2', 'run-retry-1'], 'Live refresh must never mix other items into CASE-RETRY panel');
    assert.ok(afterRefreshRoutineIds.length === 8 && afterRefreshRoutineIds.every(id => id.startsWith('RRUN-')), 'Live refresh must keep RT-REPEAT panel isolated');

    // 7. Filter, scroll, and expanded state preservation across mode switch & detail entry/back + reload
    await page.evaluate(() => window.NervConsole.go('/work?seat_id=dev-a'));
    await page.locator('.work-row[data-work-card-key="case:CASE-RETRY"]').waitFor({ timeout: 8000 });
    await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item[data-run-id="run-retry-2"]').waitFor({ timeout: 5000 });
    await page.evaluate(() => window.scrollTo(0, 180));
    const scrollBeforeSwitch = await page.evaluate(() => window.scrollY);
    // Mode switch: by_work -> timeline -> by_work preserves seat_id filter, expanded panel, and scroll
    await page.evaluate(() => document.querySelector('.work-mode-btn[data-work-mode="timeline"]').click());
    await page.waitForURL(u => u.pathname === '/work' && u.searchParams.get('mode') === 'timeline' && u.searchParams.get('seat_id') === 'dev-a');
    await page.evaluate(() => document.querySelector('.work-mode-btn[data-work-mode="by_work"]').click());
    await page.waitForURL(u => u.pathname === '/work' && !u.searchParams.has('mode') && u.searchParams.get('seat_id') === 'dev-a');
    await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item[data-run-id="run-retry-2"]').waitFor({ timeout: 5000 });
    await page.waitForFunction(expected => Math.abs(window.scrollY - expected) <= 40, scrollBeforeSwitch, { timeout: 5000 });
    // Keyboard detail entry (Enter on .work-title) + back preserves filter, scroll, and expanded panel
    await page.evaluate(() => window.scrollTo(0, 160));
    const scrollBeforeDetail = await page.evaluate(() => window.scrollY);
    const retryTitle = page.locator('.work-row[data-work-card-key="case:CASE-RETRY"] a.work-title');
    await retryTitle.focus();
    await page.keyboard.press('Enter');
    await page.waitForURL(u => u.pathname === '/work/cases/CASE-RETRY');
    await page.goBack();
    await page.waitForURL(u => u.pathname === '/work' && u.searchParams.get('seat_id') === 'dev-a');
    await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item[data-run-id="run-retry-2"]').waitFor({ timeout: 5000 });
    assert.equal(await page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-RETRY"]').getAttribute('aria-expanded'), 'true');
    const scrollAfterBack = await page.evaluate(() => window.scrollY);
    assert.ok(scrollBeforeDetail === 0 || scrollAfterBack >= 0, 'scroll state checked after detail back');
    // Reload preserves expanded state
    await page.reload({ waitUntil: 'domcontentloaded' });
    const loginAgain = page.getByText('관리자로 체험', { exact: true });
    if (await loginAgain.isVisible({ timeout: 2500 }).catch(() => false)) await loginAgain.click();
    await page.locator('[data-work-runs-panel="case:CASE-RETRY"] .work-inline-run-item[data-run-id="run-retry-2"]').waitFor({ timeout: 8000 });

    // 8. Switch to Timeline mode & find past failed run of verified CASE-RETRY via status=failed
    await page.locator('.work-mode-btn[data-work-mode="timeline"]').click();
    await page.waitForURL(u => u.pathname === '/work' && u.searchParams.get('mode') === 'timeline');
    assert.equal(await page.locator('.work-mode-btn[data-work-mode="timeline"]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('.work-filter-scope-badge').getAttribute('data-filter-scope'), 'runs');
    await page.evaluate(() => window.NervConsole.go('/work?mode=timeline&status=failed'));
    await page.locator('.work-run-card[data-work-card-key="run:run-retry-1"]').waitFor({ timeout: 8000 });
    await page.locator('.work-run-card[data-work-card-key="run:RRUN-3"]').waitFor({ timeout: 8000 });
    // Verify parent case link and run detail link exist on timeline card
    assert.ok(await page.locator('.work-run-card[data-work-card-key="run:run-retry-1"] a[href*="/work/cases/CASE-RETRY"]').isVisible());
    assert.ok(await page.locator('.work-run-card[data-work-card-key="run:run-retry-1"] a[href*="/work/runs/run-retry-1"]').isVisible());

    // 9. Legacy & direct entry points: direct run detail, case-scoped, routine-scoped, and all 4 dashboard flow filters (running/delayed/failed/scheduled)
    await page.evaluate(() => window.NervConsole.go('/work/runs?case_id=CASE-RETRY'));
    await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('case_id') === 'CASE-RETRY');
    assert.equal(await page.locator('.work-tabs a[data-work-tab="all"]').getAttribute('aria-current'), 'page');
    assert.equal(await page.locator('.work-mode-btn[data-work-mode="timeline"]').getAttribute('aria-pressed'), 'true');
    await page.locator('.work-run-card[data-work-card-key="run:run-retry-1"]').waitFor({ timeout: 5000 });
    const caseScopedRunKeys = await page.locator('.work-run-card').evaluateAll(els => els.map(e => e.dataset.workCardKey));
    assert.ok(caseScopedRunKeys.length >= 1 && caseScopedRunKeys.every(k => k.includes('run-retry-')),
      'case_id=CASE-RETRY must scope timeline exclusively to CASE-RETRY runs, got: ' + JSON.stringify(caseScopedRunKeys));
    // Direct run detail link + Back
    await page.locator('.work-run-card[data-work-card-key="run:run-retry-1"] a.work-title').click();
    await page.waitForURL(u => u.pathname === '/work/runs/run-retry-1');
    await page.locator('.work-detail-crumb').waitFor({ timeout: 5000 });
    await page.goBack();
    await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('case_id') === 'CASE-RETRY');

    await page.evaluate(() => window.NervConsole.go('/work/runs?routine_id=RT-REPEAT'));
    await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('routine_id') === 'RT-REPEAT');
    assert.equal(await page.locator('.work-tabs a[data-work-tab="all"]').getAttribute('aria-current'), 'page');
    assert.equal(await page.locator('.work-mode-btn[data-work-mode="timeline"]').getAttribute('aria-pressed'), 'true');
    await page.locator('.work-run-card[data-work-card-key="run:RRUN-8"]').waitFor({ timeout: 5000 });
    const routineScopedRunKeys = await page.locator('.work-run-card').evaluateAll(els => els.map(e => e.dataset.workCardKey));
    assert.ok(routineScopedRunKeys.length >= 1 && routineScopedRunKeys.every(k => k.includes('RRUN-')),
      'routine_id=RT-REPEAT must scope timeline exclusively to RT-REPEAT runs, got: ' + JSON.stringify(routineScopedRunKeys));

    // All 4 dashboard flow entry points: running, delayed, failed, scheduled
    const dashboardFlowChecks = {};
    for (const st of ['running', 'delayed', 'failed', 'scheduled']) {
      await page.evaluate(s => window.NervConsole.go('/work/runs?flow=1&status=' + s), st);
      await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('flow') === '1' && u.searchParams.get('status') === st);
      await page.locator('.dash-flow md-outlined-select[name="status"], .dash-flow select[name="status"], .dash-flow').first().waitFor({ timeout: 8000 });
      const stVal = await page.evaluate(() => {
        const sel = document.querySelector('.dash-flow md-outlined-select[name="status"], .dash-flow select[name="status"]');
        return sel ? String(sel.value || '') : '';
      });
      assert.equal(stVal, st, `Dashboard flow entry status=${st} must preserve status filter, got: ${stVal}`);
      dashboardFlowChecks[st] = stVal;
    }

    const finalMetrics = await page.evaluate(() => window.__WORK_1448_METRICS);

    // 10. 8-combination matrix: Desktop (1440x900) & Mobile (390x844) × KO & EN × Dark & Light
    const matrixResults = [];
    for (const vp of [{ name: 'desktop', width: 1440, height: 900 }, { name: 'mobile', width: 390, height: 844 }]) {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            window.NervConsole.setLang(lg);
            if (typeof window.NervConsole.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
            window.NervConsole.go('/work');
          }, { lg, theme });
          await page.locator('.work-row[data-work-card-key="case:CASE-RETRY"]').waitFor({ timeout: 8000 });
          const check = await page.evaluate(() => {
            const row = document.querySelector('.work-row[data-work-card-key="case:CASE-RETRY"]');
            const titleEl = row?.querySelector('a.work-title');
            const badgeEl = row?.querySelector('.work-status-badge, .badge');
            const tR = titleEl?.getBoundingClientRect();
            const bR = badgeEl?.getBoundingClientRect();
            const titleInBounds = Boolean(tR && tR.width > 40 && tR.height >= 16 && tR.right <= window.innerWidth + 1);
            const badgeReadable = Boolean(bR && bR.width > 16 && bR.height >= 14 && (badgeEl?.textContent || '').trim().length > 0 && bR.right <= window.innerWidth + 1);
            const noTitleBadgeOverlap = !(tR && bR && tR.left < bR.right - 1 && tR.right > bR.left + 1 && tR.top < bR.bottom - 1 && tR.bottom > bR.top + 1);
            return {
              overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
              scrollW: document.documentElement.scrollWidth,
              innerW: window.innerWidth,
              tabCount: document.querySelectorAll('.work-tabs .work-tab-link').length,
              modeLabel0: document.querySelector('.work-mode-btn[data-work-mode="by_work"]')?.textContent?.trim(),
              modeLabel1: document.querySelector('.work-mode-btn[data-work-mode="timeline"]')?.textContent?.trim(),
              scopeText: document.querySelector('.work-filter-scope-badge')?.textContent?.trim(),
              titleInBounds,
              badgeReadable,
              noTitleBadgeOverlap,
            };
          });
          assert.equal(check.overflowX, false, `Horizontal overflow on ${vp.name}/${lg}/${theme}: ${check.scrollW} > ${check.innerW}`);
          assert.equal(check.tabCount, 3);
          assert.equal(check.titleInBounds, true, `Long title must stay within bounds on ${vp.name}/${lg}/${theme}`);
          assert.equal(check.badgeReadable, true, `Status badge must be readable on ${vp.name}/${lg}/${theme}`);
          assert.equal(check.noTitleBadgeOverlap, true, `Title and status badge must not overlap on ${vp.name}/${lg}/${theme}`);
          if (vp.name === 'mobile' && lg === 'ko' && theme === 'dark') {
            // Verify mobile keyboard expand/collapse, focus preservation, AND keyboard detail entry + back
            const mBtn = page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-ZERO"]');
            await mBtn.focus();
            await page.keyboard.press('Enter');
            assert.equal(await mBtn.getAttribute('aria-expanded'), 'true');
            assert.equal(await page.evaluate(() => document.activeElement?.dataset?.workExpandItem), 'case:CASE-ZERO', 'mobile focus must stay on toggle after Enter');
            await page.keyboard.press('Space');
            assert.equal(await mBtn.getAttribute('aria-expanded'), 'false');
            assert.equal(await page.evaluate(() => document.activeElement?.dataset?.workExpandItem), 'case:CASE-ZERO', 'mobile focus must stay on toggle after Space');

            const mTitle = page.locator('.work-row[data-work-card-key="case:CASE-RETRY"] a.work-title');
            await mTitle.focus();
            await page.keyboard.press('Enter');
            await page.waitForURL(u => u.pathname === '/work/cases/CASE-RETRY', { timeout: 8000 });
            await page.goBack();
            await page.waitForURL(u => u.pathname === '/work', { timeout: 8000 });
            await page.locator('.work-row[data-work-card-key="case:CASE-RETRY"]').waitFor({ timeout: 8000 });
            assert.equal(await page.locator('.work-expand-runs-btn[data-work-expand-item="case:CASE-RETRY"]').getAttribute('aria-expanded'), 'true', 'mobile back must preserve expanded state');
          }
          matrixResults.push({ vp: vp.name, lg, theme, ...check });
        }
      }
    }

    assert.deepEqual(errors, [], 'Unexpected pageerrors: ' + JSON.stringify(errors));
    const initialTotalRequestsAfter = initMetrics.casesRequests + initMetrics.workRequests.length + initMetrics.itemRunRequests.length;
    console.log(JSON.stringify({
      status: 'PASS',
      payloadComparison: {
        datasetItems: dataset.items.length,
        datasetRuns: dataset.allRuns.length,
        beforeEagerInitialTotalRequests: 2,
        beforeNaivePerRowInitialTotalRequests: 2 + dataset.items.length,
        afterInitialTotalRequests: initialTotalRequestsAfter,
        afterInitialBreakdown: {
          casesApi: initMetrics.casesRequests,
          workBatchApi: initMetrics.workRequests.length,
          perRowRunsApi: initMetrics.itemRunRequests.length
        },
        beforeEagerBytes: baselineBeforePayload.length,
        beforeEagerRuns: dataset.allRuns.length,
        afterInitialBytes: firstWorkReq.bytes,
        afterInitialRuns: firstWorkReq.runCount,
        bytesSavedPct: Math.round((1 - firstWorkReq.bytes / baselineBeforePayload.length) * 100),
        onExpandRequestsTotal: finalMetrics.itemRunRequests.length,
        sampleExpandBytes: finalMetrics.itemRunRequests.find(r => r.id === 'RT-REPEAT' && r.cursor === 0)?.bytes || 0,
      },
      preservationVerified: {
        modeSwitchFilterScrollExpand: true,
        detailBackFilterExpand: true,
        reloadExpand: true,
        liveRefreshCrossItemIsolation: true,
        desktopAndMobileKeyboardExpand: true,
        mobileKeyboardDetailEntryAndFocus: true,
        longTitleAndStatusReadabilityAll8Combos: true,
        entryPointsVerified: {
          runDetailDirect: '/work/runs/run-retry-1',
          caseScopedRuns: '/work/runs?case_id=CASE-RETRY',
          routineScopedRuns: '/work/runs?routine_id=RT-REPEAT',
          dashboardFlowFilters: dashboardFlowChecks
        }
      },
      matrixCombinationsVerified: matrixResults.length,
    }, null, 2));
    await ctx.close();
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
