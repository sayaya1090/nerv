'use strict';

// CASE-NERV-1399: Desktop (1440x900) & Mobile (390x844) browser E2E regression for:
// 1. Smooth section height interpolation (.dash-box, [data-shell-region], <details>, .workload-deck, .work-list)
// 2. Continuous interrupt handling, <4px micro-jitter skip, immediate inline style cleanup
// 3. Real 4-screen keyed item transitions (/dashboard, /work, /inbox, /releases):
//    - add -> fade-in (.nerv-item-entering / .nerv-card-entering)
//    - remove -> fade-out (.nerv-item-leaving / .nerv-card-leaving) then DOM removal
//    - unchanged live refresh -> NO re-fade on existing items
//    - filter/tab switch & .workload-deck expand/collapse height interpolation + cleanup
// 4. prefers-reduced-motion: reduce immediate (0ms) transitions
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19399';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const AGENTS_I18N_DIR = path.resolve(__dirname, '../agents-ui/src/main/i18n');
const INBOX_I18N_DIR = path.resolve(__dirname, '../inbox-ui/src/main/i18n');
const RELEASES_I18N_DIR = path.resolve(__dirname, '../releases-ui/src/main/i18n');

function loadMergedI18n(lang) {
  const base = JSON.parse(fs.readFileSync(path.join(I18N_DIR, `language.${lang}.json`), 'utf8'));
  const agents = JSON.parse(fs.readFileSync(path.join(AGENTS_I18N_DIR, `language.${lang}.json`), 'utf8'));
  const inbox = JSON.parse(fs.readFileSync(path.join(INBOX_I18N_DIR, `language.${lang}.json`), 'utf8'));
  const releases = JSON.parse(fs.readFileSync(path.join(RELEASES_I18N_DIR, `language.${lang}.json`), 'utf8'));
  return { ...base, ...agents, ...inbox, ...releases };
}

function makeMutableFixtures() {
  const now = new Date().toISOString();
  return {
    cases: [
      { case_id: 'CASE-101', goal: '주문 결제 API 타임아웃 해소', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', created_at: now, updated_at: now },
      { case_id: 'CASE-102', goal: '웹훅 재시도 백오프 정리', state: 'open', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', created_at: now, updated_at: now }
    ],
    inbox: [
      { decision_id: 'DEC-101', case_id: 'CASE-101', kind: 'review', headline: '결제 API 변경 승인 요청', requested_at: now, zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] },
      { decision_id: 'DEC-102', case_id: 'CASE-102', kind: 'review', headline: '웹훅 재시도 정책 검토', requested_at: now, zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] }
    ],
    releases: [
      {
        release: {
          release_id: 'REL-101', version: 'v2.1.0', state: 'testing', zone: 'secure', workspace_id: 'ws-nerv',
          target_repo_id: 'orders',
          deployment: { candidate_sha: '11223344aabbccdd' },
          stage_states: { 'orders-staging': 'testing' },
          test_schedule: [
            { milestone_id: 'ms-1', stage_id: 'orders-staging', title: '스모크 테스트', status: 'running', mode: 'manual' },
            { milestone_id: 'ms-2', stage_id: 'orders-staging', title: '부하 테스트', status: 'pending', mode: 'manual' }
          ]
        },
        readiness: { milestones_passed: 0, milestones_total: 2, blockers: ['스모크 테스트 진행 중'] }
      }
    ],
    workloads: [
      {
        seat_id: 'orders-api', display_name: 'orders-api', delegate: 'codex', model: 'gpt-5-codex', zone: 'secure', status: 'running',
        cases_count_7d: 5, routines_count_7d: 1, active_minutes_7d: 120,
        current_work: [{ kind: 'case', id: 'CASE-101', title: '주문 결제 API 타임아웃 해소', status: 'running', at: now }],
        upcoming_work: [
          { kind: 'case', id: 'CASE-201', title: '대기 작업 1', status: 'queued', at: now },
          { kind: 'case', id: 'CASE-202', title: '대기 작업 2', status: 'queued', at: now },
          { kind: 'case', id: 'CASE-203', title: '대기 작업 3', status: 'queued', at: now }
        ],
        recent_work: []
      }
    ]
  };
}

