'use strict';

const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');
const {fillAndCheck} = require('./form-interactions.cjs');

async function checkWorkRenderRetry(browser) {
  const page = await open(browser, 1440);
  await page.emulateMedia({reducedMotion: 'no-preference'});
  // Fail the first full render inside Chromium's transition callback.
  await page.evaluate(() => {
    const start = document.startViewTransition.bind(document);
    document.startViewTransition = draw => start(() => {
      delete document.startViewTransition;
      const view = document.querySelector('#nerv-view');
      view.replaceChildren = function (...nodes) {
        delete this.replaceChildren;
        this.replaceChildren(...nodes);
        throw new Error('work render failed');
      };
      return draw();
    });
  });
  // Detail navigation still uses a full transition. Lists mount progressively.
  await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-07'));
  await page.locator('.nerv-route-error-msg').filter({hasText: 'work render failed'}).waitFor();
  await page.locator('.nerv-route-retry-btn').click();
  await page.locator('[data-case-detail]').first().waitFor();
  await page.locator('.work-tabs [data-work-tab=all]').click();
  await page.locator('.work-tabs [data-work-tab=all][aria-current=page]').waitFor();
  await page.locator('.work-tabs [data-work-tab=cases]').click();
  await page.locator('.case-board').waitFor();
  await page.close();
  console.log('PASS work transition failure and retry');
}

