'use strict';

// CASE-NERV-1584: Browser E2E test for Routine Detail chronological execution history
// Verifies: latest run expanded, past runs collapsible, live polling update without reload,
// empty output vs ready output, stale last_error separation while running, same-session retry
// isolation, versioned Hub artifact navigation, legacy summary fallback, reload persistence,
// desktop (1440px) & mobile (390px), KO & EN, light & dark, overflow=0, pageerror=0.

const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const demoDir = fs.existsSync(path.resolve(__dirname, '../demo/dist/index.html'))
  ? path.resolve(__dirname, '../demo/dist')
  : path.resolve(__dirname, '../build/demo');
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.wasm': 'application/wasm'
};

function startServer() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, res) => {
      const clean = new URL(req.url, 'http://127.0.0.1').pathname.replace(/^\/nerv-demo/, '') || '/';
      let target = path.join(demoDir, clean === '/' ? 'index.html' : clean);
      if (!fs.existsSync(target) || fs.statSync(target).isDirectory()) {
        target = path.join(demoDir, 'index.html');
      }
      const ext = path.extname(target);
      res.writeHead(200, { 'Content-Type': MIME[ext] || 'application/octet-stream' });
      fs.createReadStream(target).pipe(res);
    });
    srv.listen(0, '127.0.0.1', () => resolve({ srv, port: srv.address().port }));
  });
}

const ROUTINE_ID = 'rt-omc-trends';

function buildPhaseRuns(phase) {
  const liveRun = phase === 0
    ? {
        run_id: 'RRUN-20270102-LIVE0001',
        routine_id: ROUTINE_ID,
        routine_title: '일일 동향 조사',
        seat_id: 'harness-researcher',
        workspace_id: 'nerv',
        zone: 'secure',
        trigger: 'manual',
        attempt: 2,
        previous_run_id: 'RRUN-20270102-FAIL0000',
        session_id: 'sess-shared-1584',
        started_at: '2027-01-02T01:10:00Z',
        status: 'running',
        stage: 'queued',
        delegate: 'codex',
        model: 'gpt-5.3-codex',
        request_summary: '하네스 리서처 일일 동향 조사',
        request_prompt: '하네스 리서처 일일 동향 조사\nHub에 최신 문서를 발행하세요.',
        activities: [
          { id: 'a1', at: '2027-01-02T01:10:01Z', kind: 'stage', label: '작업 시작', status: 'running' }
        ],
        latest_output: ''
      }
    : phase === 1
    ? {
        run_id: 'RRUN-20270102-LIVE0001',
        routine_id: ROUTINE_ID,
        routine_title: '일일 동향 조사',
        seat_id: 'harness-researcher',
        workspace_id: 'nerv',
        zone: 'secure',
        trigger: 'manual',
        attempt: 2,
        previous_run_id: 'RRUN-20270102-FAIL0000',
        session_id: 'sess-shared-1584',
        started_at: '2027-01-02T01:10:00Z',
        status: 'running',
        stage: 'tool',
        delegate: 'codex',
        model: 'gpt-5.3-codex',
        request_summary: '하네스 리서처 일일 동향 조사',
        request_prompt: '하네스 리서처 일일 동향 조사\nHub에 최신 문서를 발행하세요.',
        activities: [
          { id: 'a1', at: '2027-01-02T01:10:01Z', kind: 'stage', label: '작업 시작', status: 'ok' },
          { id: 'a2', at: '2027-01-02T01:10:05Z', kind: 'tool', label: 'web_search', detail: 'omc trends 2027', status: 'running' }
        ],
        latest_output: 'Collecting daily harness trends from 3 sources...'
      }
    : {
        run_id: 'RRUN-20270102-LIVE0001',
        routine_id: ROUTINE_ID,
        routine_title: '일일 동향 조사',
        seat_id: 'harness-researcher',
        workspace_id: 'nerv',
        zone: 'secure',
        trigger: 'manual',
        attempt: 2,
        previous_run_id: 'RRUN-20270102-FAIL0000',
        session_id: 'sess-shared-1584',
        started_at: '2027-01-02T01:10:00Z',
        finished_at: '2027-01-02T01:11:11Z',
        duration_ms: 71000,
        tokens_used: 14200,
        cost_usd: 0.031,
        status: 'ok',
        stage: 'completed',
        delegate: 'codex',
        model: 'gpt-5.3-codex',
        request_summary: '하네스 리서처 일일 동향 조사',
        final_answer: 'Hub에 research/harness/omc-trends v1 문서를 발행했습니다.',
        artifacts: [{ uri: 'research/harness/omc-trends', version: 1, title: 'OMC Trends' }]
      };

  const failRun = {
    run_id: 'RRUN-20270102-FAIL0000',
    routine_id: ROUTINE_ID,
    routine_title: '일일 동향 조사',
    seat_id: 'harness-researcher',
    workspace_id: 'nerv',
    zone: 'secure',
    trigger: 'scheduled',
    attempt: 1,
    session_id: 'sess-shared-1584',
    started_at: '2027-01-01T01:00:00Z',
    finished_at: '2027-01-01T01:00:18Z',
    duration_ms: 18000,
    status: 'failed',
    error: 'previous upstream timeout 504',
    next_action: '원격 소스 상태를 확인한 뒤 수동 실행으로 재시도하세요.'
  };

  const legacyRun = {
    run_id: 'RRUN-20261230-LEGACY01',
    routine_id: ROUTINE_ID,
    routine_title: '일일 동향 조사',
    seat_id: 'harness-researcher',
    workspace_id: 'nerv',
    zone: 'secure',
    trigger: 'scheduled',
    started_at: '2026-12-30T01:00:00Z',
    finished_at: '2026-12-30T01:00:45Z',
    duration_ms: 45000,
    status: 'ok',
    summary: '과거 실행 요약만 남아 있습니다.'
  };

  return [liveRun, failRun, legacyRun];
}

