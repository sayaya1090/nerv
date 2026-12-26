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
  assert.equal(await page.locator('.squad-matrix').count(), 0);
  await tap(0, '/work');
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

(async () => {
  const browser = await chromium.launch();
  try {
    for (const width of [360, 375, 390, 430, 1440]) await check(browser, width);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
