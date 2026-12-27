'use strict';

// Run after assembleConsole with Playwright Chromium. Uses the demo API only.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function check(page, width, lang, many) {
  const longVersion = 'v1.' + 'release-'.repeat(16);
  if (many) {
    await page.evaluate(version => {
      const fetch = window.fetch;
      window.fetch = async (...args) => {
        const response = await fetch(...args);
        if (!/\/api\/releases(\?|$)/.test(String(args[0]))) return response;
        const data = await response.json();
        data.releases = Array.from({length: 10}, (_, i) => {
          const row = structuredClone(data.releases[0]);
          Object.assign(row.release, {release_id: 'REL-' + i, version: i === 5 ? version : 'v1.12.' + i});
          return row;
        });
        return Response.json(data);
      };
    }, longVersion);
  }
  await page.setViewportSize({width, height: 850});
  if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
  await page.evaluate(() => NervConsole.go('/releases'));
  const chips = page.locator('#release-scope-bar md-filter-chip');
  const all = chips.first();
  await all.waitFor();
  const count = many ? 10 : 2;
  assert.equal(await chips.count(), count + 1);
  assert.equal(await all.getAttribute('label'), (lang === 'ko' ? '전체 활성' : 'All active') + ' (' + count + ')');
  const boxes = await chips.evaluateAll(list => list.map(c => {
    const {left, top, right, bottom, width, height} = c.getBoundingClientRect();
    const button = c.shadowRoot.querySelector('button').getBoundingClientRect();
    return {left, top, right, bottom, width, height, visual: button.height, inset: button.top - top};
  }));
  for (const [i, a] of boxes.entries()) {
    assert.ok(a.width >= 48 && a.height >= 48 && a.left >= 0 && a.right <= width, JSON.stringify(a));
    assert.equal(a.visual, 32);
    assert.ok(Math.abs(a.inset - (a.height - a.visual) / 2) < 1, 'chip must be centered in its touch target');
    for (const b of boxes.slice(i + 1)) {
      assert.ok(a.right <= b.left || b.right <= a.left || a.bottom <= b.top || b.bottom <= a.top);
    }
  }
  async function selected(i) {
    const chip = chips.nth(i);
    await chip.locator('button[aria-pressed="true"]:focus').waitFor();
    assert.equal(await chips.locator('button[aria-pressed="true"]').count(), 1);
    assert.ok(await chip.locator('.checkmark').isVisible());
    if (i) {
      assert.equal(await chip.evaluate(c => getComputedStyle(c, '::after').width), '7px');
      assert.equal(new URL(page.url()).pathname, '/releases/' + await chip.getAttribute('data-release-scope'));
    } else {
      assert.equal(new URL(page.url()).searchParams.get('scope'), 'all');
    }
  }
  await all.tap({position: {x: 24, y: 1}});
  await selected(0);
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Enter');
  await selected(1);
  await page.keyboard.press('Space');
  await selected(1);
  await chips.nth(2).tap({position: {x: 24, y: 46}});
  await selected(2);
  if (many) {
    assert.ok(boxes.at(-1).top > boxes[0].top);
    const longChip = page.locator('[data-release-scope="REL-5"]');
    assert.ok((await longChip.locator('button').getAttribute('aria-label')).includes(longVersion));
    await longChip.click();
    await longChip.locator('button[aria-pressed="true"]:focus').waitFor();
    assert.equal(new URL(page.url()).pathname, '/releases/REL-5');
  }
  console.log('PASS #975', width, lang, count, 'touch, focus, single selection, URL');
}

(async () => {
  const browser = await chromium.launch();
  try {
    for (const width of [360, 1440]) {
      for (const lang of ['ko', 'en']) {
        for (const many of [false, true]) {
          const page = await open(browser, width);
          await check(page, width, lang, many);
          await page.close();
        }
      }
    }
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