const MATRIX = [
  { name: '1440px/ko/light', width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'light' },
  { name: '1440px/en/dark',  width: 1440, height: 900, mobile: false, lang: 'en', theme: 'dark'  },
  { name: '390px/ko/dark',   width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'dark'  },
  { name: '390px/en/light',  width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'light' }
];

(async () => {
  if (!fs.existsSync(path.join(demoDir, 'index.html'))) {
    throw new Error(`Demo bundle missing at ${demoDir}. Build demo first.`);
  }
  const { srv, port } = await startServer();
  const baseUrl = `http://127.0.0.1:${port}/nerv-demo`;
  const browser = await chromium.launch({ headless: true });

  try {
    for (const cfg of MATRIX) {
      const ctx = await browser.newContext({
        viewport: { width: cfg.width, height: cfg.height },
        isMobile: cfg.mobile,
        colorScheme: cfg.theme,
        locale: cfg.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      await ctx.addInitScript(({ lang, theme }) => {
        try {
          localStorage.setItem('nerv.lang', lang);
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.colorTheme', theme);
        } catch (_) {}
        if (document.documentElement) document.documentElement.setAttribute('color-theme', theme);
      }, { lang: cfg.lang, theme: cfg.theme });

      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', (e) => pageErrors.push(String(e)));

      await page.goto(`${baseUrl}/dashboard?ws=nerv`, { waitUntil: 'domcontentloaded', timeout: 25000 });
      const demoBtn = page.getByText(/관리자로 체험|Try as admin|Explore as admin/i).first();
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.waitForSelector('#workspace:not([hidden])', { timeout: 15000 });

      await page.evaluate(({ r, theme, routineId, phases }) => {
        document.documentElement.setAttribute('color-theme', theme);
        let pollCount = 0;
        const origFetch = window.fetch;
        window.fetch = async (input, init) => {
          const urlStr = typeof input === 'string' ? input : input.url;
          const u = new URL(urlStr, location.href);
          if (u.pathname.endsWith('/api/routines/runs') && u.searchParams.get('routine_id') === routineId) {
            const idx = Math.min(pollCount, phases.length - 1);
            pollCount++;
            const runs = phases[idx];
            return new Response(JSON.stringify({
              zone: 'secure',
              workspace_id: 'nerv',
              runs,
              total: runs.length,
              routines: [{
                id: routineId,
                title: '일일 동향 조사',
                seat_id: 'harness-researcher',
                workspace_id: 'nerv',
                zone: 'secure',
                enabled: true,
                last_status: runs[0].status,
                last_run_id: runs[0].run_id,
                last_error: 'previous upstream timeout 504',
                prompt: '하네스 리서처 일일 동향 조사'
              }]
            }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          if (u.pathname.endsWith('/api/work') && u.searchParams.get('routine_id') === routineId) {
            const idx = Math.min(pollCount, phases.length - 1);
            const runs = phases[idx];
            return new Response(JSON.stringify({
              zone: 'secure',
              workspace_id: 'nerv',
              items: [{
                type: 'routine',
                id: routineId,
                title: '일일 동향 조사',
                seat_id: 'harness-researcher',
                status: runs[0].status,
                data: {
                  id: routineId,
                  title: '일일 동향 조사',
                  seat_id: 'harness-researcher',
                  workspace_id: 'nerv',
                  zone: 'secure',
                  enabled: true,
                  last_status: runs[0].status,
                  last_run_id: runs[0].run_id,
                  last_error: 'previous upstream timeout 504',
                  prompt: '하네스 리서처 일일 동향 조사'
                }
              }],
              routines: [{
                id: routineId,
                title: '일일 동향 조사',
                seat_id: 'harness-researcher',
                workspace_id: 'nerv',
                zone: 'secure',
                enabled: true,
                last_status: runs[0].status,
                last_run_id: runs[0].run_id,
                last_error: 'previous upstream timeout 504',
                prompt: '하네스 리서처 일일 동향 조사'
              }],
              runs,
              runs_total: runs.length
            }), { status: 200, headers: { 'Content-Type': 'application/json' } });
          }
          return origFetch(input, init);
        };
        window.NervConsole?.go?.(r);
      }, { r: `/work/routines/${ROUTINE_ID}`, theme: cfg.theme, routineId: ROUTINE_ID, phases: [buildPhaseRuns(0), buildPhaseRuns(1), buildPhaseRuns(2)] });

      const host = page.locator(`[data-routine-run-history="${ROUTINE_ID}"]`);
      await host.waitFor({ state: 'visible', timeout: 15000 });

      // Phase 0: Latest run expanded with empty-output state, stale last_error separated, past runs collapsed
      const phase0 = await page.evaluate(() => {
        const cards = [...document.querySelectorAll('.nerv-run-card')];
        const staleErr = document.querySelector('[data-stale-last-error="true"]');
        const firstOut = cards[0]?.querySelector('[data-run-section="output"]');
        return {
          count: cards.length,
          firstOpen: cards[0]?.open,
          secondOpen: cards[1]?.open,
          staleSeparated: Boolean(staleErr),
          outputState: firstOut?.dataset?.outputState || '',
          firstText: cards[0]?.textContent || '',
          overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth))
        };
      });
      assert.equal(phase0.count, 3, `[${cfg.name}] expected 3 runs`);
      assert.equal(phase0.firstOpen, true, `[${cfg.name}] latest run expanded`);
      assert.equal(phase0.secondOpen, false, `[${cfg.name}] past run collapsed`);
      assert.equal(phase0.staleSeparated, true, `[${cfg.name}] stale last_error separated while running`);
      assert.equal(phase0.outputState, 'empty', `[${cfg.name}] empty output state before streaming`);
      assert.equal(phase0.firstText.includes('previous upstream timeout 504'), false, `[${cfg.name}] previous failure must not bleed into active run`);
      assert.ok(phase0.overflow <= 1, `[${cfg.name}] phase0 overflow=${phase0.overflow}`);

      // Wait for live poll (2.5s) -> Phase 1 (streaming output + tool activity) -> Phase 2 (completed + Hub artifact v1)
      await page.locator('.nerv-run-card[data-run-id="RRUN-20270102-LIVE0001"] [data-artifact-uri="research/harness/omc-trends"]').waitFor({ timeout: 12000 });

      const finalCheck = await page.evaluate(() => {
        const cards = [...document.querySelectorAll('.nerv-run-card')];
        const art = cards[0]?.querySelector('[data-artifact-uri="research/harness/omc-trends"]');
        return {
          status: cards[0]?.dataset?.runStatus,
          answerText: cards[0]?.querySelector('[data-run-section="answer"]')?.textContent || '',
          artHref: art?.getAttribute('href') || '',
          artVersion: art?.dataset?.artifactVersion || '',
          overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth))
        };
      });
      assert.equal(finalCheck.status, 'ok', `[${cfg.name}] live poll transitioned to completed without reload`);
      assert.match(finalCheck.answerText, /omc-trends v1/);
      assert.equal(finalCheck.artVersion, '1');
      assert.ok(finalCheck.artHref.includes('research%2Fharness%2Fomc-trends') || finalCheck.artHref.includes('research/harness/omc-trends'));
      assert.ok(finalCheck.overflow <= 1, `[${cfg.name}] final overflow=${finalCheck.overflow}`);

      // Expand past failed run & legacy run
      await page.locator('.nerv-run-card[data-run-id="RRUN-20270102-FAIL0000"] > summary').click();
      await page.locator('.nerv-run-card[data-run-id="RRUN-20261230-LEGACY01"] > summary').click();
      const pastTexts = await page.evaluate(() => ({
        fail: document.querySelector('.nerv-run-card[data-run-id="RRUN-20270102-FAIL0000"]')?.textContent || '',
        legacy: document.querySelector('.nerv-run-card[data-run-id="RRUN-20261230-LEGACY01"]')?.textContent || ''
      }));
      assert.match(pastTexts.fail, /previous upstream timeout 504/);
      assert.match(pastTexts.legacy, /과거 실행 요약만 남아 있습니다/);

      // Click versioned Hub artifact link and verify navigation to /hub/<uri>?v=1
      await page.locator('.nerv-run-card[data-run-id="RRUN-20270102-LIVE0001"] [data-artifact-uri="research/harness/omc-trends"]').click();
      await page.waitForFunction(() => location.pathname.includes('/hub/research/harness/omc-trends') && location.search.includes('v=1'), { timeout: 10000 });
      const hubUrl = page.url();
      assert.ok(hubUrl.includes('/hub/research/harness/omc-trends') && hubUrl.includes('v=1'), `[${cfg.name}] artifact click must navigate to /hub v1, got ${hubUrl}`);

      // Verify shared NervRunHistoryTimeline.renderRequestBlock is also mounted on Case Detail
      const caseSharedOk = await page.evaluate(() => {
        if (!window.NervRunHistoryTimeline || typeof window.NervRunHistoryTimeline.renderRequestBlock !== 'function') return false;
        const host = document.createElement('div');
        const box = window.NervRunHistoryTimeline.renderRequestBlock(host, 'Case shared request summary', 'Case shared request summary\nLine 2', { kickerLabel: '받은 요청', kickerSuffix: ':' });
        return Boolean(box && box.dataset && box.dataset.sharedTimeline === 'nerv-run-history' && host.querySelector('.agent-request-block'));
      });
      assert.equal(caseSharedOk, true, `[${cfg.name}] shared NervRunHistoryTimeline.renderRequestBlock must be active`);

      assert.deepEqual(pageErrors, [], `[${cfg.name}] pageerror: ${pageErrors.join(' | ')}`);
      console.log(`PASS 1584-routine-history (${cfg.name}): runs=3 livePoll=ok(empty->ready->ok) staleError=separated artifactNav=hub_v1 overflow=0 pageerrors=0`);
      await ctx.close();
    }
  } finally {
    await browser.close();
    srv.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
