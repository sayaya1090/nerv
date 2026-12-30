'use strict';

// CASE-NERV-1396: Desktop & mobile browser regression for companion workload description
// (.workload-role-desc) and case/routine ratio block (.workload-ratio-block) across all
// 4 ratio states (mixed, cases-only, routines-only, empty), KO/EN, and dark/light themes.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19396';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const AGENTS_I18N_DIR = path.resolve(__dirname, '../agents-ui/src/main/i18n');

const WORKLOADS_FIXTURE = [
  {
    seat_id: 'orders-api',
    display_name: 'orders-api',
    archetype_id: 'backend-dev',
    responsibility: '주문 생성·결제 연동·정산 API 구현 및 장애 대응',
    delegate: 'codex',
    model: 'gpt-5-codex',
    zone: 'secure',
    status: 'running',
    cases_count_24h: 3,
    routines_count_24h: 1,
    active_minutes_24h: 42,
    cases_count_7d: 6,
    routines_count_7d: 2,
    active_minutes_7d: 215,
    current_work: [
      { kind: 'case', id: 'CASE-09', title: '인증 토큰 갱신 경합 수정 (에러율 1.2% → 0%)', status: 'running', at: '2026-12-24T13:15:00Z' }
    ],
    upcoming_work: [
      { kind: 'case', id: 'CASE-18', title: '신규 팀 요금제 출시 준비', status: 'queued', at: '2026-12-24T14:00:00Z' }
    ],
    recent_work: [
      { kind: 'case', id: 'CASE-07', title: '외부 웹훅 처리 실패 시 재전송 차단 해소', status: 'done', at: '2026-12-24T11:40:00Z' }
    ]
  },
  {
    seat_id: 'cases-only-seat',
    display_name: 'cases-only-seat',
    archetype_id: 'core-system',
    delegate: 'claude',
    model: 'claude-sonnet',
    zone: 'secure',
    status: 'running',
    cases_count_24h: 4,
    routines_count_24h: 0,
    active_minutes_24h: 85,
    cases_count_7d: 5,
    routines_count_7d: 0,
    active_minutes_7d: 140,
    current_work: [
      { kind: 'case', id: 'CASE-21', title: '스트림 재연결 커서 복구 검증', status: 'running', at: '2026-12-24T13:20:00Z' }
    ],
    upcoming_work: [],
    recent_work: []
  },
  {
    seat_id: 'routines-only-seat',
    display_name: 'routines-only-seat',
    archetype_id: 'sec-auditor',
    delegate: 'gemini',
    model: 'gemini-pro',
    zone: 'secure',
    status: 'scheduled',
    active_routines_count: 3,
    cases_count_24h: 0,
    routines_count_24h: 2,
    active_minutes_24h: 20,
    cases_count_7d: 0,
    routines_count_7d: 4,
    active_minutes_7d: 60,
    current_work: [],
    upcoming_work: [
      { kind: 'routine', id: 'RT-01', title: '일일 의존성 CVE 취약점 점검', status: 'queued', schedule: '0 9 * * *', at: '2026-12-25T09:00:00Z' }
    ],
    recent_work: []
  },
  {
    seat_id: 'empty-idle-seat',
    display_name: 'empty-idle-seat',
    archetype_id: 'qa-verifier',
    delegate: 'magi',
    model: 'local-qwen',
    zone: 'secure',
    status: 'idle',
    cases_count_24h: 0,
    routines_count_24h: 0,
    active_minutes_24h: 0,
    cases_count_7d: 0,
    routines_count_7d: 0,
    active_minutes_7d: 0,
    current_work: [],
    upcoming_work: [],
    recent_work: []
  }
];

function loadMergedI18n(lang) {
  const base = JSON.parse(fs.readFileSync(path.join(I18N_DIR, `language.${lang}.json`), 'utf8'));
  const agents = JSON.parse(fs.readFileSync(path.join(AGENTS_I18N_DIR, `language.${lang}.json`), 'utf8'));
  return { ...base, ...agents };
}

