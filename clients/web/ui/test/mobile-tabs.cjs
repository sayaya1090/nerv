'use strict';

// CASE-NERV-966. Run against assembleConsole with the local demo administrator.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function verify(page, lang, route, id, panel, count) {
  await page.evaluate(path => window.NervConsole.go(path), route);
  const bar = page.locator('#' + id);
  await bar.waitFor();
  const tabs = bar.locator('md-primary-tab');
  assert.equal(await tabs.count(), count);
  await tabs.first().focus();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.locator(panel).waitFor();
  assert.ok(await tabs.last().evaluate(t => t.active && t.matches(':focus-within')));

  for (const width of [360, 375, 390, 430, 1440]) {
    await page.setViewportSize({width, height: 850});
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    if (id === 'seat-hub-tabs') {
      assert.ok(await page.locator('#companion-subtabs').evaluate(el => {
        const strip = el.tabsScrollerElement;
        return strip.scrollWidth <= strip.clientWidth + 1;
      }), 'Companion navigation clipped at ' + lang + ' ' + width);
    }
    const sizes = await bar.evaluate(el => {
      const bounds = el.getBoundingClientRect();
      return [...el.children].map(tab => {
        const box = tab.getBoundingClientRect();
        const label = tab.querySelector('span[class$="-tab-label"]');
        return {
          width: box.width,
          visible: box.left >= bounds.left - 1 && box.right <= bounds.right + 1 &&
            label.scrollWidth <= label.clientWidth + 1 && box.height >= 44,
          named: tab.title === tab.getAttribute('aria-label') && tab.title.length >= label.textContent.length,
        };
      });
    });
    assert.ok(sizes.every(s => s.visible && s.named), JSON.stringify({lang, id, width, sizes}));
    if (width === 1440) assert.ok(sizes.every(s => Math.abs(s.width - sizes[0].width) < 1));
  }

  // Force overflow independent of installed fonts. Resizing must reveal the selected last tab.
  await page.setViewportSize({width: 360, height: 850});
  const style = await page.addStyleTag({content: '#' + id + ' md-primary-tab { min-width: 100px; }'});
  const shell = bar.locator('..');
  const prev = shell.locator('.is-prev');
  const next = shell.locator('.is-next');
  await shell.locator('.is-prev[aria-disabled="false"]').waitFor();
  await shell.locator('.is-next[aria-disabled="true"]').waitFor();
  assert.ok(await bar.evaluate(el => {
    const box = el.activeTab.getBoundingClientRect();
    const strip = el.getBoundingClientRect();
    return box.left >= strip.left - 1 && box.right <= strip.right + 1;
  }), 'Selected tab clipped after resize');
  await prev.tap();
  await shell.locator('.is-next[aria-disabled="false"]').waitFor();
  await next.focus();
  await page.keyboard.press('Enter');
  await shell.locator('.is-next[aria-disabled="true"]').waitFor();
  await tabs.last().focus();
  await page.keyboard.press('Home');
  await page.keyboard.press('Enter');
  await shell.locator('.is-prev[aria-disabled="true"]').waitFor();
  assert.ok(await tabs.first().evaluate(t => t.active && t.matches(':focus-within')));
  await style.evaluate(el => el.remove());
  await prev.waitFor({state: 'hidden'});
  console.log('PASS', lang, id, '360/375/390/430/1440, resize, touch controls, Home/End');
}

(async () => {
  const browser = await chromium.launch();
  try {
    for (const lang of ['ko', 'en']) {
      const page = await open(browser, 360);
      await page.evaluate(value => window.NervConsole.setLang(value), lang);
      await verify(page, lang, '/companions/orders-api?tab=config', 'seat-hub-tabs',
        '#seat-hub-body[data-seat-hub-panel="cost"]', 5);
      await verify(page, lang, '/settings', 'settings-category-tabs',
        '[data-panel-key="settings-display"]:not([hidden])', 4);
      await page.close();
    }
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
