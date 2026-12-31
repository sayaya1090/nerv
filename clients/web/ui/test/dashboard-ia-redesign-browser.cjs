'use strict';

// CASE-NERV-1398: Desktop & mobile browser E2E regression for Dashboard IA redesign:
// - Top 1-row Operational Signal Strip above Companion Workloads (aligned running count)
// - Action Required queue without scroll clipping + inline #inbox-drawer quick review
// - Release Pipeline card with compact live deployment header badges + unclipped blockers
// - Dark/Light themes, KO/EN, empty/error states, keyboard focus, and zero horizontal overflow
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19398';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const AGENTS_I18N_DIR = path.resolve(__dirname, '../agents-ui/src/main/i18n');

function loadMergedI18n(lang) {
  const base = JSON.parse(fs.readFileSync(path.join(I18N_DIR, `language.${lang}.json`), 'utf8'));
  const agents = JSON.parse(fs.readFileSync(path.join(AGENTS_I18N_DIR, `language.${lang}.json`), 'utf8'));
  const inbox = JSON.parse(fs.readFileSync(path.resolve(__dirname, `../inbox-ui/src/main/i18n/language.${lang}.json`), 'utf8'));
  const releases = JSON.parse(fs.readFileSync(path.resolve(__dirname, `../releases-ui/src/main/i18n/language.${lang}.json`), 'utf8'));
  return { ...base, ...agents, ...inbox, ...releases };
}

const NOW_ISO = new Date().toISOString();