async function openScreen(browser, { routePath = '/dashboard', width, height, theme = 'dark', lang = 'ko' }) {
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
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1396' });
    if (u.pathname === '/api/menus') {
      return send({
        zone: 'secure',
        role: 'admin',
        manager: true,
        can_operate: true,
        workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: lang === 'en' ? 'Dashboard' : '대시보드' },
          { id: 'agents', path: '/agents', title: lang === 'en' ? 'Runtime' : '런타임 상태' },
          { id: 'seats', path: '/companions', title: lang === 'en' ? 'Companions' : '컴패니언' },
          { id: 'work', path: '/work', title: lang === 'en' ? 'Work' : '업무' }
        ]
      });
    }
    if (u.pathname === '/api/cases') return send({ cases: [], seats: {} });
    if (u.pathname === '/api/routines/runs') return send({ routines: [], runs: [], seats: [] });
    if (u.pathname === '/api/releases') return send({ releases: [] });
    if (u.pathname === '/api/seats') return send({ seats: [], active_runs: [] });
    if (u.pathname === '/api/agents') {
      return send({
        zone: 'secure',
        workspace_id: 'ws-nerv',
        agents: [],
        active_runs: [],
        companion_workloads: WORKLOADS_FIXTURE
      });
    }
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

  await page.goto(`${ORIGIN}${routePath}`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled && window.NervWorkloadModel);
  }, { timeout: 8000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) {
      tok.value = 'dev-token';
      tok.dispatchEvent(new Event('input', { bubbles: true }));
    }
    const form = document.getElementById('login-form');
    if (form) form.requestSubmit();
  });
  await page.waitForSelector('.workload-matrix-row[data-seat-workload="orders-api"] .workload-ratio-block', { timeout: 12000 });
  await page.waitForTimeout(250);
  return { context, page };
}

