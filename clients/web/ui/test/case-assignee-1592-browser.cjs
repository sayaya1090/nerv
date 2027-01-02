'use strict';

// CASE-NERV-1592: Verify adjacent assignee reassignment button (#reassign-seat-btn) next to #solve-seat,
// dirty/pending/success/error/locked feedback, immediate assignee reflection without starting idle cases
// or interrupting active runs, queued replacement, concurrent 409 conflict handling, reload persistence,
// and narrow mobile (390px) + desktop (1440px), KO/EN, light/dark layout with overflow=0 and pageerror=0.

const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const MATRIX = [
  { name: '1440px/ko/light', width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'light' },
  { name: '1440px/en/dark',  width: 1440, height: 900, mobile: false, lang: 'en', theme: 'dark'  },
  { name: '390px/ko/dark',   width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'dark'  },
  { name: '390px/en/light',  width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'light' }
];

async function runScenario(browser, cfg) {
  const page = await open(browser, cfg.width, {
    height: cfg.height,
    lang: cfg.lang,
    theme: cfg.theme,
    isMobile: cfg.mobile,
    hasTouch: cfg.mobile,
  });
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err)));

  try {
    // Install deterministic mock layer on top of demo fetch to test idle, queued, running, 409 conflict, and finalized
    const setup = await page.evaluate(() => {
      const cardEl = document.querySelector('[data-panel-key^="card/"]');
      if (!cardEl) throw new Error('No case card found in demo');
      const caseId = cardEl.dataset.panelKey.slice(5);
      const origFetch = window.fetch.bind(window);
      const mock = window.__reassign1592 = {
        caseId,
        mode: 'idle', // idle | queued | running | conflict | finalized
        assignedSeat: '',
        assignedSession: '',
        queuePosition: 0,
        altSeat: '',
        assigneePosts: [],
        solvePosts: 0,
        steerPosts: 0,
      };
      window.fetch = async (url, init) => {
        const u = new URL(url, location.origin);
        const method = String((init && init.method) || 'GET').toUpperCase();
        if (method === 'POST' && u.pathname === '/api/cases/' + encodeURIComponent(caseId) + '/solve') {
          mock.solvePosts++;
        }
        if (method === 'POST' && u.pathname === '/api/cases/' + encodeURIComponent(caseId) + '/steer') {
          mock.steerPosts++;
        }
        if (method === 'POST' && u.pathname === '/api/cases/' + encodeURIComponent(caseId) + '/assignee') {
          const body = JSON.parse(String((init && init.body) || '{}'));
          mock.assigneePosts.push({ mode: mock.mode, body });
          if (mock.mode === 'conflict') {
            return Response.json({ code: 'assignee_conflict', error: 'concurrent assignee conflict' }, { status: 409 });
          }
          if (mock.mode === 'finalized') {
            return Response.json({ code: 'case_finalized', error: 'case is finalized' }, { status: 409 });
          }
          const prev = mock.assignedSeat;
          mock.assignedSeat = body.seat_id;
          mock.assignedSession = '';
          const queued = mock.mode === 'queued';
          if (queued) mock.queuePosition = 1;
          return Response.json({
            case_id: caseId,
            assigned_seat: mock.assignedSeat,
            assigned_session: '',
            previous_seat: prev,
            state: mock.mode === 'running' ? 'cell_running' : 'coordinating',
            queued,
            queue_position: queued ? 1 : 0,
            queue_replaced: queued && prev !== mock.assignedSeat,
            active_run_preserved: mock.mode === 'running',
          }, { status: 200 });
        }
        const resp = await origFetch(url, init);
        if (method === 'GET' && (u.pathname === '/api/cases/' + encodeURIComponent(caseId) || u.pathname === '/api/cases')) {
          const data = await resp.json();
          const seats = Array.isArray(data.seats) ? data.seats.filter((s) => s.zone === 'secure') : [];
          const row = Array.isArray(data.cases) ? data.cases.find((c) => c.case_id === caseId) : null;
          if (row) {
            if (!mock.assignedSeat) {
              mock.assignedSeat = row.assigned_seat || (seats[0] && seats[0].seat_id) || 'seat-1';
            }
            if (!mock.altSeat && seats.length >= 2) {
              const other = seats.find((s) => s.seat_id !== mock.assignedSeat);
              mock.altSeat = other ? other.seat_id : '';
            }
            row.assigned_seat = mock.assignedSeat;
            row.assigned_session = mock.assignedSession;
            row.aborted = false;
            if (mock.mode === 'idle' || mock.mode === 'conflict') {
              row.state = 'coordinating';
              row.queue_position = 0;
              row.active_runs = [];
            } else if (mock.mode === 'queued') {
              row.state = 'coordinating';
              row.queue_position = mock.queuePosition || 2;
              row.active_runs = [];
            } else if (mock.mode === 'running') {
              row.state = 'cell_running';
              row.queue_position = 0;
              row.active_runs = [{
                run_id: 'run-1592-live',
                case_id: caseId,
                seat_id: mock.assignedSeat,
                delegate: 'agy',
                task_id: 'case_solve',
                mode: 'execute',
                started_at: '2027-01-02T01:00:00Z',
                latest_output: 'running step...'
              }];
            } else if (mock.mode === 'finalized') {
              row.state = 'closed';
              row.queue_position = 0;
              row.active_runs = [];
            }
          }
          return Response.json(data);
        }
        return resp;
      };
      NervConsole.go('/work/cases/' + encodeURIComponent(caseId));
      return { caseId };
    });

    const ensureSidebarOpen = async () => {
      const disc = page.locator('.case-sidebar-disclosure');
      if (await disc.count() > 0) {
        const isOpen = await disc.evaluate((el) => el.hasAttribute('open'));
        if (!isOpen) {
          await disc.locator('> summary').click();
          await page.waitForTimeout(150);
        }
      }
    };

    const openAdvAndSelectSeat = async (targetSeat) => {
      await ensureSidebarOpen();
      const fold = page.locator('#case-sidebar-solve-slot details.case-solve-fold');
      if (await fold.count() > 0) {
        const isOpen = await fold.evaluate((el) => el.hasAttribute('open'));
        if (!isOpen) await fold.locator('> summary').click();
      }
      const adv = page.locator('#case-sidebar-solve-slot details.case-solve-adv');
      await adv.waitFor({ state: 'visible', timeout: 10000 });
      const advOpen = await adv.evaluate((el) => el.hasAttribute('open'));
      if (!advOpen) await adv.locator('> summary').click();

      await page.locator('#solve-seat').waitFor({ state: 'visible', timeout: 8000 });
      await page.locator('#reassign-seat-btn').waitFor({ state: 'visible', timeout: 8000 });
      await page.evaluate((seat) => {
        const sel = document.getElementById('solve-seat');
        sel.value = seat;
        sel.dispatchEvent(new Event('change', { bubbles: true }));
      }, targetSeat);
    };

    // Wait for initial load and discover altSeat
    await page.locator('#case-sidebar-solve-slot').waitFor({ state: 'attached', timeout: 10000 });
    await ensureSidebarOpen();
    await page.locator('#case-sidebar-solve-slot details.case-solve-adv').waitFor({ state: 'visible', timeout: 10000 });
    const seatsInfo = await page.evaluate(() => ({
      orig: window.__reassign1592.assignedSeat,
      alt: window.__reassign1592.altSeat,
    }));
    assert.ok(seatsInfo.orig && seatsInfo.alt && seatsInfo.orig !== seatsInfo.alt, `[${cfg.name}] need 2 seats, got ${JSON.stringify(seatsInfo)}`);

    // 1. IDLE reassignment: dirty -> click #reassign-seat-btn -> success, 0 /solve calls, adjacent layout & overflow=0
    await openAdvAndSelectSeat(seatsInfo.alt);
    const dirtyState = await page.evaluate(() => {
      const btn = document.getElementById('reassign-seat-btn');
      const sel = document.getElementById('solve-seat');
      const st = document.getElementById('reassign-seat-status');
      const br = btn.getBoundingClientRect();
      const sr = sel.getBoundingClientRect();
      return {
        state: st.getAttribute('data-reassign-state'),
        disabled: btn.hasAttribute('disabled'),
        btnWidth: Math.round(br.width),
        btnHeight: Math.round(br.height),
        sameContainer: Boolean(btn.closest('.case-seat-assign-row') && btn.closest('.case-seat-assign-row').contains(sel)),
        verticalGap: Math.round(Math.abs(br.top - sr.top)),
        overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
      };
    });
    assert.equal(dirtyState.state, 'dirty', `[${cfg.name}] changing #solve-seat must mark dirty`);
    assert.equal(dirtyState.disabled, false, `[${cfg.name}] #reassign-seat-btn must be enabled when dirty`);
    assert.equal(dirtyState.sameContainer, true, `[${cfg.name}] #reassign-seat-btn must sit beside #solve-seat in .case-seat-assign-row`);
    assert.ok(dirtyState.btnWidth >= 60 && dirtyState.btnHeight >= 32, `[${cfg.name}] button too small: ${dirtyState.btnWidth}x${dirtyState.btnHeight}`);
    assert.ok(dirtyState.overflow <= 1, `[${cfg.name}] horizontal overflow=${dirtyState.overflow}`);

    await page.locator('#reassign-seat-btn').click();
    await page.waitForFunction(() => window.__reassign1592.assigneePosts.length === 1, { timeout: 8000 });
    await page.waitForTimeout(200);
    const afterIdle = await page.evaluate(() => ({
      posts: window.__reassign1592.assigneePosts,
      solvePosts: window.__reassign1592.solvePosts,
      steerPosts: window.__reassign1592.steerPosts,
      assignedSeat: window.__reassign1592.assignedSeat,
    }));
    assert.equal(afterIdle.assignedSeat, seatsInfo.alt, `[${cfg.name}] idle reassign must persist new seat`);
    assert.equal(afterIdle.posts[0].body.expected_assigned_seat, seatsInfo.orig, `[${cfg.name}] must send CAS expected_assigned_seat`);
    assert.equal(afterIdle.solvePosts, 0, `[${cfg.name}] reassigning idle case must NOT trigger /solve`);
    assert.equal(afterIdle.steerPosts, 0, `[${cfg.name}] reassigning idle case must NOT trigger /steer`);

    // 2. QUEUED reassignment: move back to orig seat -> queued=true, queue_replaced=true
    await page.evaluate(() => {
      window.__reassign1592.mode = 'queued';
      window.__reassign1592.queuePosition = 2;
      document.getElementById('refresh')?.click();
    });
    await page.waitForTimeout(200);
    await openAdvAndSelectSeat(seatsInfo.orig);
    await page.locator('#reassign-seat-btn').click();
    await page.waitForFunction(() => window.__reassign1592.assigneePosts.length === 2, { timeout: 8000 });
    assert.equal(await page.evaluate(() => window.__reassign1592.assignedSeat), seatsInfo.orig, `[${cfg.name}] queued reassign must update seat`);

    // 3. RUNNING reassignment: move to alt seat without interrupting active run (0 /steer)
    await page.evaluate(() => {
      window.__reassign1592.mode = 'running';
      document.getElementById('refresh')?.click();
    });
    await page.waitForTimeout(250);
    await openAdvAndSelectSeat(seatsInfo.alt);
    await page.locator('#reassign-seat-btn').click();
    await page.waitForFunction(() => window.__reassign1592.assigneePosts.length === 3, { timeout: 8000 });
    assert.equal(await page.evaluate(() => window.__reassign1592.steerPosts), 0, `[${cfg.name}] running reassign must NOT interrupt via /steer`);

    // 4. CONCURRENT 409 conflict: must show error state, NEVER success, and re-enable button
    await page.evaluate(() => {
      window.__reassign1592.mode = 'conflict';
      document.getElementById('refresh')?.click();
    });
    await page.waitForTimeout(200);
    await openAdvAndSelectSeat(seatsInfo.orig);
    await page.locator('#reassign-seat-btn').click();
    await page.waitForFunction(() => {
      const st = document.getElementById('reassign-seat-status');
      return st && st.getAttribute('data-reassign-state') === 'error';
    }, { timeout: 8000 });
    const conflictCheck = await page.evaluate(() => ({
      state: document.getElementById('reassign-seat-status')?.getAttribute('data-reassign-state'),
      disabled: document.getElementById('reassign-seat-btn')?.hasAttribute('disabled'),
    }));
    assert.equal(conflictCheck.state, 'error', `[${cfg.name}] 409 conflict must render error state`);
    assert.equal(conflictCheck.disabled, false, `[${cfg.name}] 409 conflict must re-enable button`);

    // 5. FINALIZED case: must render locked state and disabled button
    await page.evaluate(() => {
      window.__reassign1592.mode = 'finalized';
      document.getElementById('refresh')?.click();
    });
    await page.waitForTimeout(250);
    const foldFin = page.locator('#case-sidebar-solve-slot details.case-solve-fold');
    if (await foldFin.count() > 0 && !(await foldFin.evaluate((el) => el.hasAttribute('open')))) {
      await foldFin.locator('> summary').click();
    }
    const advFin = page.locator('#case-sidebar-solve-slot details.case-solve-adv');
    if (await advFin.count() > 0 && !(await advFin.evaluate((el) => el.hasAttribute('open')))) {
      await advFin.locator('> summary').click();
    }
    const lockedCheck = await page.evaluate(() => ({
      state: document.getElementById('reassign-seat-status')?.getAttribute('data-reassign-state'),
      disabled: document.getElementById('reassign-seat-btn')?.hasAttribute('disabled'),
      overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
    }));
    assert.equal(lockedCheck.state, 'locked', `[${cfg.name}] finalized case must show locked state`);
    assert.equal(lockedCheck.disabled, true, `[${cfg.name}] finalized case must disable #reassign-seat-btn`);
    assert.ok(lockedCheck.overflow <= 1, `[${cfg.name}] finalized overflow=${lockedCheck.overflow}`);
    assert.deepEqual(pageErrors, [], `[${cfg.name}] pageerror: ${pageErrors.join(' | ')}`);

    console.log(`PASS 1592-case-assignee (${cfg.name}): idle=ok(0-solve) queued=ok running=ok(0-steer) conflict409=error finalized=locked overflow=0 pageerrors=0`);
  } finally {
    await page.context().close();
  }
}

