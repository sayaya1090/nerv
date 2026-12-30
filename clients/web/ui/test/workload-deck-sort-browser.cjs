'use strict';

// CASE-NERV-1366: Desktop & mobile browser regression for /dashboard card deck numeric sort order.
// Verifies that scrambled queue_position order (10, 13, 1, 2, 3) renders in numeric ascending
// order (1, 2, 3, 10, 13) both in stacked top card and expanded deck list on desktop & mobile.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19066';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');

const SCRAMBLED_WORKLOADS = [{
  seat_id: 'dev-alpha',
  display_name: 'Core Dev',
  delegate: 'codex',
  model: 'gpt-5',
  status: 'scheduled',
  cases_count_24h: 5,
  routines_count_24h: 1,
  upcoming_total: 7,
  current_work: [],
  recent_work: [],
  upcoming_work: [
    { kind: 'case', id: 'CASE-10', title: '열 번째 대기 케이스', status: 'queued', queue_position: 10 },
    { kind: 'case', id: 'CASE-13', title: '열세 번째 대기 케이스', status: 'queued', queue_position: 13 },
    { kind: 'routine', id: 'RT-1', title: '정기 점검 루틴', status: 'scheduled', schedule: '0 9 * * *' },
    { kind: 'case', id: 'CASE-1', title: '첫 번째 대기 케이스', status: 'queued', queue_position: 1 },
    { kind: 'case', id: 'CASE-WAIT', title: '선행 조건 대기 케이스', status: 'queued' },
    { kind: 'case', id: 'CASE-2', title: '두 번째 대기 케이스', status: 'queued', queue_position: 2 },
    { kind: 'case', id: 'CASE-3', title: '세 번째 대기 케이스', status: 'queued', queue_position: 3 },
  ],
}];

async function openDashboard(browser, { width, height }) {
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

  await page.route('**/*', async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });

    if (u.pathname === '/auth/options') return send({});
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1366' });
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
          { id: 'seats', path: '/companions', title: '컴패니언' },
          { id: 'work', path: '/work', title: '업무' },
          { id: 'releases', path: '/releases', title: '릴리즈' },
        ],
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
        companion_workloads: SCRAMBLED_WORKLOADS,
      });
    }
    if (u.pathname.startsWith('/api/')) return send({});
    if (u.pathname.startsWith('/i18n/')) {
      const f = path.join(I18N_DIR, path.basename(u.pathname));
      if (fs.existsSync(f)) return route.fulfill({ path: f });
    }
    if (u.pathname === '/shell/shell.nocache.js') {
      const built = path.join(WEB_ROOT, u.pathname);
      if (fs.existsSync(built) && fs.statSync(built).isFile()) return route.fulfill({ path: built });
      return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.start();' });
    }
    const file = path.join(WEB_ROOT, u.pathname);
    if (u.pathname !== '/' && fs.existsSync(file) && fs.statSync(file).isFile()) {
      return route.fulfill({ path: file });
    }
    if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
      return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
    }
    return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
  });

  await page.goto(ORIGIN + '/dashboard', { waitUntil: 'load' });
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
  await page.waitForSelector('tr[data-seat-workload="dev-alpha"]', { timeout: 12000 });
  return { context, page };
}

async function verifyViewport(browser, { width, height, tag }) {
  const { context, page } = await openDashboard(browser, { width, height });
  try {
    if (width <= 720) {
      const qTab = page.locator('.workload-mobile-chip[data-mobile-tab="queued"], [data-workload-mobile-status="queued"]').first();
      if (await qTab.count() > 0) await qTab.click();
    }

    // 1. Stacked deck top card must be CASE-1 (대기 #1), not CASE-10 (대기 #10)
    const stackedTop = await page.evaluate(() => {
      const row = document.querySelector('tr[data-seat-workload="dev-alpha"]');
      const cell = row && row.querySelector('td.workload-cell[data-workload-col="queued"]');
      const top = cell && cell.querySelector('.workload-deck-top');
      const state = top && top.querySelector('.workload-kcard-state');
      const title = top && top.querySelector('.workload-kcard-title');
      return {
        state: state ? state.textContent.trim() : '',
        title: title ? title.textContent.trim() : '',
      };
    });
    assert.match(stackedTop.state, /#1\b/, `[${tag}] stacked top card must be #1, got ${JSON.stringify(stackedTop)}`);
    assert.equal(stackedTop.title, '첫 번째 대기 케이스', `[${tag}] stacked top card title mismatch`);

    // 2. Expand deck via keyboard Enter and assert numeric ascending order
    const trigger = page.locator('tr[data-seat-workload="dev-alpha"] td.workload-cell[data-workload-col="queued"] .workload-deck-trigger');
    await trigger.focus();
    await page.keyboard.press('Enter');
    await page.waitForSelector('tr[data-seat-workload="dev-alpha"] .workload-deck.is-expanded .workload-deck-list .workload-kcard', { timeout: 5000 });
    await page.waitForTimeout(200);

    const expanded = await page.evaluate(() => {
      const row = document.querySelector('tr[data-seat-workload="dev-alpha"]');
      const cards = [...row.querySelectorAll('td.workload-cell[data-workload-col="queued"] .workload-deck-list .workload-kcard')];
      return {
        ids: cards.map(c => c.getAttribute('data-work-id')),
        states: cards.map(c => (c.querySelector('.workload-kcard-state')?.textContent || '').trim()),
        overflowPx: Math.max(0, document.documentElement.scrollWidth - window.innerWidth),
      };
    });

    assert.deepEqual(
      expanded.ids,
      ['CASE-1', 'CASE-2', 'CASE-3', 'CASE-10', 'CASE-13', 'CASE-WAIT', 'RT-1'],
      `[${tag}] expanded card deck must be sorted 1, 2, 3, 10, 13, unqueued, routine; got ${JSON.stringify(expanded)}`
    );
    assert.ok(expanded.overflowPx <= 1, `[${tag}] horizontal overflow detected: ${expanded.overflowPx}px`);

    if (CAPTURE_DIR) {
      const deckEl = page.locator('tr[data-seat-workload="dev-alpha"] .workload-deck.is-expanded').first();
      await deckEl.scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(CAPTURE_DIR, `deck-1366-after-${tag}.png`) });
    }
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyViewport(browser, { width: 1440, height: 900, tag: 'desktop-1440' });
    await verifyViewport(browser, { width: 390, height: 844, tag: 'mobile-390' });
    console.log('PASS CASE-NERV-1366 dashboard card deck numeric sort (desktop 1440px + mobile 390px)');
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