async function verifyScreen(browser, screenName, routePath) {
  // 1. Desktop Dark (KO) — verify all 4 ratio states & descriptions
  const deskDark = await openScreen(browser, { routePath, width: 1440, height: 900, theme: 'dark', lang: 'ko' });
  const deskMetrics = await deskDark.page.evaluate(() => {
    const getRow = (id) => {
      const tr = document.querySelector(`.workload-matrix-row[data-seat-workload="${id}"]`);
      return {
        desc: tr?.querySelector('.workload-role-desc')?.textContent?.trim() || '',
        ratioState: tr?.querySelector('.workload-ratio-block')?.getAttribute('data-ratio-state') || '',
        ratioTitle: tr?.querySelector('.workload-ratio-title')?.textContent?.trim() || '',
        ratioMinutes: tr?.querySelector('.workload-ratio-minutes')?.textContent?.trim() || '',
        minutesHidden: tr?.querySelector('.workload-ratio-minutes')?.hasAttribute('hidden') || false,
        barAria: tr?.querySelector('.workload-bar')?.getAttribute('aria-label') || '',
        caseWidth: tr?.querySelector('.workload-bar-cases')?.style?.width || '',
        routineWidth: tr?.querySelector('.workload-bar-routines')?.style?.width || '',
        caseText: tr?.querySelector('.workload-ratio-item[data-kind="case"] .workload-ratio-text')?.textContent?.trim() || '',
        routineText: tr?.querySelector('.workload-ratio-item[data-kind="routine"] .workload-ratio-text')?.textContent?.trim() || '',
        legendHidden: tr?.querySelector('.workload-ratio-legend')?.hasAttribute('hidden') || false,
        emptyHidden: tr?.querySelector('.workload-ratio-empty')?.hasAttribute('hidden') || false,
        emptyText: tr?.querySelector('.workload-ratio-empty')?.textContent?.trim() || ''
      };
    };
    return {
      overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
      mixed: getRow('orders-api'),
      casesOnly: getRow('cases-only-seat'),
      routinesOnly: getRow('routines-only-seat'),
      empty: getRow('empty-idle-seat')
    };
  });

  assert.equal(deskMetrics.overflowX, false, `[${screenName}] Desktop must not overflow horizontally`);
  assert.equal(deskMetrics.mixed.desc, '주문 생성·결제 연동·정산 API 구현 및 장애 대응');
  assert.equal(deskMetrics.mixed.ratioState, 'mixed');
  assert.equal(deskMetrics.mixed.caseWidth, '75%');
  assert.equal(deskMetrics.mixed.routineWidth, '25%');
  assert.match(deskMetrics.mixed.caseText, /6건.*75%/);
  assert.match(deskMetrics.mixed.routineText, /2건.*25%/);
  assert.match(deskMetrics.mixed.ratioMinutes, /215분/);

  assert.match(deskMetrics.casesOnly.desc, /수행 중:.*스트림 재연결 커서 복구 검증/);
  assert.equal(deskMetrics.casesOnly.ratioState, 'cases-only');
  assert.equal(deskMetrics.casesOnly.caseWidth, '100%');
  assert.equal(deskMetrics.casesOnly.routineWidth, '0%');

  assert.match(deskMetrics.routinesOnly.desc, /활성 루틴 3건 담당/);
  assert.equal(deskMetrics.routinesOnly.ratioState, 'routines-only');
  assert.equal(deskMetrics.routinesOnly.caseWidth, '0%');
  assert.equal(deskMetrics.routinesOnly.routineWidth, '100%');

  assert.match(deskMetrics.empty.desc, /담당 역할: qa-verifier/);
  assert.equal(deskMetrics.empty.ratioState, 'empty');
  assert.equal(deskMetrics.empty.legendHidden, true);
  assert.equal(deskMetrics.empty.emptyHidden, false);
  assert.equal(deskMetrics.empty.minutesHidden, true);
  assert.match(deskMetrics.empty.emptyText, /선택 기간 내 활동 없음/);

  if (CAPTURE_DIR) {
    await deskDark.page.screenshot({ path: path.join(CAPTURE_DIR, `case-1396-${screenName}-desktop-dark-ko.png`) });
  }
  await deskDark.context.close();

  // 2. Desktop Light (EN) — verify English i18n & light theme
  const deskLightEn = await openScreen(browser, { routePath, width: 1440, height: 900, theme: 'light', lang: 'en' });
  const enCheck = await deskLightEn.page.evaluate(() => ({
    ratioTitle: document.querySelector('.workload-matrix-row[data-seat-workload="orders-api"] .workload-ratio-title')?.textContent?.trim() || '',
    emptyText: document.querySelector('.workload-matrix-row[data-seat-workload="empty-idle-seat"] .workload-ratio-empty')?.textContent?.trim() || '',
    fallbackDesc: document.querySelector('.workload-matrix-row[data-seat-workload="routines-only-seat"] .workload-role-desc')?.textContent?.trim() || ''
  }));
  assert.equal(enCheck.ratioTitle, 'Case · Routine mix');
  assert.equal(enCheck.emptyText, 'No activity in selected period');
  assert.match(enCheck.fallbackDesc, /Owns 3 active routines/);
  if (CAPTURE_DIR) {
    await deskLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, `case-1396-${screenName}-desktop-light-en.png`) });
  }
  await deskLightEn.context.close();

  // 3. Mobile Dark (390x844, KO) — verify mobile card layout & zero horizontal overflow
  const mobDark = await openScreen(browser, { routePath, width: 390, height: 844, theme: 'dark', lang: 'ko' });
  const mobMetrics = await mobDark.page.evaluate(() => {
    const head = document.querySelector('.workload-matrix-row[data-seat-workload="orders-api"] th.workload-row-head');
    const desc = head?.querySelector('.workload-role-desc');
    const ratio = head?.querySelector('.workload-ratio-block');
    const hr = head?.getBoundingClientRect();
    const dr = desc?.getBoundingClientRect();
    const rr = ratio?.getBoundingClientRect();
    return {
      overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
      descVisible: (dr?.height || 0) > 10,
      ratioVisible: (rr?.height || 0) > 20,
      ratioInsideHead: !!(hr && rr && rr.right <= hr.right + 1)
    };
  });
  assert.equal(mobMetrics.overflowX, false, `[${screenName}] Mobile must not overflow horizontally`);
  assert.equal(mobMetrics.descVisible, true, `[${screenName}] Mobile companion description must be visible`);
  assert.equal(mobMetrics.ratioVisible, true, `[${screenName}] Mobile ratio block must be visible`);
  assert.equal(mobMetrics.ratioInsideHead, true, `[${screenName}] Mobile ratio block must fit within row head`);
  if (CAPTURE_DIR) {
    await mobDark.page.screenshot({ path: path.join(CAPTURE_DIR, `case-1396-${screenName}-mobile-dark-ko.png`) });
  }
  await mobDark.context.close();

  // 4. Mobile Light (390x844, EN)
  const mobLightEn = await openScreen(browser, { routePath, width: 390, height: 844, theme: 'light', lang: 'en' });
  const mobLightOk = await mobLightEn.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);
  assert.equal(mobLightOk, true, `[${screenName}] Mobile light EN must not overflow horizontally`);
  if (CAPTURE_DIR) {
    await mobLightEn.page.screenshot({ path: path.join(CAPTURE_DIR, `case-1396-${screenName}-mobile-light-en.png`) });
  }
  await mobLightEn.context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyScreen(browser, 'dashboard', '/dashboard');
    const hasCompiledAgents = fs.existsSync(path.join(WEB_ROOT, 'agents', 'agents.nocache.js'));
    if (hasCompiledAgents) {
      await verifyScreen(browser, 'agents', '/agents');
    }
    console.log(`CASE-NERV-1396 browser regression PASSED (screens: dashboard${hasCompiledAgents ? '+agents' : ''}, desktop/mobile, dark/light, KO/EN, 4 ratio states)`);
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