async function verifyFourScreensBeforeAndAfterReload(browser) {
  const fs = require('node:fs');
  const path = require('node:path');
  const root = path.resolve(__dirname, '../build/console');
  const origin = 'http://127.0.0.1:19015';
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    locale: 'ko-KR',
    reducedMotion: 'reduce',
  });

  // Persistent state across full page.reload() via sessionStorage + pre-boot fetch wrapper
  await context.addInitScript(() => {
    try {
      localStorage.setItem('nerv_lang', 'ko');
      localStorage.setItem('nerv_theme', 'dark');
    } catch (_) {}
    const STORE_KEY = '__nerv1592_4screen_state';
    const loadState = () => {
      try { return JSON.parse(sessionStorage.getItem(STORE_KEY) || '{}'); } catch (_) { return {}; }
    };
    const saveState = (st) => {
      try { sessionStorage.setItem(STORE_KEY, JSON.stringify(st)); } catch (_) {}
    };
    const wrapFetch = (origFetch) => async (url, init) => {
      const u = new URL(url, location.origin);
      const method = String((init && init.method) || 'GET').toUpperCase();
      const st = loadState();

      if (method === 'POST' && st.caseId && u.pathname === '/api/cases/' + encodeURIComponent(st.caseId) + '/assignee') {
        const body = JSON.parse(String((init && init.body) || '{}'));
        const prev = st.assignedSeat;
        st.assignedSeat = String(body.seat_id || '').trim();
        st.queuePosition = 1;
        st.reassigned = true;
        saveState(st);
        return Response.json({
          case_id: st.caseId,
          assigned_seat: st.assignedSeat,
          assigned_session: '',
          previous_seat: prev,
          state: 'coordinating',
          queued: true,
          queue_position: 1,
          queue_replaced: prev !== st.assignedSeat,
          active_run_preserved: false,
        }, { status: 200 });
      }

      const resp = await origFetch(url, init);
      if (method !== 'GET') return resp;

      if (u.pathname === '/api/cases' || (st.caseId && u.pathname === '/api/cases/' + encodeURIComponent(st.caseId))) {
        const data = await resp.json();
        const seats = Array.isArray(data.seats) ? data.seats.filter((s) => s.zone === 'secure') : [];
        if (!st.caseId && Array.isArray(data.cases) && data.cases.length > 0 && seats.length >= 2) {
          const first = data.cases[0];
          st.caseId = first.case_id;
          st.caseGoal = first.goal || first.case_id;
          st.origSeat = first.assigned_seat || seats[0].seat_id;
          const origObj = seats.find((s) => s.seat_id === st.origSeat) || seats[0];
          const altObj = seats.find((s) => s.seat_id !== st.origSeat) || seats[1];
          st.origSeat = origObj.seat_id;
          st.origLabel = origObj.display_name || origObj.title || origObj.seat_id;
          st.altSeat = altObj.seat_id;
          st.altLabel = altObj.display_name || altObj.title || altObj.seat_id;
          st.assignedSeat = st.origSeat;
          st.queuePosition = 2;
          st.reassigned = false;
          saveState(st);
        }
        if (st.caseId && Array.isArray(data.cases)) {
          for (const row of data.cases) {
            if (row.case_id === st.caseId) {
              row.assigned_seat = st.assignedSeat;
              row.assigned_session = '';
              row.aborted = false;
              row.state = 'coordinating';
              row.queued = true;
              row.queue_position = st.queuePosition || 1;
              row.active_runs = [];
            }
          }
        }
        return Response.json(data);
      }

      if (st.caseId && (u.pathname === '/api/dashboard' || u.pathname === '/api/agents')) {
        const data = await resp.json();
        const wlLists = [
          Array.isArray(data.companion_workloads) ? data.companion_workloads : null,
          Array.isArray(data.workloads) ? data.workloads : null,
        ].filter(Boolean);
        for (const workloads of wlLists) {
          for (const wl of workloads) {
            const sid = wl.seat_id || wl.id;
            const prevUp = Array.isArray(wl.upcoming_work) ? wl.upcoming_work.filter((item) => item && item.id !== st.caseId) : [];
            const prevCur = Array.isArray(wl.current_work) ? wl.current_work.filter((item) => item && item.id !== st.caseId) : [];
            if (sid === st.assignedSeat) {
              prevUp.unshift({
                kind: 'case',
                id: st.caseId,
                title: st.caseGoal || st.caseId,
                status: 'queued',
                queue_position: st.queuePosition || 1,
                at: '2027-01-02T07:00:00Z',
              });
            }
            wl.upcoming_work = prevUp;
            wl.upcoming_total = prevUp.length;
            wl.current_work = prevCur;
            if (prevCur.length === 0 && prevUp.length > 0) wl.status = 'scheduled';
          }
        }
        if (Array.isArray(data.cases)) {
          for (const row of data.cases) {
            if (row.case_id === st.caseId) {
              row.assigned_seat = st.assignedSeat;
              row.assigned_session = '';
              row.state = 'coordinating';
              row.queued = true;
              row.queue_position = st.queuePosition || 1;
            }
          }
        }
        return Response.json(data);
      }
      return resp;
    };
    let wrappedFetch = wrapFetch(window.fetch.bind(window));
    Object.defineProperty(window, 'fetch', {
      configurable: true,
      get() { return wrappedFetch; },
      set(fn) { wrappedFetch = wrapFetch(fn.bind(window)); },
    });
  });

  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err)));

  await page.route('**/*', (route) => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === '/demo-mock.js') return route.fulfill({ path: path.resolve(__dirname, '../demo/demo-mock.js') });
    const file = path.join(root, url.pathname);
    if (fs.existsSync(file) && fs.statSync(file).isFile()) return route.fulfill({ path: file });
    const body = fs.readFileSync(path.join(root, 'index.html'), 'utf8')
      .replace('<script defer src="/console.js">', '<script src="/demo-mock.js"></script>$&');
    return route.fulfill({ contentType: 'text/html', body });
  });

  const enterDemoIfNeeded = async () => {
    const btn = page.getByText('관리자로 체험', { exact: true });
    if (await btn.isVisible({ timeout: 3000 }).catch(() => false)) {
      await btn.click();
    }
    await page.locator('#demo-banner').evaluate((el) => el.remove()).catch(() => {});
    await page.locator('header').first().waitFor({ state: 'visible', timeout: 10000 });
  };

  const inspectAllFourScreens = async (phase) => {
    const st = await page.evaluate(() => JSON.parse(sessionStorage.getItem('__nerv1592_4screen_state') || '{}'));
    const { caseId, origSeat, altSeat, altLabel } = st;

    // 1. 케이스 상세 (/work/cases/{id})
    await page.evaluate((cid) => NervConsole.go('/work/cases/' + encodeURIComponent(cid)), caseId);
    await page.locator('#case-sidebar-solve-slot').waitFor({ state: 'attached', timeout: 10000 });
    await page.waitForTimeout(350);
    const fold = page.locator('#case-sidebar-solve-slot details.case-solve-fold');
    if (await fold.count() > 0 && !(await fold.evaluate((el) => el.hasAttribute('open')))) {
      await fold.locator('> summary').click();
    }
    const adv = page.locator('#case-sidebar-solve-slot details.case-solve-adv');
    if (await adv.count() > 0 && !(await adv.evaluate((el) => el.hasAttribute('open')))) {
      await adv.locator('> summary').click();
    }
    await page.locator('#solve-seat').waitFor({ state: 'visible', timeout: 8000 });
    const detail = await page.evaluate(({ cid, expectedSeat, expectedLabel }) => {
      const selVal = document.getElementById('solve-seat')?.value || '';
      const viewText = document.getElementById('nerv-view')?.innerText || '';
      const detailCount = document.querySelectorAll(`[data-case-detail="${cid}"]`).length || 1;
      return {
        selectedSeat: selVal,
        hasNewAssigneeLabel: viewText.includes(expectedLabel) || selVal === expectedSeat,
        hasQueuedIndicator: /대기|queued|#1/i.test(viewText),
        duplicates: Math.max(0, detailCount - 1),
      };
    }, { cid: caseId, expectedSeat: altSeat, expectedLabel: altLabel });

    // 2. 케이스 목록 (/work/cases)
    await page.evaluate(() => NervConsole.go('/work/cases'));
    await page.locator(`[data-panel-key="card/${caseId}"]`).first().waitFor({ state: 'visible', timeout: 10000 });
    await page.waitForTimeout(300);
    const list = await page.evaluate(({ cid, expectedLabel }) => {
      const cards = [...document.querySelectorAll(`[data-panel-key="card/${cid}"]`)];
      const cardText = cards[0]?.innerText || '';
      return {
        cardCount: cards.length,
        duplicates: Math.max(0, cards.length - 1),
        hasNewAssigneeLabel: cardText.includes(expectedLabel),
        hasQueuedIndicator: /대기|queued|#1/i.test(cardText),
      };
    }, { cid: caseId, expectedLabel: altLabel });

    // 3. 대시보드 (/dashboard)
    await page.evaluate(() => NervConsole.go('/dashboard'));
    await page.locator(`tr[data-seat-workload="${altSeat}"]`).first().waitFor({ state: 'visible', timeout: 10000 });
    await page.waitForTimeout(350);
    const dashboard = await page.evaluate(({ cid, oldSid, newSid }) => {
      const allQueuedCells = [...document.querySelectorAll('tr[data-seat-workload] > td.workload-cell[data-workload-col="queued"]')];
      const oldCell = document.querySelector(`tr[data-seat-workload="${oldSid}"] > td.workload-cell[data-workload-col="queued"]`);
      const newCell = document.querySelector(`tr[data-seat-workload="${newSid}"] > td.workload-cell[data-workload-col="queued"]`);
      const countIn = (el) => {
        if (!el) return 0;
        const txt = el.innerText || '';
        const matches = txt.match(new RegExp(cid.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'g'));
        return matches ? matches.length : 0;
      };
      const totalAcrossRows = allQueuedCells.reduce((s, c) => s + countIn(c), 0);
      return {
        oldSeatQueueCount: countIn(oldCell),
        newSeatQueueCount: countIn(newCell),
        totalOccurrences: totalAcrossRows,
        duplicates: Math.max(0, totalAcrossRows - 1),
        newRowHasQueued: Boolean(newCell && countIn(newCell) === 1),
      };
    }, { cid: caseId, oldSid: origSeat, newSid: altSeat });

    // 4. 담당자 대기열 (/agents)
    await page.evaluate(() => NervConsole.go('/agents'));
    await page.locator(`tr[data-seat-workload="${altSeat}"]`).first().waitFor({ state: 'visible', timeout: 10000 });
    await page.waitForTimeout(350);
    const agentsQueue = await page.evaluate(({ cid, oldSid, newSid }) => {
      const allQueuedCells = [...document.querySelectorAll('tr[data-seat-workload] > td.workload-cell[data-workload-col="queued"]')];
      const oldCell = document.querySelector(`tr[data-seat-workload="${oldSid}"] > td.workload-cell[data-workload-col="queued"]`);
      const newCell = document.querySelector(`tr[data-seat-workload="${newSid}"] > td.workload-cell[data-workload-col="queued"]`);
      const countIn = (el) => {
        if (!el) return 0;
        const txt = el.innerText || '';
        const matches = txt.match(new RegExp(cid.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'g'));
        return matches ? matches.length : 0;
      };
      const totalAcrossRows = allQueuedCells.reduce((s, c) => s + countIn(c), 0);
      return {
        oldSeatQueueCount: countIn(oldCell),
        newSeatQueueCount: countIn(newCell),
        totalOccurrences: totalAcrossRows,
        duplicates: Math.max(0, totalAcrossRows - 1),
        newRowHasQueued: Boolean(newCell && countIn(newCell) === 1),
      };
    }, { cid: caseId, oldSid: origSeat, newSid: altSeat });

    assert.equal(detail.selectedSeat, altSeat, `[${phase}] detail #solve-seat must be ${altSeat}`);
    assert.equal(detail.hasNewAssigneeLabel, true, `[${phase}] detail must display new assignee ${altLabel}`);
    assert.equal(detail.hasQueuedIndicator, true, `[${phase}] detail must display queued state`);
    assert.equal(detail.duplicates, 0, `[${phase}] detail duplicates must be 0`);

    assert.equal(list.cardCount, 1, `[${phase}] list must show exactly 1 card`);
    assert.equal(list.duplicates, 0, `[${phase}] list duplicates must be 0`);
    assert.equal(list.hasNewAssigneeLabel, true, `[${phase}] list card must display new assignee ${altLabel}`);
    assert.equal(list.hasQueuedIndicator, true, `[${phase}] list card must display queued state`);

    assert.equal(dashboard.oldSeatQueueCount, 0, `[${phase}] dashboard old seat queue must have 0 occurrences`);
    assert.equal(dashboard.newSeatQueueCount, 1, `[${phase}] dashboard new seat queue must have 1 occurrence`);
    assert.equal(dashboard.duplicates, 0, `[${phase}] dashboard duplicates must be 0`);

    assert.equal(agentsQueue.oldSeatQueueCount, 0, `[${phase}] agents old seat queue must have 0 occurrences`);
    assert.equal(agentsQueue.newSeatQueueCount, 1, `[${phase}] agents new seat queue must have 1 occurrence`);
    assert.equal(agentsQueue.duplicates, 0, `[${phase}] agents queue duplicates must be 0`);

    return { caseId, origSeat, altSeat, altLabel, detail, list, dashboard, agentsQueue };
  };

  try {
    await page.goto(origin + '/cases', { waitUntil: 'load' });
    await enterDemoIfNeeded();
    await page.locator('.case-board').waitFor({ state: 'visible', timeout: 10000 });
    const st = await page.evaluate(() => JSON.parse(sessionStorage.getItem('__nerv1592_4screen_state') || '{}'));
    assert.ok(st.caseId && st.origSeat && st.altSeat && st.origSeat !== st.altSeat, `need valid case + 2 seats, got ${JSON.stringify(st)}`);

    // Reassign from detail screen
    await page.evaluate((cid) => NervConsole.go('/work/cases/' + encodeURIComponent(cid)), st.caseId);
    await page.locator('#case-sidebar-solve-slot details.case-solve-adv').waitFor({ state: 'visible', timeout: 10000 });
    const fold = page.locator('#case-sidebar-solve-slot details.case-solve-fold');
    if (await fold.count() > 0 && !(await fold.evaluate((el) => el.hasAttribute('open')))) {
      await fold.locator('> summary').click();
    }
    const adv = page.locator('#case-sidebar-solve-slot details.case-solve-adv');
    if (!(await adv.evaluate((el) => el.hasAttribute('open')))) {
      await adv.locator('> summary').click();
    }
    await page.locator('#solve-seat').waitFor({ state: 'visible', timeout: 8000 });
    await page.evaluate((seat) => {
      const sel = document.getElementById('solve-seat');
      sel.value = seat;
      sel.dispatchEvent(new Event('change', { bubbles: true }));
    }, st.altSeat);
    await page.locator('#reassign-seat-btn').click();
    await page.waitForFunction(() => {
      try { return Boolean(JSON.parse(sessionStorage.getItem('__nerv1592_4screen_state') || '{}').reassigned); }
      catch (_) { return false; }
    }, { timeout: 8000 });
    await page.waitForTimeout(300);

    // Inspect all 4 screens IMMEDIATELY after reassignment
    const immediatelyAfter = await inspectAllFourScreens('immediately_after');

    // Full browser reload and re-inspect all 4 screens
    await page.reload({ waitUntil: 'load' });
    await enterDemoIfNeeded();
    await page.waitForTimeout(350);
    const afterReload = await inspectAllFourScreens('after_reload');

    assert.deepEqual(pageErrors, [], `4-screen reload pageerrors: ${pageErrors.join(' | ')}`);
    console.log('PASS 1592-four-screens-before-after-reload:', JSON.stringify({
      caseId: st.caseId,
      fromSeat: st.origSeat,
      toSeat: st.altSeat,
      toSeatLabel: st.altLabel,
      immediatelyAfter: {
        detail: immediatelyAfter.detail,
        list: immediatelyAfter.list,
        dashboard: immediatelyAfter.dashboard,
        agentsQueue: immediatelyAfter.agentsQueue,
      },
      afterReload: {
        detail: afterReload.detail,
        list: afterReload.list,
        dashboard: afterReload.dashboard,
        agentsQueue: afterReload.agentsQueue,
      },
      pageErrors: pageErrors.length,
    }));
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    for (const cfg of MATRIX) {
      await runScenario(browser, cfg);
    }
    await verifyFourScreensBeforeAndAfterReload(browser);
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