async function check(browser, width) {
  const page = await open(browser, width);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  const view = page.locator('.work-view');
  const tap = async (index, path) => {
    const tab = view.locator('.work-tabs a').nth(index);
    const rect = await tab.boundingBox();
    assert.ok(rect.height >= 48 && rect.x >= 0 && rect.x + rect.width <= width);
    await tab.tap();
    await page.waitForURL(url => url.pathname === path);
    await view.locator('.work-tabs a[aria-current]').filter({hasText: await tab.textContent()}).waitFor();
    assert.equal(await view.count(), 1);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  };
  assert.equal(new URL(page.url()).pathname, '/work/cases');
  await page.locator('.case-board').waitFor();
  assert.equal(await page.locator('.stage-pipeline, .squad-matrix, .work-hill-card').count(), 0);
  if (width === 1440) {
    // Same pathname: the guide must honor the create query before filling.
    await page.evaluate(() => window.__nervGuideRx.dispatch([
      {type: 'navigate', path: '/work/cases?create=1'},
      {type: 'fill', selector: '#new-case-goal', value: '가이드 검증'},
      {type: 'attention', selector: '#submit-new-case', message: '검토 후 등록하세요.'},
    ]));
    await page.locator('.guide-coachmark-msg').filter({hasText: '검토 후 등록하세요.'}).waitFor();
    assert.equal(new URL(page.url()).searchParams.get('create'), '1');
    assert.equal(await page.locator('details.new-case-panel[open] #new-case-goal').evaluate(el => el.value), '가이드 검증');
    await page.locator('.guide-coachmark-close').click();
    await page.reload();
    if (await page.getByText('관리자로 체험', {exact: true}).isVisible()) {
      await page.getByText('관리자로 체험', {exact: true}).click();
    }
    await page.locator('.case-board').waitFor();
  }
  if (width === 360 || width === 1440) {
    const card = page.locator('.case-board [data-case-id="CASE-07"]');
    await card.locator('.archive-case-btn').click();
    await card.waitFor({state: 'detached'});
    await tap(0, '/work');
    await view.locator('.work-title').first().waitFor();
    assert.equal(await view.locator('.work-title[href*="/cases/CASE-07"]').count(), 0);
    await tap(1, '/work/cases');
    await view.locator('[name=include_archived]').tap();
    await page.waitForURL(/include_archived=1/);
    await page.locator('#archived-cases-panel > summary').click();
    await page.locator('[data-archived-case="CASE-07"] .unarchive-case-btn').click();
    await card.waitFor();
  }
  await tap(0, '/work');
  const archived = view.locator('.work-title[href*="/work/cases/CASE-03"]');
  const completed = view.locator('.work-title[href*="/work/cases/CASE-07"]');
  const toggle = view.locator('[name=include_archived]');
  await completed.waitFor();
  assert.equal(await archived.count(), 0);
  if (width >= 1024) {
    assert.equal(await view.locator('.work-table-head').isVisible(), true);
  } else {
    assert.equal(await view.locator('.work-table-head').evaluate(el => el.offsetWidth), 1);
  }
  assert.ok(await view.locator('.work-row .work-status-badge[data-tone]').count() > 0);
  // CASE-NERV-1009 / CASE-NERV-1069: compact status summary pills, role cue & owner workload strip with keyboard filter toggle
  await view.locator('.work-role-cue[data-role-surface="all"]').waitFor();
  await view.locator('.work-viz-compact .work-status-viz .work-ratio-bar .work-ratio-seg').first().waitFor();
  await view.locator('.work-viz-compact .work-status-viz .work-legend-link').first().waitFor();
  const ownerRow = view.locator('.work-workload-viz .work-owner-row').first();
  await ownerRow.waitFor();
  assert.ok(await view.locator('.work-workload-viz .workload-bar').count() > 0);
  await ownerRow.focus();
  await page.keyboard.press('Enter');
  await page.waitForURL(/seat_id=/);
  await view.locator('.work-owner-row[data-active="true"]').waitFor();
  await view.locator('.work-owner-row[data-active="true"]').focus();
  await page.keyboard.press('Enter');
  await page.waitForURL(u => u.pathname === '/work' && !u.searchParams.has('seat_id'));
  await toggle.tap();
  await archived.waitFor();
  assert.equal(new URL(page.url()).searchParams.get('include_archived'), '1');
  await archived.tap();
  await page.waitForURL(/work\/cases\/CASE-03/);
  await page.goBack();
  await archived.waitFor();
  assert.ok(await toggle.evaluate(el => Boolean(el.checked)));
  await toggle.tap();
  await archived.waitFor({state: 'detached'});
  assert.equal(new URL(page.url()).searchParams.has('include_archived'), false);
  await completed.waitFor();
  assert.equal(await page.locator('.stage-pipeline').count(), 0);
  if (width === 1440) {
    await page.evaluate(() => window.NervConsole.setLang('en'));
    await view.getByRole('link', {name: 'All work', exact: true}).waitFor();
    // CASE-NERV-1448: consolidated 3 top-level work tabs (runs integrated inside All work via mode switch)
    assert.deepEqual(await view.locator('.work-tabs a').allTextContents(), ['All work', 'Cases', 'Routines']);
    // CASE-NERV-1010: MD3 tabs have icons, count badges, and ArrowRight keyboard navigation
    assert.equal(await view.locator('.work-tabs a .work-tab-icon').count(), 3);
    assert.ok(await view.locator('.work-tabs a[data-count]').count() >= 3);
    await view.locator('.work-tabs a').first().focus();
    await page.keyboard.press('ArrowRight');
    assert.equal(await view.locator('.work-tabs a').nth(1).evaluate(el => el === document.activeElement), true);
    const create = view.locator('.work-create-menu summary');
    await create.press('Enter');
    await page.keyboard.press('Tab');
    assert.ok(await view.locator('.work-create-link').first().evaluate(el => el === document.activeElement));
    await page.keyboard.press('Escape');
    assert.ok(await create.evaluate(el => el === document.activeElement && !el.parentElement.open));
    await create.click();
    await view.getByRole('link', {name: 'New case', exact: true}).click();
    await page.locator('details.new-case-panel[open] #new-case-goal').waitFor();
    await page.goBack();
    await create.click();
    await view.getByRole('link', {name: 'New routine', exact: true}).click();
    await page.locator('#routine-editor-form').waitFor();
    await page.goBack();
    await view.getByRole('link', {name: 'All work', exact: true}).waitFor();
  }
  const query = view.locator('input[type=search]');
  // CASE-NERV-968: 0-result filtered state shows active filters and keyboard reset restores results
  await fillAndCheck(query, 'no_matching_case_282');
  await query.press('Enter');
  await page.waitForURL(/q=no_matching_case_282/);
  await view.locator('.work-active-filters .work-filter-pill[data-filter-key="q"]').waitFor();
  await view.locator('.work-empty-state[data-empty-kind="filtered"]').waitFor();
  const resetBtn = view.locator('.work-empty-state .work-empty-reset');
  await resetBtn.focus();
  assert.ok(await resetBtn.evaluate(el => el === document.activeElement), 'reset link must retain keyboard focus');
  await page.keyboard.press('Enter');
  await page.waitForURL(u => u.pathname === '/work' && !u.searchParams.has('q'));
  await view.locator('.work-result-summary:focus').waitFor();
  assert.equal(await view.locator('.work-active-filters').count(), 0);
  await fillAndCheck(query, 'rt_daily_perf_regression');
  await query.press('Enter');
  await page.waitForURL(/q=rt_daily_perf_regression/);
  await view.locator('.work-result-summary').waitFor();
  // Work restores focus on the animation frame after rendering the new view.
  await view.locator('input[type=search]:focus').waitFor();
  assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('name')), 'q', 'search submit must keep focus on search input');
  const routine = view.locator('.work-title[href*="/work/routines/rt_daily"]');
  await routine.focus();
  await page.keyboard.press('Enter');
  await view.locator('.work-card h2:focus').waitFor();
  assert.equal(await page.evaluate(() => document.activeElement?.tagName), 'H2', 'detail entry must focus detail heading');
  // CASE-NERV-1010: detail breadcrumb back-to-list link preserves filtered list URL
  await view.locator('.work-detail-bar .work-back-link').waitFor();
  await page.goBack();
  await query.waitFor();
  assert.equal(await query.inputValue(), 'rt_daily_perf_regression');
  await page.waitForFunction(() => Boolean(document.activeElement?.classList?.contains('work-title')));
  await tap(1, '/work/cases');
  await page.locator('.case-board').waitFor();
  // CASE-NERV-1448: Runs is integrated into All-work via mode switch (by_work <-> timeline)
  await tap(0, '/work');
  await view.locator('.work-mode-btn[data-work-mode="timeline"]').tap();
  await page.waitForURL(u => u.pathname === '/work' && u.searchParams.get('mode') === 'timeline');
  await view.locator('.work-card .work-facts').first().waitFor();
  // CASE-NERV-1009: run outcomes summary bar renders cleanly alongside #965 metadata
  await view.locator('.work-runs-summary .work-ratio-bar').waitFor();
  // CASE-NERV-965: verify no horizontal clipping inside run cards across 360/375/390/430/1440px and original case preservation
  const cardClipping = await view.evaluate(() => {
    const issues = [];
    for (const card of document.querySelectorAll('.work-card')) {
      if (card.scrollWidth > card.clientWidth + 1) {
        issues.push({cls: card.className, scrollW: card.scrollWidth, clientW: card.clientWidth});
      }
      for (const el of card.querySelectorAll('.work-facts, .work-fact-group, .work-fact-item')) {
        const cs = getComputedStyle(el);
        if (el.scrollWidth > el.clientWidth + 1) {
          issues.push({cls: el.className, text: el.textContent, scrollW: el.scrollWidth, clientW: el.clientWidth});
        }
        if (cs.textTransform !== 'none') {
          issues.push({cls: el.className, textTransform: cs.textTransform});
        }
      }
    }
    return issues;
  });
  assert.deepEqual(cardClipping, [], 'work run card metadata must not clip horizontally: ' + JSON.stringify(cardClipping));
  await view.locator('.work-title').first().tap();
  await view.locator('h2').waitFor();
  assert.match(new URL(page.url()).pathname, /^\/work\/runs\//);
  await tap(2, '/work/routines');
  // CASE-NERV-1009: routine spark dots render cleanly on /work/routines
  await view.locator('.work-routine-viz .work-spark-dots .work-spark-dot').first().waitFor();
  await view.locator('.work-meta a[href*="orders-api"]').first().tap();
  await page.locator('#seat-hub-tabs').waitFor();
  for (const tab of ['activity', 'memory', 'cost', 'work', 'activity', 'work']) {
    await page.locator('[data-seat-hub-tab="' + tab + '"]').tap();
    await page.locator(tab === 'work' ? '.work-view' : '[data-seat-hub-panel="' + tab + '"]').waitFor();
    assert.equal(await page.locator('[data-seat-hub-panel]').count(), 1);
    assert.equal(await page.locator('.work-view').count(), tab === 'work' ? 1 : 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  }
  await toggle.tap();
  await page.waitForURL(/include_archived=1/);
  await page.reload();
  await page.getByText('관리자로 체험', {exact: true}).click();
  await toggle.waitFor();
  assert.ok(await toggle.evaluate(el => Boolean(el.checked)));
  await view.locator('.work-mode-btn[data-work-mode="timeline"]').tap();
  await page.waitForURL(/mode=timeline/);
  await view.locator('.work-title[href*="/work/runs/"]').first().waitFor();
  assert.deepEqual([...new Set(await view.locator('.work-meta a').allTextContents())], ['orders-api']);
  await page.reload();
  if (await page.getByText('관리자로 체험', {exact: true}).isVisible()) {
    await page.getByText('관리자로 체험', {exact: true}).click();
  }
  await page.locator('.work-title[href*="/work/runs/"]').first().waitFor();
  assert.deepEqual(errors, []);
  await page.close();
  console.log('PASS work navigation ' + width);
}

// Exercise a fresh document, as opened from an inbox or an external link.
// The demo has no persisted RRUNs, so supply a retained record at its API boundary.
async function checkBookmarks(browser, width) {
  const page = await open(browser, width);
  const origin = new URL(page.url()).origin;
  const mock = require('node:fs').readFileSync(require.resolve('../demo/demo-mock.js'), 'utf8');
  await page.route('**/demo-mock.js', route => route.fulfill({
    contentType: 'application/javascript',
    body: mock + "\n;" + (function installHistory() {
      const original = window.fetch;
      window.legacyReads = 0;
      window.fetch = (url, opts) => {
        const u = new URL(url, location.href);
        if (u.pathname === '/api/work') {
          const status = Number(new URLSearchParams(location.search).get('deny')) || 404;
          if (status !== 404) window.deniedWork = true;
          return Promise.resolve(Response.json({error: 'unsupported'}, {status}));
        }
        if (u.pathname.startsWith('/api/routines/runs')) {
          window.legacyReads++;
          if (u.pathname.endsWith('/RRUN-old')) return Promise.resolve(Response.json({run: {
            run_id: 'RRUN-old', routine_id: 'daily', routine_title: 'Old report', status: 'ok',
            artifacts: [{uri: 'reports/daily', version: 3}, {title: 'external', url: 'https://example.org/report'}]
          }}));
        }
        return original(url, opts);
      };
    }).toString() + ';installHistory();'
  }));
  async function visit(path, canonical) {
    await page.goto(origin + path);
    await page.getByText('관리자로 체험', {exact: true}).click();
    await page.waitForURL(url => url.pathname === canonical);
  }
  await visit('/cases/CASE-18?q=old#summary', '/work/cases/CASE-18');
  const caseRunsLink = page.locator('.work-links a[href*="case_id=CASE-18"]').first();
  await caseRunsLink.waitFor();
  assert.equal(new URL(page.url()).searchParams.get('q'), 'old');
  assert.equal(new URL(page.url()).hash, '#summary');
  // CASE-NERV-964: browser tab title reflects menu, public detail ID, demo suffix, language, auth errors, back/forward, and logout
  assert.equal(await page.title(), 'CASE-18 · 케이스 · NERV 데모');
  assert.ok(!(await page.title()).includes('old'), 'query text must not leak into document.title');
  // CASE-NERV-963 / CASE-NERV-1448: consolidated 3 tabs + scoped case runs link -> timeline mode, case_id filter display/clear, back nav, empty state, ko/en, keyboard
  const allWorkTab = page.locator('.work-tabs a[data-work-tab="all"]').first();
  assert.equal((await allWorkTab.textContent()).trim(), '전체 업무');
  assert.equal(await page.locator('.work-tabs a').count(), 3);
  assert.equal((await caseRunsLink.textContent()).trim(), '이 케이스 실행 이력');
  assert.equal((await page.locator('.work-case-context .work-case-id').textContent()).trim(), 'CASE-18');
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  await caseRunsLink.focus();
  await page.keyboard.press('Enter');
  await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('case_id') === 'CASE-18');
  assert.equal(await page.locator('.work-tabs a[data-work-tab="all"]').getAttribute('aria-current'), 'page');
  assert.equal(await page.locator('.work-mode-btn[data-work-mode="timeline"]').getAttribute('aria-pressed'), 'true');
  const filterPill = page.locator('.work-active-filters .work-filter-pill[data-filter-key="case_id"]');
  await filterPill.waitFor();
  assert.match(await filterPill.textContent(), /CASE-18/);
  const clearBtn = filterPill.locator('.work-filter-clear');
  assert.equal((await clearBtn.textContent()).trim(), '필터 해제');
  if (width === 1440) {
    await page.evaluate(() => window.NervConsole.setLang('en'));
    await page.locator('.work-mode-btn[data-work-mode="timeline"]').filter({hasText: 'Timeline'}).waitFor();
    assert.equal((await clearBtn.textContent()).trim(), 'Clear filter');
    await page.goBack();
    await page.waitForURL(u => u.pathname === '/work/cases/CASE-18');
    await page.locator('.work-case-runs-link').filter({hasText: 'Case run history'}).waitFor();
    await page.evaluate(() => window.NervConsole.setLang('ko'));
    await page.locator('.work-case-runs-link').filter({hasText: '이 케이스 실행 이력'}).waitFor();
    await page.goForward();
    await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('case_id') === 'CASE-18');
    await filterPill.waitFor();
  }
  await clearBtn.focus();
  await page.keyboard.press('Enter');
  await page.waitForURL(u => u.pathname === '/work/runs' && !u.searchParams.has('case_id'));
  assert.equal(await page.locator('.work-active-filters').count(), 0);
  await page.goBack();
  await page.waitForURL(u => u.pathname === '/work/runs' && u.searchParams.get('case_id') === 'CASE-18');
  await filterPill.waitFor();
  // All-work tab clears case_id and returns to unified all-work default view
  await page.locator('.work-tabs a[data-work-tab="all"]').first().click();
  await page.waitForURL(u => u.pathname === '/work' && !u.searchParams.has('case_id'));
  assert.equal(await page.locator('.work-active-filters').count(), 0);
  // Empty filtered result shows clear/view-all action
  await visit('/work/runs?case_id=CASE-NO-SUCH-RUN', '/work/runs');
  await page.locator('.work-empty-state .work-empty-reset').waitFor();
  await page.locator('.work-empty-state .work-empty-reset').click();
  await page.waitForURL(u => u.pathname === '/work/runs' && !u.searchParams.has('case_id'));
  await visit('/routines?run=RRUN-old', '/work/runs/RRUN-old');
  const view = page.locator('.work-view');
  await view.getByRole('heading', {name: 'Old report'}).waitFor();
  assert.equal(await page.title(), 'RRUN-old · 실행 이력 · NERV 데모');
  assert.equal(new URL(page.url()).searchParams.has('run'), false);
  const hub = new URL(await view.locator('.routine-artifact-link').getAttribute('href'), origin);
  assert.equal(hub.pathname, '/hub/reports/daily');
  assert.equal(hub.searchParams.get('v'), '3');
  const external = view.locator('a[href="https://example.org/report"]');
  assert.equal(await external.getAttribute('target'), '_blank');
  assert.match(await external.getAttribute('rel'), /noopener/);
  await visit('/routines?range=7d', '/work/runs');
  await view.locator('.work-tabs').waitFor();
  assert.equal(await page.title(), '실행 이력 · NERV 데모');
  assert.equal(new URL(page.url()).searchParams.get('type'), 'routine');
  assert.equal(new URL(page.url()).searchParams.get('range'), '7d');
  if (width === 1440) {
    await page.evaluate(() => window.NervConsole.setLang('en'));
    await page.waitForFunction(() => document.title === 'Run history · NERV Demo');
    // The demo login is document-scoped. Exercise popstate within this session.
    await page.evaluate(() => window.NervConsole.go('/work/runs/RRUN-old'));
    await view.getByRole('heading', {name: 'Old report'}).waitFor();
    await view.locator('.work-detail-bar a[href*="/work/runs"]').first().click();
    await page.waitForFunction(() => document.title === 'Run history · NERV Demo');
    await page.goBack();
    await page.waitForURL(u => u.pathname === '/work/runs/RRUN-old');
    await page.waitForFunction(() => document.title === 'RRUN-old · Run history · NERV Demo');
    await page.goForward();
    await page.waitForURL(u => u.pathname === '/work/runs');
    await page.waitForFunction(() => document.title === 'Run history · NERV Demo');
    await page.evaluate(() => window.NervConsole.setLang('ko'));
    await page.waitForFunction(() => document.title === '실행 이력 · NERV 데모');
    for (const status of [401, 403]) {
      await visit('/routines?run=RRUN-old&deny=' + status, '/work/runs/RRUN-old');
      await page.waitForFunction(() => window.deniedWork);
      assert.equal(await page.evaluate(() => window.legacyReads), 0);
      if (status === 401) {
        await page.waitForFunction(() => document.title === 'NERV - 운영 콘솔 데모');
      } else {
        await page.waitForFunction(() => document.title === '접근 권한 없음 · NERV 데모');
      }
      assert.ok(!(await page.title()).includes('RRUN-old'), 'previous detail ID must not remain after auth error');
    }
    await visit('/cases/CASE-18', '/work/cases/CASE-18');
    await page.waitForFunction(() => document.title === 'CASE-18 · 케이스 · NERV 데모');
    await page.locator('#logout').click();
    await page.waitForFunction(() => document.title === 'NERV - 운영 콘솔 데모');
    assert.ok(!(await page.title()).includes('CASE-18'), 'detail ID must not remain after logout');
  }
  await page.close();
  console.log('PASS legacy bookmarks ' + width);
}

