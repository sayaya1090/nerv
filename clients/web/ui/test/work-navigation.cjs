'use strict';

const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function check(browser, width) {
  const page = await open(browser, width);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  const view = page.locator('.work-view');
  const tap = async (index, path) => {
    const tab = view.locator('.work-tabs a').nth(index);
    const rect = await tab.boundingBox();
    assert.ok(rect.height >= 44 && rect.x >= 0 && rect.x + rect.width <= width);
    await tab.tap();
    await page.waitForURL(url => url.pathname === path);
    await view.locator('.work-tabs a[aria-current]').filter({hasText: await tab.textContent()}).waitFor();
    assert.equal(await view.count(), 1);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  };
  assert.equal(new URL(page.url()).pathname, '/work/cases');
  await page.locator('.case-board').waitFor();
  assert.equal(await page.locator('.stage-pipeline, .squad-matrix').count(), 0);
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
  await tap(0, '/work');
  assert.equal(await page.locator('.stage-pipeline').count(), 0);
  if (width === 1440) {
    await page.evaluate(() => window.NervConsole.setLang('en'));
    await view.getByRole('link', {name: 'All work', exact: true}).waitFor();
    assert.deepEqual(await view.locator('.work-tabs a').allTextContents(), ['All work', 'Cases', 'Routines', 'Run history']);
    await view.getByRole('link', {name: 'New case', exact: true}).click();
    await page.locator('details.new-case-panel[open] #new-case-goal').waitFor();
    await page.goBack();
    await view.getByRole('link', {name: 'New routine', exact: true}).click();
    await page.locator('#routine-editor-form').waitFor();
    await page.goBack();
    await view.getByRole('link', {name: 'All work', exact: true}).waitFor();
  }
  const query = view.locator('input[type=search]');
  await query.fill('rt_daily_perf_regression');
  await query.press('Enter');
  await page.waitForURL(/q=rt_daily_perf_regression/);
  const routine = view.locator('.work-title[href*="/work/routines/rt_daily"]');
  await routine.focus();
  await page.keyboard.press('Enter');
  await view.locator('h2').waitFor();
  await page.goBack();
  await query.waitFor();
  assert.equal(await query.inputValue(), 'rt_daily_perf_regression');
  await tap(1, '/work/cases');
  await page.locator('.case-board').waitFor();
  await tap(3, '/work/runs');
  await view.locator('.work-title').first().tap();
  await view.locator('h2').waitFor();
  assert.match(new URL(page.url()).pathname, /^\/work\/runs\//);
  await tap(2, '/work/routines');
  await view.locator('.work-meta a[href*="orders-api"]').first().tap();
  await page.locator('#seat-hub-tabs').waitFor();
  for (const tab of ['activity', 'memory', 'cost', 'work', 'activity', 'work']) {
    await page.locator('[data-seat-hub-tab="' + tab + '"]').tap();
    await page.locator(tab === 'work' ? '.work-view' : '[data-seat-hub-panel="' + tab + '"]').waitFor();
    assert.equal(await page.locator('[data-seat-hub-panel]').count(), 1);
    assert.equal(await page.locator('.work-view').count(), tab === 'work' ? 1 : 0);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
  }
  await view.locator('.work-tabs a').last().tap();
  await page.waitForURL(/view=runs/);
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
  await page.locator('.work-links a[href*="case_id=CASE-18"]').first().waitFor();
  assert.equal(new URL(page.url()).searchParams.get('q'), 'old');
  assert.equal(new URL(page.url()).hash, '#summary');
  await visit('/routines?run=RRUN-old', '/work/runs/RRUN-old');
  const view = page.locator('.work-view');
  await view.getByRole('heading', {name: 'Old report'}).waitFor();
  assert.equal(new URL(page.url()).searchParams.has('run'), false);
  const hub = new URL(await view.locator('.routine-artifact-link').getAttribute('href'), origin);
  assert.equal(hub.pathname, '/hub/reports/daily');
  assert.equal(hub.searchParams.get('v'), '3');
  const external = view.locator('a[href="https://example.org/report"]');
  assert.equal(await external.getAttribute('target'), '_blank');
  assert.match(await external.getAttribute('rel'), /noopener/);
  await visit('/routines?range=7d', '/work/runs');
  await view.locator('.work-tabs').waitFor();
  assert.equal(new URL(page.url()).searchParams.get('type'), 'routine');
  assert.equal(new URL(page.url()).searchParams.get('range'), '7d');
  if (width === 1440) {
    for (const status of [401, 403]) {
      await visit('/routines?run=RRUN-old&deny=' + status, '/work/runs/RRUN-old');
      await page.waitForFunction(() => window.deniedWork);
      assert.equal(await page.evaluate(() => window.legacyReads), 0);
    }
  }
  await page.close();
  console.log('PASS legacy bookmarks ' + width);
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
      const detail = u.searchParams.get('run_id');
      const more = u.searchParams.get('cursor') === first.run_id;
      const runs = detail ? [first, second].filter(r => r.run_id === detail) : [more ? second : first];
      return Response.json({items: [], routines: [], runs, next_cursor: more || detail ? '' : first.run_id});
    };
  });
  const view = page.locator('.work-view');
  await view.locator('.work-tabs a').last().tap();
  await view.locator('a[href*="cursor=case-turn"]').tap();
  await view.locator('a.work-title[href*="RRUN-old"]').waitFor();
  assert.equal(await view.locator('.work-title').count(), 1);
  assert.equal(new URL(page.url()).searchParams.has('type'), false);
  await view.locator('.work-title').tap();
  await view.locator('h2').waitFor();
  assert.match(await view.textContent(), /agy .*model-at-start/);
  assert.equal(new URL(page.url()).searchParams.get('routine_id'), 'rt');
  await page.goBack();
  await view.locator('a.work-title[href*="RRUN-old"]').waitFor();
  await page.close();
  console.log('PASS unified work history pagination and detail');
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH});
  try {
    await checkUnifiedHistory(browser);
    for (const width of [360, 375, 390, 430, 1440]) {
      await checkBookmarks(browser, width);
      await check(browser, width);
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
