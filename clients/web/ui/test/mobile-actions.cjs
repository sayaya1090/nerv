'use strict';

const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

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

async function revealCaseCard(page, caseId) {
  const card = page.locator(`[data-case-id="${caseId}"] h2.card-link-title`).first();
  if (await card.isVisible()) return card;
  const lane = page.locator(`.lane:has([data-case-id="${caseId}"])`).first();
  const next = lane.locator('.lane-carousel-next');
  for (let i = 0; i < 10 && !(await card.isVisible()); i++) {
    await next.evaluate(el => el.scrollIntoView({block: 'center', behavior: 'instant'}));
    await next.tap();
  }
  await card.waitFor({state: 'visible'});
  return card;
}

async function mobile(browser, width) {
  const page = await open(browser, width);
  try {
    await group(page, '#cases-new-cta-btn', '#page-help-tour', '#refresh');
    await group(page, '#mobile-context-chip', '#inbox-drawer-toggle', '#mobile-settings');
    const caseCard = await revealCaseCard(page, 'CASE-11');
    await caseCard.tap();
    await page.locator('[data-case-tab]').first().waitFor();
    // CASE-NERV-1447: on mobile, sidebar status summary & autonomous solve settings live in a collapsible disclosure.
    const sidebarSummary = page.locator('.case-sidebar-disclosure > summary');
    if (await sidebarSummary.count()) {
      await check(page, '.case-sidebar-disclosure > summary');
      await sidebarSummary.tap();
    }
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
