'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');

const root = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19006';

// Serve the production bundle with the demo API, without demo-specific styles.
async function open(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 812}, locale: 'ko-KR', hasTouch: true, reducedMotion: 'reduce'});
  page.setDefaultTimeout(10000);
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === '/demo-mock.js') return route.fulfill({path: path.resolve(__dirname, '../demo/demo-mock.js')});
    const file = path.join(root, url.pathname);
    if (fs.existsSync(file) && fs.statSync(file).isFile()) return route.fulfill({path: file});
    const body = fs.readFileSync(path.join(root, 'index.html'), 'utf8')
      .replace('<script defer src="/console.js">', '<script src="/demo-mock.js"></script>$&');
    return route.fulfill({contentType: 'text/html', body});
  });
  await page.goto(origin + '/cases');
  await page.getByText('관리자로 체험', {exact: true}).click();
  await page.locator('#demo-banner').evaluate(el => el.remove());
  await page.locator('.case-board').waitFor();
  return page;
}

async function navigate(page, route, selector) {
  await page.locator('#railNav .dest[href="' + route + '"]').evaluate(el => el.click());
  await page.locator(selector).first().waitFor();
}

// Measure the component, its MD3 touch surface and the nested label independently.
async function check(page, selector, disabled = false) {
  const button = page.locator(selector).first();
  await button.evaluate(el => el.scrollIntoView({block: 'center', behavior: 'instant'}));
  if (!disabled) await button.tap({trial: true});
  const box = await button.evaluate(el => {
    const r = el.getBoundingClientRect();
    const target = el.shadowRoot?.querySelector('.touch')?.getBoundingClientRect() || r;
    const label = el.shadowRoot?.querySelector('.label');
    const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
    return {
      width: Math.min(r.width, target.width), height: Math.min(r.height, target.height),
      fits: r.left >= 0 && r.right <= innerWidth && r.top >= 0 && r.bottom <= innerHeight,
      visible: el.contains(hit), disabled: !!el.disabled,
      overflow: label ? Math.max(label.scrollWidth - label.clientWidth, label.scrollHeight - label.clientHeight) : 0,
      pageOverflow: document.documentElement.scrollWidth - innerWidth,
    };
  });
  const message = selector + ' ' + JSON.stringify(box);
  assert.ok(box.width >= 43.99 && box.height >= 43.99 && box.fits, message);
  assert.ok(box.overflow <= 1 && box.pageOverflow <= 1, message);
  assert.equal(box.disabled, disabled, message);
  if (!disabled) assert.ok(box.visible, message);
}

async function group(page, ...selectors) {
  for (const selector of selectors) await check(page, selector);
  const boxes = await page.evaluate(list => list.map(s => document.querySelector(s).getBoundingClientRect().toJSON()), selectors);
  for (const [i, a] of boxes.entries()) {
    for (const b of boxes.slice(i + 1)) {
      assert.ok(Math.max(b.left - a.right, a.left - b.right, b.top - a.bottom, a.top - b.bottom) >= 4,
        'Insufficient separation: ' + selectors.join(', '));
    }
  }
}

async function mobile(browser, width) {
  const page = await open(browser, width);
  try {
    await group(page, '#cases-new-cta-btn', '#page-help-tour', '#refresh');
    await group(page, '#mobile-context-chip', '#inbox-drawer-toggle', '#mobile-settings');
    await page.locator('[data-case-id="CASE-11"] h2.card-link-title').first().tap();
    await page.locator('[data-case-tab]').first().waitFor();
    await group(page, '#solve-case-btn', '#request-protected-paths-btn');
    await page.locator('#dock-toggle').tap();
    await page.locator('#dock-drawer').waitFor();
    await group(page, '#dock-clear', '#dock-collapse');
    await check(page, '#dock-context-clear');
    await page.locator('#dock-input').fill('현재 케이스 확인');
    await check(page, '#dock-send');
    await page.locator('#dock-collapse').tap();
    await page.locator('#inbox-drawer-toggle').tap();
    await group(page, '#inbox-drawer-open-full', '#inbox-drawer-close');
    await check(page, '#inbox-drawer .inbox-option-action > *');
    await page.locator('#inbox-drawer-close').tap();

    await navigate(page, '/companions', '[data-seat-card]');
    await group(page, '.edit-seat-btn', '.dream-seat-btn', '.restart-seat-btn');
    await navigate(page, '/releases', '#rel-new-btn');
    await check(page, '#rel-new-btn');
    await check(page, '.request-deploy-btn');
    await page.locator('#mobile-settings').tap();
    await check(page, '#run-doctor-btn');
    // Simulate the disabled MD3 state during an outstanding diagnostic request.
    await page.locator('#run-doctor-btn').evaluate(el => {
      el.classList.add('is-busy');
      el.disabled = true;
    });
    await check(page, '#run-doctor-btn', true);
    await navigate(page, '/inbox', '#inbox-batch-select-all');
    await check(page, '#inbox-batch-approve-btn', true);
    await check(page, '#inbox-batch-defer-btn', true);
    await page.locator('#inbox-batch-select-all').tap();
    await group(page, '#inbox-batch-select-all', '#inbox-batch-approve-btn', '#inbox-batch-defer-btn');
    await check(page, '#nerv-view .inbox-option-action > *');
    await page.locator('#nerv-view').getByText('(권장) 개방 구역에 게시 승인', {exact: true}).tap();
    await group(page, '#cancel', '#apply');
    await page.locator('#cancel').tap();
    await page.locator('#apply').waitFor({state: 'hidden'});
    console.log('PASS mobile actions', width);
  } finally {
    await page.close();
  }
}

async function main() {
  const browser = await chromium.launch();
  try {
    for (const width of [360, 375, 390, 430]) await mobile(browser, width);
    const desktop = await open(browser, 1440);
    const refresh = desktop.locator('#refresh');
    assert.equal((await refresh.boundingBox()).height, 36);
    await desktop.locator('#page-help-tour').focus();
    await desktop.keyboard.press('Tab');
    assert.ok(await refresh.evaluate(el => document.activeElement === el));
  } finally {
    await browser.close();
  }
}

main().catch(err => { console.error(err); process.exitCode = 1; });