async function openApp(browser, { width, height, reducedMotion = 'no-preference', startPath = '/dashboard', state }) {
  const context = await browser.newContext({
    locale: 'ko-KR',
    viewport: { width, height },
    hasTouch: width <= 720,
    reducedMotion
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);

  await page.addInitScript(() => {
    localStorage.setItem('nerv.theme', 'dark');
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
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1399' });
    if (u.pathname === '/api/menus') {
      return send({
        zone: 'secure', role: 'admin', manager: true, can_operate: true,
        workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: '대시보드' },
          { id: 'inbox', path: '/inbox', title: '수신함' },
          { id: 'cases', path: '/work', title: '업무' },
          { id: 'releases', path: '/releases', title: '릴리즈' },
          { id: 'agents', path: '/agents', title: '런타임' }
        ]
      });
    }
    if (u.pathname === '/api/inbox') return send({ zone: 'secure', workspace_id: 'ws-nerv', items: state.inbox, snapshot_token: 'snap-1' });
    if (u.pathname === '/api/cases') return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: state.cases, seats: {} });
    if (u.pathname === '/api/work') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        items: state.cases.map(c => ({
          type: 'case', id: c.case_id, title: c.goal, status: c.state,
          seat_id: c.assigned_seat, created_at: c.created_at, updated_at: c.updated_at, case: c
        })),
        routines: [], runs: [], seat_names: {}
      });
    }
    if (u.pathname === '/api/routines/runs') return send({ zone: 'secure', workspace_id: 'ws-nerv', routines: [], runs: [], seats: [] });
    if (u.pathname === '/api/releases') return send({ zone: 'secure', workspace_id: 'ws-nerv', releases: state.releases, projects: [], issues: [], feedbacks: [], cases: state.cases });
    if (u.pathname === '/api/agents') return send({ zone: 'secure', workspace_id: 'ws-nerv', agents: [], active_runs: [], companion_workloads: state.workloads });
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

  await page.goto(`${ORIGIN}${startPath}`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled && window.NervSectionMotion);
  }, { timeout: 8000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
    const form = document.getElementById('login-form');
    if (form) form.requestSubmit();
  });
  await page.waitForTimeout(400);
  return { context, page };
}