async function checkAllWork(browser) {
  const page = await open(browser, 360);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.evaluate(() => {
    const original = window.fetch;
    const cases = Array.from({length: 51}, (_, i) => ({
      case_id: 'CASE-' + i, state: i ? 'verified' : 'failed',
      goal: i ? 'Item ' + i : '긴 업무명 '.repeat(12), assigned_seat: i ? 'qa' : '',
      created_at: new Date(Date.UTC(2026, 0, i + 1)).toISOString(),
    }));
    window.fetch = async (url, opts) => {
      const path = new URL(url, location.href).pathname;
      if (path === '/api/cases' || path === '/api/work') {
        if (window.failedPath === path) return Response.json({}, {status: 503});
        if (path === '/api/cases') return Response.json({cases});
        if (window.holdWork) await new Promise(resolve => { window.releaseWork = resolve; });
        const items = cases.map(c => ({type: 'case', id: c.case_id, title: c.goal, status: c.state, seat_id: c.assigned_seat}));
        items.push({type: 'routine', id: 'weekly', title: 'Weekly', status: 'paused', seat_id: 'owner'.repeat(14)});
        return Response.json({items, routines: []});
      }
      return original(url, opts);
    };
    window.holdWork = true;
  });
  const view = page.locator('.work-view');
  await view.locator('.work-tabs a').first().tap();
  await page.locator('#page-progress:not([hidden]), .nerv-skeleton-grid').first().waitFor();
  await page.evaluate(() => { window.holdWork = false; window.releaseWork(); });
  await view.locator('.work-row').first().waitFor();
  assert.equal(await view.locator('.work-sort-btn').count(), 0);
  assert.equal(await view.locator('.work-row').count(), 50);
  assert.equal(await view.locator('.work-cell-owner').first().textContent(), '미배정');
  const pickWorkSelect = async (name, val) => {
    await view.locator(`md-outlined-select[name=${name}]`).evaluate((el, v) => {
      el.value = v;
      el.dispatchEvent(new Event('change', {bubbles: true}));
    }, val);
  };
  await pickWorkSelect('type', 'case');
  await view.locator('.work-sort-btn').waitFor();
  assert.equal(await view.locator('.work-cell-id').first().textContent(), 'CASE-50');
  await view.locator('.work-sort-btn').press('Enter');
  await page.waitForURL(/sort=created_asc/);
  await view.locator('.work-cell-id').first().filter({hasText: /^CASE-0$/}).waitFor();
  await pickWorkSelect('seat_id', 'qa');
  await page.waitForURL(/seat_id=qa/);
  await view.locator('.work-cell-id').first().filter({hasText: /^CASE-1$/}).waitFor();
  await pickWorkSelect('status', 'failed');
  await view.locator('.work-empty-state').waitFor();
  await view.locator('.work-empty-reset').press('Enter');
  await page.waitForURL(url => !url.search);
  await view.locator('.work-result-summary:focus').waitFor();
  await page.evaluate(() => { window.failedPath = '/api/work'; });
  await view.locator('.work-search-btn').click();
  await view.locator('.work-partial').waitFor();
  assert.equal(await view.locator('.work-row').count(), 50);
  assert.equal(await view.locator('.work-sort-btn').count(), 0);
  await page.evaluate(() => { window.failedPath = '/api/cases'; });
  await view.locator('.work-partial .work-reset-btn').click();
  await view.locator('.work-date-missing').first().waitFor();
  await page.evaluate(() => { window.failedPath = ''; });
  await view.locator('.work-partial .work-reset-btn').click();
  await view.locator('.work-partial').waitFor({state: 'detached'});
  await pickWorkSelect('type', 'routine');
  await view.locator('.work-cell-id').first().filter({hasText: 'weekly'}).waitFor();
  for (const width of [360, 390, 1440]) {
    await page.setViewportSize({width, height: 850});
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
    assert.ok(await view.locator('.work-row').evaluate(row => row.scrollWidth <= row.clientWidth + 1));
  }
  assert.deepEqual(errors, []);
  await page.close();
  console.log('PASS all work loading, missing dates, sorting across pages, filters, reset focus, partial results and recovery');
}

