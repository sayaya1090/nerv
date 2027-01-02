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
  await page.waitForSelector('.dash-flow .dash-kpi', { timeout: 12000 });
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
      const flowBox = document.querySelector('.dash-flow');
      const actionsBox = document.querySelector('.dash-actions');
      const relBox = document.querySelector('.dash-releases');
      const actionsList = document.querySelector('.dash-actions-list');
      const relBody = document.querySelector('.dash-releases-body');
      const slotOrder = [...document.querySelectorAll('.dash > [data-dash-slot]')].map(el => el.dataset.dashSlot);
      const kpis = Object.fromEntries([...document.querySelectorAll('.dash-flow .dash-kpi')].map(el => [
        el.dataset.flow,
        {
          count: el.querySelector('.dash-kpi-count')?.textContent?.trim(),
          tone: el.dataset.tone,
          zero: el.dataset.zero,
          href: el.getAttribute('href')
        }
      ]));
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        slotOrder,
        hasSignalStrip: Boolean(strip),
        flowAboveWorkloads: !!(flowBox && wl && flowBox.getBoundingClientRect().bottom <= wl.getBoundingClientRect().top + 4),
        flowAboveOverview: !!(flowBox && actionsBox && relBox
          && flowBox.getBoundingClientRect().bottom <= actionsBox.getBoundingClientRect().top + 4
          && flowBox.getBoundingClientRect().bottom <= relBox.getBoundingClientRect().top + 4),
        semanticColors: (() => {
          const dashEl = document.querySelector('.dash');
          const csDash = dashEl ? getComputedStyle(dashEl) : null;
          const runKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="running"]');
          const runCard = document.querySelector('#companion-workloads-panel .workload-kcard.is-running');
          const delayKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="delayed"]');
          const schedKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="scheduled"]');
          const queueCard = document.querySelector('#companion-workloads-panel .workload-kcard.is-queued');
          return {
            infoAccent: csDash?.getPropertyValue('--dash-info-accent').trim() || '',
            successAccent: csDash?.getPropertyValue('--dash-success-accent').trim() || '',
            runKpiBorder: runKpi ? getComputedStyle(runKpi).borderInlineStartColor : '',
            runCardBorder: runCard ? getComputedStyle(runCard).borderLeftColor : '',
            delayKpiBorder: delayKpi ? getComputedStyle(delayKpi).borderInlineStartColor : '',
            schedKpiBorder: schedKpi ? getComputedStyle(schedKpi).borderInlineStartColor : '',
            queueCardBorder: queueCard ? getComputedStyle(queueCard).borderLeftColor : '',
          };
        })(),
        flowSelectCount: document.querySelectorAll('.dash-grid .dash-filter-select').length,
        kpis,
        hasFlowRatio: Boolean(document.querySelector('.dash-flow .dash-flow-ratio')),
        hasFlowTrend7d: Boolean(document.querySelector('.dash-flow .dash-flow-trend[data-flow-trend="7d"]')),
        flowTrendColsCount: document.querySelectorAll('.dash-flow .dash-flow-trend .dash-trend-col').length,
        hasBottleneckSummary: Boolean(document.querySelector('.dash-actions .dash-bottleneck-summary')),
        bottleneckKpiCount: document.querySelectorAll('.dash-actions .dash-bottleneck-kpi').length,
        hasBottleneckBar: Boolean(document.querySelector('.dash-actions .dash-bottleneck-bar')),
        bottleneckChipsCount: document.querySelectorAll('.dash-actions .dash-bottleneck-cat').length,
        hasInboxHeaderLink: Boolean(document.querySelector('.dash-actions .dash-section-head a[href*="/inbox"]')),
        perRowShortcutButtons: document.querySelectorAll('.dash-actions .dash-action-quick-btn, .dash-actions .dash-action-retry-btn').length,
        visibleActionRows: document.querySelectorAll('.dash-actions .dash-row, .dash-actions article').length,
        hasOverflowLink: !!document.querySelector('.dash-actions-overflow-link'),
        actionsOverflowY: actionsList ? getComputedStyle(actionsList).overflowY : '',
        releasesOverflowY: relBody ? getComputedStyle(relBody).overflowY : '',
        hasActiveReleaseGroup: !!document.querySelector('.dash-releases .dash-release-group[data-release-group="active"]'),
        activeReleaseFocusCount: document.querySelectorAll('.dash-releases .dash-release-focus').length,
        activeReleaseCardsCount: document.querySelectorAll('.dash-releases .dash-release-card').length,
        releaseMetricCardsCount: document.querySelectorAll('.dash-releases .dash-release-metric-card').length,
        activeReleaseText: document.querySelector('.dash-releases .dash-release-focus')?.textContent || '',
        hasCurrentStageHighlight: !!document.querySelector('.dash-releases .dash-stage-node[data-current="true"]'),
        hasReleaseGateProgress: !!document.querySelector('.dash-releases .dash-gate-progress'),
        hasReleaseNextAction: !!document.querySelector('.dash-releases .dash-release-next-action'),
        visibleBlockersCount: document.querySelectorAll('.dash-releases .dash-blocker-item').length,
        hasMoreBlockers: !!document.querySelector('.dash-releases .dash-blocker-more')
      };
    });

    assert.equal(d.overflowX, false, 'Desktop must not overflow horizontally');
    assert.deepEqual(d.slotOrder, ['topbar', 'overview', 'workloads', 'signals', 'details', 'extensions']);
    assert.equal(d.hasSignalStrip, false, 'CASE-NERV-1501: duplicate standalone signal strip must be removed');
    assert.equal(d.flowAboveWorkloads, true, 'CASE-NERV-1575: Work Flow must appear at top above Companion Workloads');
    assert.equal(d.flowAboveOverview, true, 'Work Flow summary must appear directly above Bottleneck Summary & Releases');
    assert.notEqual(d.semanticColors.infoAccent, d.semanticColors.successAccent, 'CASE-NERV-1575: info accent must be visually distinct from success accent');
    if (d.semanticColors.runKpiBorder && d.semanticColors.runCardBorder) {
      assert.equal(d.semanticColors.runKpiBorder, d.semanticColors.runCardBorder, 'CASE-NERV-1575: running KPI and running workload card must share unified info accent');
    }
    if (d.semanticColors.schedKpiBorder && d.semanticColors.queueCardBorder) {
      assert.equal(d.semanticColors.schedKpiBorder, d.semanticColors.queueCardBorder, 'CASE-NERV-1575: scheduled KPI and queued workload card must share unified neutral accent');
    }
    if (d.semanticColors.delayKpiBorder && d.semanticColors.queueCardBorder) {
      assert.notEqual(d.semanticColors.delayKpiBorder, d.semanticColors.queueCardBorder, 'CASE-NERV-1575: queued workload card (neutral) must be visually distinct from delayed/warn KPI');
    }
    assert.equal(d.flowSelectCount, 0, 'Heavy 3-dropdown Work Flow bar must not appear on /dashboard');
    assert.equal(d.kpis.delayed.count, '1');
    assert.match(d.kpis.delayed.href, /\/work\/runs\?flow=1&status=delayed(&|$)/);
    assert.equal(d.kpis.running.count, '2', 'Work Flow running count must match Companion Workloads (2)');
    assert.match(d.kpis.running.href, /\/work\/runs\?flow=1&status=running(&|$)/);
    assert.equal(d.kpis.failed.count, '1');
    assert.match(d.kpis.failed.href, /\/work\/runs\?flow=1&status=failed(&|$)/);
    assert.equal(d.kpis.failed.zero, 'false');
    assert.match(d.kpis.scheduled.href, /\/work\/runs\?flow=1&status=scheduled(&|$)/);
    assert.equal(d.hasFlowRatio, true, 'Work Flow summary must render proportional status ratio bar');
    assert.equal(d.hasFlowTrend7d, true, 'CASE-NERV-1501: Work Flow summary must render 7-day trend bar');
    assert.equal(d.flowTrendColsCount, 7, 'CASE-NERV-1501: 7-day trend must render 7 daily columns');
    assert.equal(d.hasBottleneckSummary, true, 'CASE-NERV-1528: Actions card must render pure bottleneck summary');
    assert.equal(d.bottleneckKpiCount, 4, 'CASE-NERV-1528: Bottleneck summary must render 4 KPI tiles');
    assert.equal(d.hasBottleneckBar, true, 'CASE-NERV-1528: Bottleneck summary must render category distribution bar');
    assert.equal(d.bottleneckChipsCount, 3, 'CASE-NERV-1528: Bottleneck summary must render 3 category breakdown rows');
    assert.equal(d.hasInboxHeaderLink, true, 'CASE-NERV-1528: Single inbox entry link must live in section header');
    assert.equal(d.perRowShortcutButtons, 0, 'CASE-NERV-1528: Per-row shortcut buttons must be removed');
    assert.equal(d.visibleActionRows, 0, 'CASE-NERV-1528: Individual action rows must be completely removed');
    assert.equal(d.hasOverflowLink, false, 'CASE-NERV-1528: Overflow list link must be removed');
    assert.notEqual(d.actionsOverflowY, 'auto', 'Action Required must not clip inside scrollable box');
    assert.notEqual(d.releasesOverflowY, 'auto', 'Releases must not clip inside scrollable box');
    assert.equal(d.hasActiveReleaseGroup, true, 'CASE-NERV-1528: Releases must render active release group');
    assert.equal(d.activeReleaseFocusCount, 1, 'CASE-NERV-1528: Releases must render 1 top-priority active release focus board');
    assert.equal(d.activeReleaseCardsCount, 1, 'CASE-NERV-1528: Multi-card release list must be replaced by 1 focus board');
    assert.equal(d.releaseMetricCardsCount, 3, 'CASE-NERV-1528: Release focus board must render 3 metric cards (gates, cases, PRs)');
    assert.match(d.activeReleaseText, /v1\.8\.0/, 'CASE-NERV-1528: Focus board must display top active version');
    assert.equal(d.hasCurrentStageHighlight, true, 'CASE-NERV-1528: Focus board must highlight current stage');
    assert.equal(d.hasReleaseGateProgress, true, 'CASE-NERV-1528: Focus board must display milestone progress');
    assert.equal(d.hasReleaseNextAction, true, 'CASE-NERV-1528: Focus board must show next action');
    assert.equal(d.visibleBlockersCount, 2, 'Releases must show top 2 blocker lines');
    assert.equal(d.hasMoreBlockers, true, 'Releases must show +N more link for remaining blockers');

    if (CAPTURE_DIR) {
      await desk.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-desktop-top.png') });
    }

    await desk.page.locator('.dash-actions').scrollIntoViewIfNeeded();
    await desk.page.waitForTimeout(200);
    if (CAPTURE_DIR) {
      await desk.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-desktop-lower.png') });
    }

    const goBackToDashboard = async () => {
      await desk.page.locator('nav a[href*="/dashboard"], .nav-rail a[href*="/dashboard"], a[data-menu="dashboard"]').first().click();
      await desk.page.waitForSelector('.dash-flow .dash-kpi', { timeout: 8000 });
      await desk.page.waitForTimeout(150);
    };

    // 1) delayed -> /work/runs?flow=1&status=delayed
    await desk.page.locator('.dash-flow .dash-kpi[data-flow="delayed"]').click();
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
    await desk.page.locator('.dash-flow .dash-kpi[data-flow="running"]').click();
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
    await desk.page.locator('.dash-flow .dash-kpi[data-flow="failed"]').click();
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
    await desk.page.locator('.dash-flow .dash-kpi[data-flow="scheduled"]').click();
    await desk.page.waitForFunction(() => location.pathname.endsWith('/work/runs') && new URLSearchParams(location.search).get('status') === 'scheduled', { timeout: 8000 });
    await desk.page.waitForSelector('.dash-flow .dash-row', { timeout: 8000 });
    flowNav = await desk.page.evaluate(() => ({
      statusVal: document.querySelector('.dash-flow md-outlined-select[name="status"]')?.value || '',
      rowsText: [...document.querySelectorAll('.dash-flow .dash-row')].map(el => el.textContent.trim()).join(' | ')
    }));
    assert.equal(flowNav.statusVal, 'scheduled');
    assert.match(flowNav.rowsText, /RT-1/);

    // 5) Single inbox header entry in .dash-actions -> /inbox
    const hasInboxGwt = fs.existsSync(path.join(WEB_ROOT, 'inbox', 'inbox.nocache.js'));
    if (hasInboxGwt) {
      await goBackToDashboard();
      await desk.page.locator('.dash-actions .dash-section-head a[href*="/inbox"]').click();
      await desk.page.waitForFunction(() => location.pathname.endsWith('/inbox'), { timeout: 8000 });
    }
    await desk.context.close();

    // 2. Desktop Light (1440x900, EN)
    const deskLightEn = await openDashboard(browser, { width: 1440, height: 900, theme: 'light', lang: 'en' });
    const enText = await deskLightEn.page.locator('.dash-actions').innerText();
    assert.match(enText, /Awaiting approval|Blocked & failed|Deploy\/merge failures/i, `EN bottleneck summary must show localized categories, got ${enText}`);
    if (CAPTURE_DIR) {
      await deskLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-desktop-light-en.png') });
    }
    await deskLightEn.context.close();

    // 3. Mobile Dark (390x844, KO)
    const mob = await openDashboard(browser, { width: 390, height: 844, theme: 'dark', lang: 'ko' });
    const m = await mob.page.evaluate(() => {
      const wl = document.querySelector('#companion-workloads-panel')?.getBoundingClientRect();
      const actions = document.querySelector('.dash-actions')?.getBoundingClientRect();
      const flow = document.querySelector('.dash-flow')?.getBoundingClientRect();
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        hasSignalStrip: Boolean(document.querySelector('.dash-signal-strip')),
        mobileOrderOk: Boolean(wl && actions && flow && flow.bottom <= actions.top + 4 && actions.bottom <= wl.top + 4),
        blockersVisible: [...document.querySelectorAll('.dash-releases .dash-blocker-item')].filter(el => getComputedStyle(el).display !== 'none').length
      };
    });
    assert.equal(m.overflowX, false, 'Mobile dashboard must not overflow horizontally');
    assert.equal(m.hasSignalStrip, false, 'Mobile must not render duplicate signal strip');
    assert.equal(m.mobileOrderOk, true, 'CASE-NERV-1575: Mobile must keep flow -> actions -> workloads order');
    assert.equal(m.blockersVisible, 2, 'Mobile release blockers must be visible without hiding');
    if (CAPTURE_DIR) {
      await mob.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-mobile-top.png') });
      await mob.page.locator('.dash-actions').scrollIntoViewIfNeeded();
      await mob.page.waitForTimeout(200);
      await mob.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-mobile-lower.png') });
    }
    await mob.context.close();

    // 4. Mobile Light (390x844, EN)
    const mobLightEn = await openDashboard(browser, { width: 390, height: 844, theme: 'light', lang: 'en' });
    const ml = await mobLightEn.page.evaluate(() => ({
      overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
      actionsText: document.querySelector('.dash-actions')?.innerText || '',
      blockersVisible: [...document.querySelectorAll('.dash-releases .dash-blocker-item')].filter(el => getComputedStyle(el).display !== 'none').length
    }));
    assert.equal(ml.overflowX, false, 'Mobile light EN dashboard must not overflow horizontally');
    assert.match(ml.actionsText, /Awaiting approval|Blocked & failed/i, 'Mobile light EN must render localized bottleneck chips');
    assert.equal(ml.blockersVisible, 2, 'Mobile light EN release blockers must be visible');
    if (CAPTURE_DIR) {
      await mobLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1501-after-mobile-light-en.png') });
    }
    await mobLightEn.context.close();

    // 5. Loading, Empty (Healthy) & Error states verification
    const loadCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'loading' });
    const loadState = await loadCtx.page.evaluate(() => ({
      slotOrder: [...document.querySelectorAll('.dash > [data-dash-slot]')].map(el => el.dataset.dashSlot),
      flowBusy: document.querySelector('.dash-flow')?.getAttribute('aria-busy') === 'true',
      skeletonCount: document.querySelectorAll('.dash-section-skeleton[aria-busy="true"]').length,
      kpiHasEllipsis: [...document.querySelectorAll('.dash-kpi-count')].some(el => el.textContent.trim() === '…')
    }));
    assert.deepEqual(loadState.slotOrder, ['topbar', 'overview', 'workloads', 'signals', 'details', 'extensions'], 'CASE-NERV-1575: Loading skeleton must preserve slot order');
    assert.equal(loadState.flowBusy, true, 'Loading state must mark work flow card aria-busy=true');
    assert.ok(loadState.skeletonCount >= 1, 'Loading state must render section skeletons');
    assert.equal(loadState.kpiHasEllipsis, true, 'Loading state must show ellipsis while pending');
    await loadCtx.context.close();

    const emptyCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'empty' });
    const emptyOk = await emptyCtx.page.evaluate(() => ({
      emptyCount: document.querySelectorAll('.dash-empty-state').length,
      hasHealthy: Boolean(document.querySelector('.dash-actions .dash-healthy-state'))
    }));
    assert.ok(emptyOk.emptyCount >= 2, 'Empty state must render structured .dash-empty-state in Actions & Releases');
    assert.equal(emptyOk.hasHealthy, true, 'CASE-NERV-1501: 0 actions must render healthy status state');
    await emptyCtx.context.close();

    const errCtx = await openDashboard(browser, { width: 1440, height: 900, theme: 'dark', lang: 'ko', mode: 'error' });
    const errOk = await errCtx.page.evaluate(() => document.querySelectorAll('.dash-error-state .dash-inline-retry').length >= 1);
    assert.equal(errOk, true, 'Error state must render structured .dash-error-state with inline Retry button');
    await errCtx.context.close();

    // 6. CASE-NERV-1575: Full 8-matrix verification (1440/390 x ko/en x light/dark)
    // Verifies slot order, flow-at-top alignment, 0px horizontal overflow, all 5 semantic tones consistent across sections, and pageerror=0
    const matrix1575 = [
      { width: 1440, height: 900, lang: 'ko', theme: 'light' },
      { width: 1440, height: 900, lang: 'ko', theme: 'dark' },
      { width: 1440, height: 900, lang: 'en', theme: 'light' },
      { width: 1440, height: 900, lang: 'en', theme: 'dark' },
      { width: 390, height: 844, lang: 'ko', theme: 'light' },
      { width: 390, height: 844, lang: 'ko', theme: 'dark' },
      { width: 390, height: 844, lang: 'en', theme: 'light' },
      { width: 390, height: 844, lang: 'en', theme: 'dark' },
    ];
    for (const cfg of matrix1575) {
      const mPageErrors = [];
      const res = await openDashboard(browser, cfg);
      res.page.on('pageerror', (e) => mPageErrors.push(String(e)));
      const chk = await res.page.evaluate(() => {
        const slotOrder = [...document.querySelectorAll('.dash > [data-dash-slot]')].map(el => el.dataset.dashSlot);
        const flow = document.querySelector('.dash-flow')?.getBoundingClientRect();
        const actions = document.querySelector('.dash-actions')?.getBoundingClientRect();
        const rel = document.querySelector('.dash-releases')?.getBoundingClientRect();
        const wl = document.querySelector('#companion-workloads-panel')?.getBoundingClientRect();
        const resolveVar = (cssVar) => {
          const probe = document.createElement('span');
          probe.style.color = `var(${cssVar})`;
          const dash = document.querySelector('.dash') || document.body;
          dash.appendChild(probe);
          const rgb = getComputedStyle(probe).color;
          probe.remove();
          return rgb;
        };
        const tInfo = resolveVar('--dash-info-accent');
        const tSuccess = resolveVar('--dash-success-accent');
        const tWarn = resolveVar('--dash-warn-accent');
        const tError = resolveVar('--dash-error-accent');
        const tNeutral = resolveVar('--dash-neutral-accent');

        const runKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="running"]');
        const delayKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="delayed"]');
        const failKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="failed"]');
        const schedKpi = document.querySelector('.dash-flow .dash-kpi[data-flow="scheduled"]');
        const runSeg = document.querySelector('.dash-ratio-seg[data-ratio-flow="running"]');
        const delaySeg = document.querySelector('.dash-ratio-seg[data-ratio-flow="delayed"]');
        const failSeg = document.querySelector('.dash-ratio-seg[data-ratio-flow="failed"]');
        const schedSeg = document.querySelector('.dash-ratio-seg[data-ratio-flow="scheduled"]');
        const runCard = document.querySelector('#companion-workloads-panel .workload-kcard.is-running');
        const queueCard = document.querySelector('#companion-workloads-panel .workload-kcard.is-queued');
        const queueBadge = document.querySelector('#companion-workloads-panel .workload-kcard.is-queued .workload-kcard-state');
        const doneCard = document.querySelector('#companion-workloads-panel .workload-kcard.is-done');
        const relFocus = document.querySelector('.dash-releases .dash-release-focus');
        const errBottleneckSeg = document.querySelector('.dash-bottleneck-seg[data-tone="error"]');
        return {
          slotOrder,
          overflowPx: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
          flowTopOk: Boolean(flow && actions && rel && wl
            && flow.bottom <= actions.top + 4
            && flow.bottom <= rel.top + 4
            && flow.bottom <= wl.top + 4),
          tokens: { tInfo, tSuccess, tWarn, tError, tNeutral },
          info: {
            kpi: runKpi ? getComputedStyle(runKpi).borderInlineStartColor : '',
            seg: runSeg ? getComputedStyle(runSeg).backgroundColor : '',
            card: runCard ? getComputedStyle(runCard).borderLeftColor : '',
          },
          success: {
            card: doneCard ? getComputedStyle(doneCard).borderLeftColor : '',
          },
          warn: {
            kpi: delayKpi ? getComputedStyle(delayKpi).borderInlineStartColor : '',
            seg: delaySeg ? getComputedStyle(delaySeg).backgroundColor : '',
            relFocus: relFocus && relFocus.dataset.tone === 'blocked' ? getComputedStyle(relFocus).borderInlineStartColor : '',
          },
          error: {
            kpi: failKpi ? getComputedStyle(failKpi).borderInlineStartColor : '',
            seg: failSeg ? getComputedStyle(failSeg).backgroundColor : '',
            bSeg: errBottleneckSeg ? getComputedStyle(errBottleneckSeg).backgroundColor : '',
          },
          neutral: {
            kpi: schedKpi ? getComputedStyle(schedKpi).borderInlineStartColor : '',
            seg: schedSeg ? getComputedStyle(schedSeg).backgroundColor : '',
            card: queueCard ? getComputedStyle(queueCard).borderLeftColor : '',
            badgeTone: queueBadge ? queueBadge.getAttribute('data-tone') : '',
          },
        };
      });
      const tag = `${cfg.width}px/${cfg.lang}/${cfg.theme}`;
      assert.deepEqual(chk.slotOrder, ['topbar', 'overview', 'workloads', 'signals', 'details', 'extensions'], `${tag}: slotOrder`);
      assert.equal(chk.overflowPx, 0, `${tag}: horizontal overflow must be 0px`);
      assert.equal(chk.flowTopOk, true, `${tag}: Work Flow must be at top above actions/releases/workloads`);
      assert.notEqual(chk.tokens.tInfo, chk.tokens.tSuccess, `${tag}: info and success must be distinct`);
      assert.notEqual(chk.tokens.tNeutral, chk.tokens.tWarn, `${tag}: neutral and warn must be distinct`);
      assert.equal(chk.info.kpi, chk.tokens.tInfo, `${tag}: running KPI uses info accent`);
      if (chk.info.seg) assert.equal(chk.info.seg, chk.tokens.tInfo, `${tag}: running ratio seg uses info accent`);
      if (chk.info.card) assert.equal(chk.info.card, chk.tokens.tInfo, `${tag}: running workload card uses info accent`);
      if (chk.success.card) assert.equal(chk.success.card, chk.tokens.tSuccess, `${tag}: done workload card uses success accent`);
      assert.equal(chk.warn.kpi, chk.tokens.tWarn, `${tag}: delayed KPI uses warn accent`);
      if (chk.warn.seg) assert.equal(chk.warn.seg, chk.tokens.tWarn, `${tag}: delayed ratio seg uses warn accent`);
      if (chk.warn.relFocus) assert.equal(chk.warn.relFocus, chk.tokens.tWarn, `${tag}: blocked release focus uses warn accent`);
      assert.equal(chk.error.kpi, chk.tokens.tError, `${tag}: failed KPI uses error accent`);
      if (chk.error.seg) assert.equal(chk.error.seg, chk.tokens.tError, `${tag}: failed ratio seg uses error accent`);
      if (chk.error.bSeg) assert.equal(chk.error.bSeg, chk.tokens.tError, `${tag}: error bottleneck seg uses error accent`);
      assert.equal(chk.neutral.kpi, chk.tokens.tNeutral, `${tag}: scheduled KPI uses neutral accent`);
      if (chk.neutral.seg) assert.equal(chk.neutral.seg, chk.tokens.tNeutral, `${tag}: scheduled ratio seg uses neutral accent`);
      if (chk.neutral.card) assert.equal(chk.neutral.card, chk.tokens.tNeutral, `${tag}: queued workload card uses neutral accent`);
      if (chk.neutral.badgeTone) assert.equal(chk.neutral.badgeTone, 'neutral', `${tag}: queued workload badge tone must be neutral`);
      assert.equal(mPageErrors.length, 0, `${tag}: pageerror must be 0 (${mPageErrors.join('; ')})`);
      console.log(`PASS 1575-matrix (${tag}): slots=ok top=flow overflow=0 5-tones=consistent(info!=success,queued=neutral!=warn) pageerrors=0`);
      await res.context.close();
    }

    console.log('CASE-NERV-1398 browser E2E PASSED (desktop dark/light KO/EN + mobile dark/light KO/EN + signal filter nav + blocked retry + inline #inbox-drawer + loading/empty/error states + 1575 8-matrix)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
