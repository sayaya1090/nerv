'use strict';

const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function backgroundOps(page, width) {
  await page.evaluate(() => {
    const ops = window.__nervBgOps;
    const label = '릴리즈 배포 후 검증 및 결과 보고서 생성 '.repeat(5);
    const id = 'ReleaseCandidateABC123'.repeat(5);
    ops.start('done', {label: label + id});
    ops.finish('done', {message: '완료 ' + id, ttlMs: 120000});
    ops.start('error', {label: id});
    ops.finish('error', {status: 'error', message: '실패 ' + id});
    ops.start('running', {label, message: '검증 중 ' + id, kind: 'decision'});
    ops.start('short', {label: '동기화'});
    ops.finish('short', {ttlMs: 120000});
  });
  await page.locator('#bg-ops-toggle').tap();
  const pop = page.locator('#bg-ops-popover');
  await pop.waitFor();
  await page.evaluate(() => document.fonts.ready);
  const metrics = await pop.evaluate(el => {
    function lines(node) {
      const range = document.createRange();
      range.selectNodeContents(node);
      return new Set(Array.from(range.getClientRects(), r => Math.round(r.top))).size;
    }
    const rows = [...el.querySelectorAll('.bg-op-item')].map(row => {
      const badge = row.querySelector('.badge');
      const label = row.querySelector('.bg-op-label');
      const dismiss = row.querySelector('.bg-op-dismiss-btn');
      const msg = row.querySelector('p');
      const box = label.getBoundingClientRect();
      return {
        key: row.dataset.opKey, badge: badge.textContent, badgeLines: lines(badge),
        dismiss: dismiss?.textContent, dismissLines: dismiss && lines(dismiss),
        labelLines: lines(label), msgLines: msg && lines(msg),
        fits: box.width > 0 && badge.getBoundingClientRect().right <= box.left &&
          (!dismiss || box.right <= dismiss.getBoundingClientRect().left),
        truncated: label.scrollWidth > label.clientWidth && getComputedStyle(label).textOverflow === 'ellipsis',
      };
    });
    const bounds = el.getBoundingClientRect();
    const overflow = [document.documentElement, el, ...el.querySelectorAll(
      '.bg-ops-list, .bg-op-item, .bg-op-head, .badge, button, p'
    )].some(node => node.scrollWidth > node.clientWidth + 1);
    return {rows, overflow, fits: bounds.left >= 0 && bounds.right <= innerWidth,
      clearLines: lines(el.querySelector('#bg-ops-clear-done'))};
  });
  const info = width + 'px ' + JSON.stringify(metrics);
  assert.ok(metrics.fits && !metrics.overflow, info);
  assert.equal(metrics.clearLines, 1, info);
  assert.equal(metrics.rows.length, 4, info);
  for (const row of metrics.rows) {
    assert.equal(row.badge, {short: '완료', running: '진행 중', done: '완료', error: '실패'}[row.key], info);
    assert.ok(row.fits && row.badgeLines === 1, info);
    assert.equal(row.labelLines, 1, info);
    assert.equal(row.dismiss, row.key === 'running' ? undefined : '지우기', info);
    assert.equal(row.dismissLines, row.key === 'running' ? null : 1, info);
    assert.equal(row.truncated, row.key !== 'short', info);
    if (row.key !== 'short') assert.ok(row.msgLines > 1, info);
  }
  if (width === 1440) {
    // With a workspace and no zone switcher the anchor is near the right edge.
    await page.evaluate(() => {
      document.querySelector('#active-workspace').hidden = false;
      document.querySelector('#zone').hidden = true;
    });
    const rect = await pop.boundingBox();
    assert.ok(rect.x >= 0 && rect.x + rect.width <= width, JSON.stringify(rect));
  }
  let remaining = ['done', 'error', 'running', 'short'];
  const keys = () => pop.locator('.bg-op-item').evaluateAll(rows => rows.map(row => row.dataset.opKey).sort());
  assert.deepEqual(await keys(), remaining);
  for (const key of ['done', 'error']) {
    const item = pop.locator('[data-op-key="' + key + '"]');
    await item.locator('.bg-op-dismiss-btn').tap();
    await item.waitFor({state: 'detached'});
    if (await pop.isHidden()) await page.locator('#bg-ops-toggle').tap();
    remaining = remaining.filter(id => id !== key);
    assert.deepEqual(await keys(), remaining);
  }
  await pop.locator('#bg-ops-clear-done').tap();
  assert.deepEqual(await keys(), ['running']);
  await pop.locator('#bg-ops-clear-done').waitFor({state: 'hidden'});
  await pop.locator('.is-running .bg-op-link-btn').tap();
  await pop.waitFor({state: 'hidden'});
  await page.waitForURL(url => url.pathname === '/inbox');
  console.log('PASS background ops', width);
}

async function main() {
  const browser = await chromium.launch();
  try {
    for (const width of [360, 375, 390, 430, 1440]) {
      const page = await open(browser, width);
      try {
        await page.locator('#railNav .dest[href="/releases"]').evaluate(el => el.click());
        await page.locator('#rel-new-btn').waitFor();
        await backgroundOps(page, width);
      } finally {
        await page.close();
      }
    }
  } finally {
    await browser.close();
  }
}

main().catch(err => { console.error(err); process.exitCode = 1; });