async function checkUnifiedHistory(browser) {
  const page = await open(browser, 390);
  await page.evaluate(() => {
    const original = window.fetch;
    const first = {run_id: 'case-turn', case_id: 'CASE-1', status: 'completed', title: 'Case turn'};
    const second = {run_id: 'RRUN-old', routine_id: 'rt', title: 'Scheduled turn', status: 'ok', delegate: 'agy', model: 'model-at-start'};
    window.fetch = (url, opts) => {
      const u = new URL(url, location.href);
      if (u.pathname !== '/api/work') return original(url, opts);
      if (u.searchParams.get('history') === '0') {
        const items = Array.from({length: 50}, (_, i) => ({type: 'case', id: 'active-' + i, status: 'investigating'}));
        if (u.searchParams.get('include_archived') === '1') {
          items.push({type: 'case', id: 'old', archived: true, status: 'closed'});
        }
        return Response.json({items, routines: []});
      }
      const detail = u.searchParams.get('run_id');
      const more = u.searchParams.get('cursor') === first.run_id;
      const runs = detail ? [first, second].filter(r => r.run_id === detail) : [more ? second : first];
      return Response.json({items: [], routines: [], runs, next_cursor: more || detail ? '' : first.run_id});
    };
  });
  const view = page.locator('.work-view');
  await view.locator('.work-tabs a[data-work-tab="all"]').tap();
  await view.locator('.work-mode-btn[data-work-mode="timeline"]').tap();
  await view.locator('a[href*="cursor=case-turn"]').tap();
  await view.locator('a.work-title[href*="RRUN-old"]').waitFor();
  assert.equal(await view.locator('.work-title').count(), 1);
  assert.equal(new URL(page.url()).searchParams.has('type'), false);
  await view.locator('.work-title').tap();
  await view.locator('h2').waitFor();
  assert.equal(await view.locator('.work-fact-delegate').textContent(), 'agy');
  assert.equal(await view.locator('.work-fact-model').textContent(), 'model-at-start');
  assert.equal(new URL(page.url()).searchParams.get('routine_id'), 'rt');
  await page.goBack();
  await view.locator('a.work-title[href*="RRUN-old"]').waitFor();
  await view.locator('.work-tabs a').first().tap();
  await view.locator('.work-title').first().waitFor();
  assert.equal(await view.locator('a[href*="page=2"]').count(), 0);
  await view.locator('[name=include_archived]').tap();
  await view.locator('a[href*="page=2"]').tap();
  await view.locator('.work-title[href*="/cases/old"]').waitFor();
  assert.equal(await view.locator('.work-title').count(), 1);
  await view.locator('[name=include_archived]').tap();
  await page.waitForURL(u => !u.searchParams.has('page') && !u.searchParams.has('include_archived'));
  await view.locator('.work-title[href*="/cases/active-0"]').waitFor();
  await page.close();
  console.log('PASS unified work history pagination and detail');
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH});
  try {
    await checkWorkRenderRetry(browser);
    await checkUnifiedHistory(browser);
    await checkAllWork(browser);
    for (const width of [360, 375, 390, 430, 1440]) {
      await checkBookmarks(browser, width);
      await check(browser, width);
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