const FIXTURE = {
  inbox: [
    { decision_id: 'DEC-18', case_id: 'CASE-18', kind: 'review', risk_tier: 'high', headline: '산출물 specs/team-plan-features@v1 개방 구역 반출 승인 요청', blocking_impact: '반출 승인 전까지 후속 작업 대기', requested_at: '2026-12-26T09:00:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }, { id: 'hold', label: '보류' }] },
    { decision_id: 'DEC-11', case_id: 'CASE-11', kind: 'review', blocking_case: true, headline: '실행 계획 pact_20261128_orders_p99 승인 요청', requested_at: '2026-12-26T08:30:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }, { id: 'hold', label: '보류' }] },
    { decision_id: 'DEC-12', case_id: 'CASE-12', kind: 'review', headline: '보안 정책 예외 적용 검토', requested_at: '2026-12-26T08:00:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] },
    { decision_id: 'DEC-13', case_id: 'CASE-13', kind: 'review', headline: '스테이징 배포 승격 검토', requested_at: '2026-12-26T07:30:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] },
    { decision_id: 'DEC-14', case_id: 'CASE-14', kind: 'review', headline: '릴리즈 노트 최종 확인', requested_at: '2026-12-26T07:00:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] },
    { decision_id: 'DEC-15', case_id: 'CASE-15', kind: 'review', headline: '6번째 초과 항목 (overflow 검증용)', requested_at: '2026-12-26T06:00:00Z', zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] }
  ],
  cases: [
    {
      case_id: 'CASE-BLK', goal: '결제 정산 워커 타임아웃 해소', state: 'blocked', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api',
      retry_blocker: '검증 환경 준비 실패', dashboard: { checked: 1, last_at: '2026-12-26T09:10:00Z' }
    },
    {
      case_id: 'CASE-DELAY', goal: '장기 응답 지연 케이스', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api',
      active_runs: [{ case_id: 'CASE-DELAY', run_id: 'RUN-D1', seat_id: 'orders-api', updated_at: '2026-12-20T00:00:00Z' }]
    },
    {
      case_id: 'CASE-RUN', goal: '실시간 결제 처리 실행 중 케이스', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api',
      active_runs: [{ case_id: 'CASE-RUN', run_id: 'RUN-R1', seat_id: 'orders-api', updated_at: NOW_ISO }]
    },
    {
      case_id: 'CASE-FAIL', goal: '최근 실행 실패 테스트 케이스', state: 'open', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api',
      output_statuses: [{ case_id: 'CASE-FAIL', run_id: 'RUN-F1', status: 'failed', headline: 'smoke test failed', created_at: NOW_ISO, zone: 'secure', workspace_id: 'ws-nerv' }]
    }
  ],
  routines: [
    { id: 'RT-1', title: '일일 의존성 CVE 점검', enabled: true, seat_id: 'orders-api', zone: 'secure', workspace_id: 'ws-nerv', next_run_at: '2026-12-31T09:00:00Z' }
  ],
  releases: [
    {
      release: {
        release_id: 'REL-180', version: 'v1.8.0', state: 'testing', zone: 'secure', workspace_id: 'ws-nerv',
        target_repo_id: 'orders',
        deployment: { candidate_sha: '7f4e2a9c11223344' },
        stage_upstreams: { 'orders-api': ['orders-staging'] },
        stage_states: { 'orders-staging': 'released', 'orders-api': 'testing' },
        deployment_receipts: [
          { stage_id: 'orders-api', version: 'v1.7.2', deployed_at: '2026-11-25T11:24:00Z' }
        ]
      },
      readiness: {
        milestones_passed: 2,
        milestones_total: 4,
        blockers: [
          '테스트 일정 미통과: 주문 배치 쿼리 카나리 벤치 (running, 담당: orders-api)',
          '테스트 일정 미통과: 운영 승격 스모크 및 롤백 검증 (pending, 담당: release-coordinator)',
          '보안 스캔 최종 서명 대기 중'
        ]
      }
    },
    {
      release: {
        release_id: 'REL-181', version: 'v1.8.1', state: 'testing', zone: 'secure', workspace_id: 'ws-nerv',
        target_repo_id: 'orders',
        deployment: { candidate_sha: 'aabbccdd11223344' },
        stage_states: { 'orders-staging': 'testing' }
      },
      readiness: {
        milestones_passed: 1,
        milestones_total: 2,
        blockers: []
      }
    }
  ],
  companion_workloads: [
    {
      seat_id: 'orders-api', display_name: 'orders-api', delegate: 'codex', model: 'gpt-5-codex', zone: 'secure', status: 'running',
      cases_count_7d: 6, routines_count_7d: 2, active_minutes_7d: 215,
      current_work: [{ kind: 'case', id: 'CASE-09', title: '인증 토큰 갱신 경합 수정', status: 'running', at: '2026-12-24T13:15:00Z' }],
      upcoming_work: [{ kind: 'case', id: 'CASE-18', title: '신규 팀 요금제 출시 준비', status: 'queued', at: '2026-12-24T14:00:00Z' }],
      recent_work: [{ kind: 'case', id: 'CASE-07', title: '웹훅 재전송 차단 해소', status: 'done', at: '2026-12-24T11:40:00Z' }]
    },
    {
      seat_id: 'platform-architect', display_name: 'platform-architect', delegate: 'claude', model: 'claude-private', zone: 'secure', status: 'running',
      cases_count_7d: 3, routines_count_7d: 2, active_minutes_7d: 120,
      current_work: [{ kind: 'case', id: 'CASE-18', title: '신규 팀 요금제 API 설계', status: 'running', at: '2026-12-24T13:15:00Z' }],
      upcoming_work: [],
      recent_work: []
    }
  ]
};

async function openDashboard(browser, { width, height, theme = 'dark', lang = 'ko', mode = 'normal', solveCalls = null }) {
  const context = await browser.newContext({
    locale: lang === 'en' ? 'en-US' : 'ko-KR',
    viewport: { width, height },
    hasTouch: width <= 720,
    reducedMotion: 'reduce',
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);

  await page.addInitScript(({ t, l }) => {
    localStorage.setItem('nerv.theme', t);
    localStorage.setItem('nerv.lang', l);
  }, { t: theme, l: lang });

  await page.routeWebSocket('**/api/stream?*', (ws) => {
    ws.onMessage(() => {
      ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} }));
    });
  });

  await page.route('**/*', async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });

    if (u.pathname === '/auth/options') return send({});
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1398' });
    if (u.pathname === '/api/menus') {
      return send({
        zone: 'secure', role: 'admin', manager: true, can_operate: true,
        workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: lang === 'en' ? 'Dashboard' : '대시보드' },
          { id: 'inbox', path: '/inbox', title: lang === 'en' ? 'Inbox' : '수신함' },
          { id: 'work', path: '/work', title: lang === 'en' ? 'Work' : '업무' },
          { id: 'releases', path: '/releases', title: lang === 'en' ? 'Releases' : '릴리즈' },
          { id: 'agents', path: '/agents', title: lang === 'en' ? 'Runtime' : '런타임' }
        ]
      });
    }
    if (u.pathname.startsWith('/api/cases/') && u.pathname.endsWith('/solve') && route.request().method() === 'POST') {
      if (Array.isArray(solveCalls)) {
        solveCalls.push({ path: u.pathname, body: route.request().postDataJSON?.() || {} });
      }
      return send({ ok: true, async: true, case_id: 'CASE-BLK' });
    }
    if (mode === 'loading' && ['/api/inbox', '/api/cases', '/api/routines/runs', '/api/releases', '/api/agents'].includes(u.pathname)) {
      await new Promise(r => setTimeout(r, 1400));
    }
    if (u.pathname === '/api/inbox') {
      if (mode === 'error') return send({ error: 'inbox unavailable' }, 500);
      return send({ zone: 'secure', workspace_id: 'ws-nerv', items: mode === 'empty' ? [] : FIXTURE.inbox, snapshot: 'snap-1' });
    }
    if (u.pathname === '/api/cases') {
      if (mode === 'error') return send({ error: 'cases unavailable' }, 500);
      return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: mode === 'empty' ? [] : FIXTURE.cases, seats: {} });
    }
    if (u.pathname === '/api/routines/runs') {
      return send({ zone: 'secure', workspace_id: 'ws-nerv', routines: mode === 'empty' ? [] : FIXTURE.routines, runs: [], seats: [] });
    }
    if (u.pathname === '/api/releases') {
      if (mode === 'error') return send({ error: 'releases unavailable' }, 500);
      return send({ zone: 'secure', workspace_id: 'ws-nerv', releases: mode === 'empty' ? [] : FIXTURE.releases });
    }
    if (u.pathname === '/api/agents') {
      return send({ zone: 'secure', workspace_id: 'ws-nerv', agents: [], active_runs: [], companion_workloads: mode === 'empty' ? [] : FIXTURE.companion_workloads });
    }
    if (u.pathname === '/api/seats') return send({ seats: [], active_runs: [] });
    if (u.pathname.startsWith('/api/')) return send({});
    if (u.pathname === '/i18n/language.ko.json') return send(loadMergedI18n('ko'));
    if (u.pathname === '/i18n/language.en.json') return send(loadMergedI18n('en'));
    if (u.pathname === '/shell/shell.nocache.js') {
      const built = path.join(WEB_ROOT, u.pathname);
      if (fs.existsSync(built) && fs.statSync(built).isFile()) return route.fulfill({ path: built });
      return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.start();' });
    }
    const filePath = path.join(WEB_ROOT, u.pathname);
    if (u.pathname !== '/' && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      return route.fulfill({ path: filePath });
    }
    if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
      return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
    }
    return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
  });

  await page.goto(`${ORIGIN}/dashboard`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled && window.NervDashboardModel);
  }, { timeout: 8000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
    const form = document.getElementById('login-form');
    if (form) form.requestSubmit();
  });
  await page.waitForSelector('.dash-signal-strip .dash-signal-item', { timeout: 12000 });
  if (mode !== 'loading') await page.waitForTimeout(300);
  return { context, page };
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    // 1. Desktop Dark (1440x900, KO)
    const solveCalls = [];
    const desk = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', solveCalls });
    const d = await desk.page.evaluate(() => {
      const strip = document.querySelector('.dash-signal-strip');
      const wl = document.querySelector('#companion-workloads-panel');
      const actionsBox = document.querySelector('.dash-actions');
      const relBox = document.querySelector('.dash-releases');
      const actionsList = document.querySelector('.dash-actions-list');
      const relBody = document.querySelector('.dash-releases-body');
      const slotOrder = [...document.querySelectorAll('.dash > [data-dash-slot]')].map(el => el.dataset.dashSlot);
      const signals = Object.fromEntries([...document.querySelectorAll('.dash-signal-item')].map(el => [
        el.dataset.signal,
        {
          count: el.querySelector('.dash-signal-count')?.textContent?.trim(),
          tone: el.dataset.tone,
          zero: el.dataset.zero,
          href: el.getAttribute('href')
        }
      ]));
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        slotOrder,
        workloadsAboveStrip: !!(strip && wl && wl.getBoundingClientRect().bottom <= strip.getBoundingClientRect().top + 4),
        stripAboveOverview: !!(strip && actionsBox && relBox
          && strip.getBoundingClientRect().bottom <= actionsBox.getBoundingClientRect().top + 4
          && strip.getBoundingClientRect().bottom <= relBox.getBoundingClientRect().top + 4),
        flowSelectCount: document.querySelectorAll('.dash-grid .dash-filter-select').length,
        signals,
        visibleActionRows: document.querySelectorAll('.dash-actions .dash-row').length,
        hasOverflowLink: !!document.querySelector('.dash-actions-overflow-link'),
        actionsOverflowY: actionsList ? getComputedStyle(actionsList).overflowY : '',
        releasesOverflowY: relBody ? getComputedStyle(relBody).overflowY : '',
        activeReleaseCardsCount: document.querySelectorAll('.dash-releases .dash-release-card').length,
        hasCurrentStageHighlight: !!document.querySelector('.dash-releases .dash-stage-node[data-current="true"]'),
        hasReleaseNextAction: !!document.querySelector('.dash-releases .dash-release-next-action'),
        visibleBlockersCount: document.querySelectorAll('.dash-releases .dash-blocker-item').length,
        hasMoreBlockers: !!document.querySelector('.dash-releases .dash-blocker-more'),
        blockedHasRetryBtn: !!document.querySelector('.dash-row[data-action-kind="blocked"] .dash-action-retry-btn[data-retry-case-id="CASE-BLK"]'),
        blockedHasInspectLink: !!document.querySelector('.dash-row[data-action-kind="blocked"] .dash-action-link.is-secondary')
      };
    });

    assert.equal(d.overflowX, false, 'Desktop must not overflow horizontally');
    assert.deepEqual(d.slotOrder, ['topbar', 'workloads', 'signals', 'overview', 'details', 'extensions'], 'CASE-NERV-1445: dashboard slot order must be topbar -> workloads -> signals -> overview -> details -> extensions');
    assert.equal(d.workloadsAboveStrip, true, 'CASE-NERV-1445: Companion Workloads must appear directly above Signal Strip');
    assert.equal(d.stripAboveOverview, true, 'CASE-NERV-1445: Signal Strip must appear directly above Action Required & Releases');
    assert.equal(d.flowSelectCount, 0, 'Heavy 3-dropdown Work Flow bar must not appear on /dashboard');
    assert.equal(d.signals.actions.count, '8');
    assert.match(d.signals.actions.href, /\/inbox\?filter=all(&|$)/);
    assert.equal(d.signals.releaseBlocked.count, '1');
    assert.match(d.signals.releaseBlocked.href, /\/releases\?filter=blocked(&|$)/);
    assert.equal(d.signals.delayed.count, '1');
    assert.match(d.signals.delayed.href, /\/work\/runs\?flow=1&status=delayed(&|$)/);
    assert.equal(d.signals.running.count, '2', 'Signal strip running count must match Companion Workloads (2)');
    assert.match(d.signals.running.href, /\/work\/runs\?flow=1&status=running(&|$)/);
    assert.equal(d.signals.failed.count, '1');
    assert.match(d.signals.failed.href, /\/work\/runs\?flow=1&status=failed(&|$)/);
    assert.equal(d.signals.failed.zero, 'false');
    assert.match(d.signals.scheduled.href, /\/work\/runs\?flow=1&status=scheduled(&|$)/);
    assert.equal(d.visibleActionRows, 5, 'Action Required must display top 5 items without internal scroll');
    assert.equal(d.hasOverflowLink, true, 'Action Required must show overflow link when >5 actions');
    assert.notEqual(d.actionsOverflowY, 'auto', 'Action Required must not clip inside scrollable box');
    assert.notEqual(d.releasesOverflowY, 'auto', 'Releases must not clip inside scrollable box');
    assert.ok(d.activeReleaseCardsCount >= 1, 'CASE-NERV-1499: Releases must focus on active working release cards');
    assert.equal(d.hasCurrentStageHighlight, true, 'CASE-NERV-1499: Active release must highlight its current stage');
    assert.equal(d.hasReleaseNextAction, true, 'CASE-NERV-1499: Active release must show next action');
    assert.equal(d.visibleBlockersCount, 2, 'Releases must show top 2 blocker lines');
    assert.equal(d.hasMoreBlockers, true, 'Releases must show +N more link for remaining blockers');
    assert.equal(d.blockedHasRetryBtn, true, 'Blocked action must expose inline retry button');
    assert.equal(d.blockedHasInspectLink, true, 'Blocked action must expose inspect cause link');

    if (CAPTURE_DIR) {
      await desk.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-desktop-top.png') });
    }

    // Scroll down to Actions + Releases for lower comparison screenshot
    await desk.page.locator('.dash-actions').scrollIntoViewIfNeeded();
    await desk.page.waitForTimeout(200);
    if (CAPTURE_DIR) {
      await desk.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-desktop-lower.png') });
    }

    // Click inline retry on blocked case -> must POST /api/cases/CASE-BLK/solve
    const retryBtn = desk.page.locator('.dash-action-retry-btn[data-retry-case-id="CASE-BLK"]').first();
    await retryBtn.click();
    await desk.page.waitForTimeout(250);
    assert.equal(solveCalls.length >= 1, true, 'Clicking retry on blocked item must call POST /api/cases/CASE-BLK/solve');
    assert.equal(solveCalls[0].path, '/api/cases/CASE-BLK/solve');
    assert.equal(solveCalls[0].body.seat_id, 'orders-api');

    // Click quick review button on first approval item -> must open #inbox-drawer inline!
    const quickBtn = desk.page.locator('.dash-action-quick-btn').first();
    assert.ok(await quickBtn.count() > 0, 'Approval action must render inline quick review button');
    await quickBtn.focus();
    await desk.page.keyboard.press('Enter');
    await desk.page.waitForSelector('#inbox-drawer.is-open:not([hidden])', { timeout: 5000 });
    const drawerCheck = await desk.page.evaluate(() => {
      const dr = document.getElementById('inbox-drawer');
      return {
        open: Boolean(dr && !dr.hidden && dr.classList.contains('is-open')),
        stillOnDashboard: location.pathname.endsWith('/dashboard')
      };
    });
    assert.equal(drawerCheck.open, true, 'Quick review must open #inbox-drawer inline');
    assert.equal(drawerCheck.stillOnDashboard, true, 'Opening #inbox-drawer must keep user on /dashboard');
    if (CAPTURE_DIR) {
      await desk.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-desktop-drawer.png') });
    }

    // Close drawer and verify ALL 6 signal clicks navigate to their filtered target screens & display matching results
    await desk.page.keyboard.press('Escape');
    await desk.page.waitForTimeout(150);

    const goBackToDashboard = async () => {
      await desk.page.locator('nav a[href*="/dashboard"], .nav-rail a[href*="/dashboard"], a[data-menu="dashboard"]').first().click();
      await desk.page.waitForSelector('.dash-signal-strip .dash-signal-item', { timeout: 8000 });
      await desk.page.waitForTimeout(150);
    };

    // 1) delayed -> /work/runs?flow=1&status=delayed
    await desk.page.locator('.dash-signal-item[data-signal="delayed"]').click();
    await desk.page.waitForFunction(() => location.pathname.endsWith('/work/runs') && new URLSearchParams(location.search).get('status') === 'delayed', { timeout: 8000 });
    await desk.page.waitForSelector('.dash-flow .dash-row', { timeout: 8000 });
    let flowNav = await desk.page.evaluate(() => ({
      statusVal: document.querySelector('.dash-flow md-outlined-select[name="status"]')?.value || '',
      rowsText: [...document.querySelectorAll('.dash-flow .dash-row')].map(el => el.textContent.trim()).join(' | ')
    }));
    assert.equal(flowNav.statusVal, 'delayed');
    assert.match(flowNav.rowsText, /CASE-DELAY/);

    // 2) running -> /work/runs?flow=1&status=running
    await goBackToDashboard();
    await desk.page.locator('.dash-signal-item[data-signal="running"]').click();
    await desk.page.waitForFunction(() => location.pathname.endsWith('/work/runs') && new URLSearchParams(location.search).get('status') === 'running', { timeout: 8000 });
    await desk.page.waitForSelector('.dash-flow .dash-row', { timeout: 8000 });
    flowNav = await desk.page.evaluate(() => ({
      statusVal: document.querySelector('.dash-flow md-outlined-select[name="status"]')?.value || '',
      rowsText: [...document.querySelectorAll('.dash-flow .dash-row')].map(el => el.textContent.trim()).join(' | ')
    }));
    assert.equal(flowNav.statusVal, 'running');
    assert.match(flowNav.rowsText, /CASE-RUN/);

    // 3) failed -> /work/runs?flow=1&status=failed
    await goBackToDashboard();
    await desk.page.locator('.dash-signal-item[data-signal="failed"]').click();
    await desk.page.waitForFunction(() => location.pathname.endsWith('/work/runs') && new URLSearchParams(location.search).get('status') === 'failed', { timeout: 8000 });
    await desk.page.waitForSelector('.dash-flow .dash-row', { timeout: 8000 });
    flowNav = await desk.page.evaluate(() => ({
      statusVal: document.querySelector('.dash-flow md-outlined-select[name="status"]')?.value || '',
      rowsText: [...document.querySelectorAll('.dash-flow .dash-row')].map(el => el.textContent.trim()).join(' | ')
    }));
    assert.equal(flowNav.statusVal, 'failed');
    assert.match(flowNav.rowsText, /CASE-FAIL/);

    // 4) scheduled -> /work/runs?flow=1&status=scheduled
    await goBackToDashboard();
    await desk.page.locator('.dash-signal-item[data-signal="scheduled"]').click();
    await desk.page.waitForFunction(() => location.pathname.endsWith('/work/runs') && new URLSearchParams(location.search).get('status') === 'scheduled', { timeout: 8000 });
    await desk.page.waitForSelector('.dash-flow .dash-row', { timeout: 8000 });
    flowNav = await desk.page.evaluate(() => ({
      statusVal: document.querySelector('.dash-flow md-outlined-select[name="status"]')?.value || '',
      rowsText: [...document.querySelectorAll('.dash-flow .dash-row')].map(el => el.textContent.trim()).join(' | ')
    }));
    assert.equal(flowNav.statusVal, 'scheduled');
    assert.match(flowNav.rowsText, /RT-1/);

    // 5) actions -> /inbox?filter=all (verified when inbox GWT bundle is compiled)
    const hasInboxGwt = fs.existsSync(path.join(WEB_ROOT, 'inbox', 'inbox.nocache.js'));
    if (hasInboxGwt) {
      await goBackToDashboard();
      await desk.page.locator('.dash-signal-item[data-signal="actions"]').click();
      await desk.page.waitForFunction(() => location.pathname.endsWith('/inbox') && new URLSearchParams(location.search).get('filter') === 'all', { timeout: 8000 });
      await desk.page.waitForSelector('.inbox-filter-chips md-filter-chip[data-inbox-filter="all"]', { timeout: 10000 });
      const inboxNav = await desk.page.evaluate(() => ({
        allSelected: document.querySelector('.inbox-filter-chips md-filter-chip[data-inbox-filter="all"]')?.hasAttribute('selected') || false,
        hasDec18: (document.getElementById('nerv-view')?.textContent || '').includes('DEC-18') || (document.getElementById('nerv-view')?.textContent || '').includes('team-plan-features')
      }));
      assert.equal(inboxNav.allSelected, true, 'Clicking actions signal must activate all filter chip on /inbox');
      assert.equal(inboxNav.hasDec18, true, 'Filtered /inbox must render pending decision items');
    }

    // 6) releaseBlocked -> /releases?filter=blocked (verified when releases GWT bundle is compiled)
    const hasReleasesGwt = fs.existsSync(path.join(WEB_ROOT, 'releases', 'releases.nocache.js'));
    if (hasReleasesGwt) {
      await goBackToDashboard();
      await desk.page.locator('.dash-signal-item[data-signal="releaseBlocked"]').click();
      await desk.page.waitForFunction(() => location.pathname.endsWith('/releases') && new URLSearchParams(location.search).get('filter') === 'blocked', { timeout: 8000 });
      await desk.page.waitForSelector('#release-scope-bar md-filter-chip[data-release-filter="blocked"]', { timeout: 10000 });
      const relNav = await desk.page.evaluate(() => {
        const blkChip = document.querySelector('#release-scope-bar md-filter-chip[data-release-filter="blocked"]');
        const relChips = [...document.querySelectorAll('#release-scope-bar md-filter-chip[data-release-scope]')].map(el => el.getAttribute('data-release-scope'));
        return {
          blockedSelected: Boolean(blkChip && blkChip.hasAttribute('selected')),
          relChips,
          hasRel180: relChips.includes('REL-180'),
          hasRel181: relChips.includes('REL-181')
        };
      });
      assert.equal(relNav.blockedSelected, true, 'Clicking releaseBlocked signal must activate blocked filter chip on /releases');
      assert.equal(relNav.hasRel180, true, 'Filtered /releases?filter=blocked must display blocked release REL-180');
      assert.equal(relNav.hasRel181, false, 'Filtered /releases?filter=blocked must exclude non-blocked release REL-181');
    }
    await desk.context.close();

    // 2. Desktop Light (1440x900, EN)
    const deskLightEn = await openDashboard(browser, { width: 1440, height: 900, theme: 'light', lang: 'en' });
    const enLabels = await deskLightEn.page.evaluate(() => [...document.querySelectorAll('.dash-signal-label')].map(e => e.textContent.trim()));
    assert.ok(enLabels.includes('Release blocked'), `EN signal strip must include Release blocked, got ${enLabels.join(', ')}`);
    assert.ok(enLabels.includes('Delayed'), `EN signal strip must include Delayed, got ${enLabels.join(', ')}`);
    if (CAPTURE_DIR) {
      await deskLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-desktop-light-en.png') });
    }
    await deskLightEn.context.close();

    // 3. Mobile Dark (390x844, KO)
    const mob = await openDashboard(browser, { width: 390, height: 844, theme: 'dark', lang: 'ko' });
    const m = await mob.page.evaluate(() => {
      const wl = document.querySelector('#companion-workloads-panel')?.getBoundingClientRect();
      const strip = document.querySelector('.dash-signal-strip')?.getBoundingClientRect();
      const actions = document.querySelector('.dash-actions')?.getBoundingClientRect();
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        stripVisible: (strip?.height || 0) > 40,
        mobileOrderOk: Boolean(wl && strip && actions && wl.bottom <= strip.top + 4 && strip.bottom <= actions.top + 4),
        blockersVisible: [...document.querySelectorAll('.dash-releases .dash-blocker-item')].filter(el => getComputedStyle(el).display !== 'none').length
      };
    });
    assert.equal(m.overflowX, false, 'Mobile dashboard must not overflow horizontally');
    assert.equal(m.stripVisible, true, 'Mobile signal strip must be visible');
    assert.equal(m.mobileOrderOk, true, 'CASE-NERV-1445: Mobile must keep workloads -> signals -> actions order');
    assert.equal(m.blockersVisible, 2, 'Mobile release blockers must be visible without hiding');
    if (CAPTURE_DIR) {
      await mob.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-mobile-top.png') });
      await mob.page.locator('.dash-actions').scrollIntoViewIfNeeded();
      await mob.page.waitForTimeout(200);
      await mob.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-mobile-lower.png') });
    }
    await mob.context.close();

    // 4. Mobile Light (390x844, EN)
    const mobLightEn = await openDashboard(browser, { width: 390, height: 844, theme: 'light', lang: 'en' });
    const ml = await mobLightEn.page.evaluate(() => ({
      overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
      labels: [...document.querySelectorAll('.dash-signal-label')].map(e => e.textContent.trim()),
      blockersVisible: [...document.querySelectorAll('.dash-releases .dash-blocker-item')].filter(el => getComputedStyle(el).display !== 'none').length
    }));
    assert.equal(ml.overflowX, false, 'Mobile light EN dashboard must not overflow horizontally');
    assert.ok(ml.labels.includes('Release blocked'), 'Mobile light EN must render Release blocked label');
    assert.equal(ml.blockersVisible, 2, 'Mobile light EN release blockers must be visible');
    if (CAPTURE_DIR) {
      await mobLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1398-after-mobile-light-en.png') });
    }
    await mobLightEn.context.close();

    // 5. Loading, Empty & Error states verification
    const loadCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'loading' });
    const loadState = await loadCtx.page.evaluate(() => ({
      slotOrder: [...document.querySelectorAll('.dash > [data-dash-slot]')].map(el => el.dataset.dashSlot),
      stripBusy: document.querySelector('.dash-signal-strip')?.getAttribute('aria-busy') === 'true',
      skeletonCount: document.querySelectorAll('.dash-section-skeleton[aria-busy="true"]').length,
      signalHasEllipsis: [...document.querySelectorAll('.dash-signal-count')].some(el => el.textContent.trim() === '…')
    }));
    assert.deepEqual(loadState.slotOrder, ['topbar', 'workloads', 'signals', 'overview', 'details', 'extensions'], 'Loading skeleton must preserve slot order');
    assert.equal(loadState.stripBusy, true, 'Loading state must mark signal strip aria-busy=true');
    assert.ok(loadState.skeletonCount >= 1, 'Loading state must render section skeletons');
    assert.equal(loadState.signalHasEllipsis, true, 'Loading state must show ellipsis while pending');
    await loadCtx.context.close();

    const emptyCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'empty' });
    const emptyOk = await emptyCtx.page.evaluate(() => document.querySelectorAll('.dash-empty-state').length >= 2);
    assert.equal(emptyOk, true, 'Empty state must render structured .dash-empty-state in Actions & Releases');
    await emptyCtx.context.close();

    const errCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'error' });
    const errOk = await errCtx.page.evaluate(() => document.querySelectorAll('.dash-error-state .dash-inline-retry').length >= 1);
    assert.equal(errOk, true, 'Error state must render structured .dash-error-state with inline Retry button');
    await errCtx.context.close();

    console.log('CASE-NERV-1398 browser E2E PASSED (desktop dark/light KO/EN + mobile dark/light KO/EN + signal filter nav + blocked retry + inline #inbox-drawer + loading/empty/error states)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