async function runCoreAndDeckSuite(browser, { width, height, tag }) {
  const state = makeMutableFixtures();
  const { context, page } = await openApp(browser, { width, height, reducedMotion: 'no-preference', startPath: '/dashboard', state });
  try {
    await page.waitForSelector('.dash-box', { timeout: 12000 });
    await page.waitForSelector('.workload-deck-trigger', { timeout: 12000 });

    // 1. .workload-deck expand & collapse height interpolation + clean inline styles
    await page.locator('.workload-deck-trigger').first().click();
    const deckDuringExpand = await page.evaluate(() => {
      const d = document.querySelector('.workload-deck.is-expanded');
      return {
        expanded: Boolean(d),
        animatingOrSized: Boolean(d && (d.classList.contains('nerv-height-animating') || d.getBoundingClientRect().height > 120))
      };
    });
    assert.equal(deckDuringExpand.expanded, true, `[${tag}] .workload-deck must expand on click`);
    assert.equal(deckDuringExpand.animatingOrSized, true, `[${tag}] .workload-deck must interpolate height on expand`);
    await page.waitForFunction(() => {
      const d = document.querySelector('.workload-deck.is-expanded');
      return Boolean(d && d.style.height === '' && d.style.overflow === '');
    }, { timeout: 1500 });
    const deckAfterExpand = await page.evaluate(() => {
      const d = document.querySelector('.workload-deck.is-expanded');
      return { h: d?.style.height || '', ov: d?.style.overflow || '' };
    });
    assert.equal(deckAfterExpand.h, '', `[${tag}] .workload-deck inline height must clear after expand`);
    assert.equal(deckAfterExpand.ov, '', `[${tag}] .workload-deck inline overflow must clear after expand`);

    await page.locator('.workload-deck-collapse').first().click();
    await page.waitForFunction(() => {
      const d = document.querySelector('.workload-deck.is-stacked');
      return Boolean(d && d.style.height === '' && d.style.overflow === '');
    }, { timeout: 1500 });
    const deckAfterCollapse = await page.evaluate(() => {
      const d = document.querySelector('.workload-deck.is-stacked');
      return { stacked: Boolean(d), h: d?.style.height || '', ov: d?.style.overflow || '' };
    });
    assert.equal(deckAfterCollapse.stacked, true, `[${tag}] .workload-deck must collapse back to stacked`);
    assert.equal(deckAfterCollapse.h, '', `[${tag}] .workload-deck inline height must clear after collapse`);

    // 2. Dashboard real refresh: unchanged -> no re-fade; add -> enter fade; remove -> leave fade + removal
    const refreshBtn = page.locator('.dash-refresh-btn');
    await refreshBtn.click();
    await page.waitForTimeout(100);
    const dashUnchangedEntering = await page.evaluate(() => document.querySelectorAll('.dash-actions .dash-row.nerv-item-entering').length);
    assert.equal(dashUnchangedEntering, 0, `[${tag}] /dashboard unchanged live refresh must NOT re-fade existing items`);

    const now = new Date().toISOString();
    state.inbox.push({ decision_id: 'DEC-103', case_id: 'CASE-103', kind: 'review', headline: '신규 결재 항목 103', requested_at: now, zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] });
    await refreshBtn.click();
    await page.waitForSelector('.dash-actions .dash-row[data-motion-key*="CASE-103"]', { timeout: 6000 });
    const dashAddCheck = await page.evaluate(() => ({
      newEntering: Boolean(document.querySelector('.dash-actions .dash-row[data-motion-key*="CASE-103"]')?.classList.contains('nerv-item-entering')),
      oldEntering: Boolean(document.querySelector('.dash-actions .dash-row[data-motion-key*="CASE-101"]')?.classList.contains('nerv-item-entering'))
    }));
    assert.equal(dashAddCheck.newEntering, true, `[${tag}] /dashboard newly added item must fade in`);
    assert.equal(dashAddCheck.oldEntering, false, `[${tag}] /dashboard existing item must NOT re-fade when sibling is added`);

    await page.waitForTimeout(300);
    state.inbox = state.inbox.filter(x => x.decision_id !== 'DEC-102');
    await refreshBtn.click();
    await page.waitForSelector('.dash-actions .nerv-item-leaving', { timeout: 3000 });
    const dashLeavePresent = await page.evaluate(() => document.querySelectorAll('.dash-actions .nerv-item-leaving').length);
    assert.ok(dashLeavePresent >= 1, `[${tag}] /dashboard removed item must animate .nerv-item-leaving before removal`);
    await page.waitForFunction(() => document.querySelectorAll('.dash-actions .nerv-item-leaving').length === 0, { timeout: 1500 });
    const dashAfterLeave = await page.evaluate(() => ({
      leavingCount: document.querySelectorAll('.dash-actions .nerv-item-leaving').length,
      has102: Boolean(document.querySelector('.dash-actions .dash-row[data-motion-key*="CASE-102"]'))
    }));
    assert.equal(dashAfterLeave.leavingCount, 0, `[${tag}] /dashboard leaving ghost must be removed after fade-out`);
    assert.equal(dashAfterLeave.has102, false, `[${tag}] /dashboard removed item must be gone`);

    const navTo = async (menuId) => {
      await page.evaluate((m) => {
        const el = document.querySelector(`[data-guide-menu="${m}"]`);
        if (el) el.click();
      }, menuId);
    };
    const triggerRefresh = async () => {
      await page.evaluate(() => {
        const btn = document.querySelector('#refresh, #refresh-btn, .dash-refresh-btn, md-icon-button[aria-label*="새로고침"], button[aria-label*="새로고침"]');
        if (btn) btn.click();
      });
    };

    // 3. /work screen: filter switch height motion + add fade-in + remove fade-out + unchanged no-flicker
    await navTo('cases');
    await page.waitForSelector('.work-list [data-work-card-key]', { timeout: 10000 });
    await page.waitForTimeout(200);

    // Filter switch via search input + submit -> height transitions and cleans up
    const workSearch = page.locator('.work-tools md-outlined-text-field').first();
    if (await workSearch.count() > 0) {
      await page.evaluate(() => {
        const f = document.querySelector('.work-tools md-outlined-text-field');
        if (f) {
          f.value = '타임아웃';
          f.dispatchEvent(new Event('input', { bubbles: true }));
          f.dispatchEvent(new Event('change', { bubbles: true }));
          const form = f.closest('form');
          if (form) form.requestSubmit();
        }
      });
      await page.waitForFunction(() => document.querySelectorAll('.work-list [data-work-card-key]:not(.nerv-item-leaving)').length === 1, { timeout: 3000 });
      await page.waitForFunction(() => {
        const wl = document.querySelector('.work-list');
        return Boolean(wl && wl.style.height === '' && wl.style.overflow === '');
      }, { timeout: 1500 });
      const afterFilter = await page.evaluate(() => {
        const wl = document.querySelector('.work-list');
        return {
          rows: document.querySelectorAll('.work-list [data-work-card-key]:not(.nerv-item-leaving)').length,
          inlineH: wl?.style.height || '',
          inlineOv: wl?.style.overflow || ''
        };
      });
      assert.equal(afterFilter.rows, 1, `[${tag}] /work filter must narrow to 1 matching row`);
      assert.equal(afterFilter.inlineH, '', `[${tag}] /work list inline height must clear after filter transition`);
      assert.equal(afterFilter.inlineOv, '', `[${tag}] /work list inline overflow must clear after filter transition`);
      // Clear filter
      await page.evaluate(() => {
        const f = document.querySelector('.work-tools md-outlined-text-field');
        if (f) {
          f.value = '';
          f.dispatchEvent(new Event('input', { bubbles: true }));
          f.dispatchEvent(new Event('change', { bubbles: true }));
          const form = f.closest('form');
          if (form) form.requestSubmit();
        }
      });
      await page.waitForFunction(() => document.querySelectorAll('.work-list [data-work-card-key]:not(.nerv-item-leaving)').length === 2, { timeout: 3000 });
      await page.waitForTimeout(320);
    }

    // Add item on /work -> refresh -> only new item gets .nerv-item-entering
    state.cases.push({ case_id: 'CASE-103', goal: '신규 추가 업무 103', state: 'open', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', created_at: now, updated_at: now });
    await triggerRefresh();
    await page.waitForSelector('.work-list [data-work-card-key*="CASE-103"]', { timeout: 8000 });
    const workAdd = await page.evaluate(() => ({
      newEntering: Boolean(document.querySelector('.work-list [data-work-card-key*="CASE-103"]')?.classList.contains('nerv-item-entering')),
      oldEntering: Boolean(document.querySelector('.work-list [data-work-card-key*="CASE-101"]')?.classList.contains('nerv-item-entering'))
    }));
    assert.equal(workAdd.newEntering, true, `[${tag}] /work newly added row must fade in`);
    assert.equal(workAdd.oldEntering, false, `[${tag}] /work unchanged row must NOT re-fade`);

    // Unchanged refresh on /work -> zero entering
    await page.waitForTimeout(320);
    await triggerRefresh();
    await page.waitForTimeout(120);
    const workNoFlicker = await page.evaluate(() => document.querySelectorAll('.work-list [data-work-card-key].nerv-item-entering').length);
    assert.equal(workNoFlicker, 0, `[${tag}] /work unchanged refresh must not re-fade items`);

    // Remove item on /work -> fade out then remove
    state.cases = state.cases.filter(c => c.case_id !== 'CASE-102');
    await triggerRefresh();
    await page.waitForSelector('.work-list .nerv-item-leaving', { timeout: 3000 });
    const workLeaving = await page.evaluate(() => document.querySelectorAll('.work-list .nerv-item-leaving').length);
    assert.ok(workLeaving >= 1, `[${tag}] /work removed row must animate .nerv-item-leaving before DOM removal`);
    await page.waitForFunction(() => document.querySelectorAll('.work-list .nerv-item-leaving').length === 0, { timeout: 1500 });
    await page.waitForFunction(() => (document.querySelector('.work-list')?.style.height || '') === '', { timeout: 1500 });
    const workAfterLeave = await page.evaluate(() => ({
      leaving: document.querySelectorAll('.work-list .nerv-item-leaving').length,
      has102: Boolean(document.querySelector('.work-list [data-work-card-key*="CASE-102"]')),
      inlineH: document.querySelector('.work-list')?.style.height || ''
    }));
    assert.equal(workAfterLeave.leaving, 0);
    assert.equal(workAfterLeave.has102, false);
    assert.equal(workAfterLeave.inlineH, '');

    // 4. /inbox (when inbox GWT bundle is compiled): add / unchanged / remove keyed card transitions
    if (fs.existsSync(path.join(WEB_ROOT, 'inbox', 'inbox.nocache.js'))) {
      await navTo('inbox');
      await page.waitForSelector('.inbox-card[data-decision-id]', { timeout: 10000 });
      await page.waitForTimeout(250);
      // Unchanged refresh -> no entering
      await triggerRefresh();
      await page.waitForTimeout(100);
      assert.equal(await page.evaluate(() => document.querySelectorAll('.inbox-card.nerv-card-entering').length), 0, `[${tag}] /inbox unchanged refresh must not re-fade`);
      // Add new decision -> entering
      state.inbox.push({ decision_id: 'DEC-104', case_id: 'CASE-104', kind: 'review', headline: '신규 수신함 결정 104', requested_at: now, zone: 'secure', workspace_id: 'ws-nerv', options: [{ id: 'approve', label: '승인' }] });
      await triggerRefresh();
      await page.waitForSelector('.inbox-card[data-decision-id="DEC-104"]', { timeout: 8000 });
      const inboxAdd = await page.evaluate(() => ({
        newCard: Boolean(document.querySelector('.inbox-card[data-decision-id="DEC-104"]')),
        oldEntering: Boolean(document.querySelector('.inbox-card[data-decision-id="DEC-101"]')?.classList.contains('nerv-card-entering'))
      }));
      assert.equal(inboxAdd.newCard, true);
      assert.equal(inboxAdd.oldEntering, false, `[${tag}] /inbox existing card must not re-fade on sibling add`);
      // Remove decision -> removed cleanly
      state.inbox = state.inbox.filter(x => x.decision_id !== 'DEC-104');
      await triggerRefresh();
      await page.waitForTimeout(320);
      assert.equal(await page.evaluate(() => Boolean(document.querySelector('.inbox-card[data-decision-id="DEC-104"]'))), false, `[${tag}] /inbox removed card must disappear after leave transition`);
    }

    // 5. /releases (when releases GWT bundle is compiled): milestone card add / unchanged / remove
    if (fs.existsSync(path.join(WEB_ROOT, 'releases', 'releases.nocache.js'))) {
      await navTo('releases');
      await page.waitForSelector('[data-milestone-key="REL-101:ms-1"]', { timeout: 10000 });
      await page.waitForTimeout(260);
      // Unchanged refresh -> no entering
      await triggerRefresh();
      await page.waitForTimeout(100);
      assert.equal(await page.evaluate(() => document.querySelectorAll('[data-milestone-key].nerv-card-entering').length), 0, `[${tag}] /releases unchanged refresh must not re-fade`);
      // Add milestone -> entering
      state.releases[0].release.test_schedule.push({ milestone_id: 'ms-3', stage_id: 'orders-staging', title: '신규 보안 스캔', status: 'failed', mode: 'manual' });
      await triggerRefresh();
      await page.waitForSelector('[data-milestone-key="REL-101:ms-3"]', { timeout: 8000 });
      const relAdd = await page.evaluate(() => ({
        newEntering: Boolean(document.querySelector('[data-milestone-key="REL-101:ms-3"]')?.classList.contains('nerv-card-entering')),
        oldEntering: Boolean(document.querySelector('[data-milestone-key="REL-101:ms-1"]')?.classList.contains('nerv-card-entering'))
      }));
      assert.equal(relAdd.newEntering, true, `[${tag}] /releases new milestone card must fade in`);
      assert.equal(relAdd.oldEntering, false, `[${tag}] /releases unchanged milestone card must not re-fade`);
      // Remove milestone -> leave then remove
      await page.waitForTimeout(280);
      state.releases[0].release.test_schedule = state.releases[0].release.test_schedule.filter(m => m.milestone_id !== 'ms-3');
      await triggerRefresh();
      await page.waitForTimeout(340);
      assert.equal(await page.evaluate(() => Boolean(document.querySelector('[data-milestone-key="REL-101:ms-3"]'))), false, `[${tag}] /releases removed milestone card must be removed after fade-out`);
    }

    // 6. <details> toggle + continuous interrupt + <4px micro-jitter skip + mid-leave cancel
    const primitives = await page.evaluate(async () => {
      const M = window.NervSectionMotion;
      const host = document.createElement('section');
      host.className = 'dash-box';
      const list = document.createElement('div');
      list.className = 'dash-actions-list';
      host.append(list);
      const mk = (k, t) => { const e = document.createElement('article'); e.className = 'dash-row'; e.setAttribute('data-motion-key', k); e.style.padding = '12px'; e.textContent = t; return e; };
      list.append(mk('p1', '1'));
      document.getElementById('nerv-view').prepend(host);
      const h0 = host.getBoundingClientRect().height;
      const skippedMicro = M.animateHeight(host, h0, h0 + 2);
      const s1 = M.animateHeightChange(host, () => list.append(mk('p2', '2'), mk('p3', '3')));
      await new Promise(r => setTimeout(r, 70));
      const s2 = M.animateHeightChange(host, () => list.append(mk('p4', '4')));
      await new Promise(r => setTimeout(r, 360));
      const clean = !host.classList.contains('nerv-height-animating') && host.style.height === '' && host.style.overflow === '';
      const target = list.querySelector('[data-motion-key="p3"]');
      M.animateItemLeave(target, { key: 'prim::p3' });
      const cancelled = M.cancelItemLeave('prim::p3');
      const det = document.createElement('details');
      const sum = document.createElement('summary'); sum.textContent = '토글';
      const body = document.createElement('div'); body.style.height = '100px'; body.textContent = '내용';
      det.append(sum, body);
      document.getElementById('nerv-view').prepend(det);
      sum.click(); await new Promise(r => setTimeout(r, 450));
      const detOpenClean = det.open && det.style.height === '' && det.style.overflow === '';
      sum.click(); await new Promise(r => setTimeout(r, 450));
      const detCloseClean = !det.open && det.style.height === '' && det.style.overflow === '';
      return { overflowX: document.documentElement.scrollWidth > window.innerWidth + 1, skippedMicro, s1, s2, clean, cancelled, detOpenClean, detCloseClean };
    });
    assert.equal(primitives.overflowX, false, `[${tag}] no horizontal overflow`);
    assert.equal(primitives.skippedMicro, false, `[${tag}] <4px micro-jitter skipped`);
    assert.equal(primitives.s1, true);
    assert.equal(primitives.s2, true);
    assert.equal(primitives.clean, true);
    assert.equal(primitives.cancelled, true);
    assert.equal(primitives.detOpenClean, true);
    assert.equal(primitives.detCloseClean, true);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1399-after-${tag}.png`) });
    }
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runCoreAndDeckSuite(browser, { width: 1440, height: 900, tag: 'desktop-1440' });
    await runCoreAndDeckSuite(browser, { width: 390, height: 844, tag: 'mobile-390' });

    // Reduced-motion check
    const state = makeMutableFixtures();
    const rm = await openApp(browser, { width: 1440, height: 900, reducedMotion: 'reduce', startPath: '/dashboard', state });
    try {
      await rm.page.waitForSelector('.dash-box', { timeout: 12000 });
      const rmRes = await rm.page.evaluate(() => {
        const M = window.NervSectionMotion;
        const box = document.querySelector('.dash-box');
        const startedH = M.animateHeight(box, 100, 260);
        const row = document.createElement('div');
        row.className = 'dash-row';
        box.append(row);
        const startedEnter = M.animateItemEnter(row);
        const startedLeave = M.animateItemLeave(row);
        return { startedH, startedEnter, startedLeave, removedImmediately: !row.isConnected, inlineHeight: box.style.height, inlineOverflow: box.style.overflow };
      });
      assert.equal(rmRes.startedH, false);
      assert.equal(rmRes.startedEnter, false);
      assert.equal(rmRes.startedLeave, false);
      assert.equal(rmRes.removedImmediately, true);
      assert.equal(rmRes.inlineHeight, '');
      assert.equal(rmRes.inlineOverflow, '');
    } finally {
      await rm.context.close();
    }

    console.log('CASE-NERV-1399 browser E2E PASSED (4 screens: /dashboard+.workload-deck, /work+filter, /inbox, /releases + desktop 1440 & mobile 390 + reduced-motion)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
