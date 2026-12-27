'use strict';

const assert = require('node:assert/strict');

async function checkKeyboardFocus(page, name) {
  const input = page.getByRole('checkbox', {name, exact: true});
  await input.focus();
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Tab');
  assert.ok(await input.evaluate(el => el.matches(':focus')), name);
}

async function checkToggle(page, name, label, initial) {
  // The role must resolve to the native input inside MD3, including after a card redraw.
  const input = page.getByRole('checkbox', {name, exact: true});
  assert.ok(name);
  assert.equal(await input.count(), 1, name);
  assert.ok(await input.evaluate(el => el.matches('input[type=checkbox]')), name);
  assert.equal(await input.isChecked(), initial, name);
  const changes = await page.evaluate(() => window.releaseCheckboxChanges);
  await input.press('Space');
  assert.equal(await input.isChecked(), !initial, name);
  assert.equal(await page.evaluate(() => window.releaseCheckboxChanges), changes + 1, name);
  await label.click();
  assert.equal(await input.isChecked(), initial, name);
  assert.equal(await page.evaluate(() => window.releaseCheckboxChanges), changes + 2, name);
  await input.click();
  assert.equal(await input.isChecked(), !initial, name);
  assert.equal(await page.evaluate(() => window.releaseCheckboxChanges), changes + 3, name);
}

module.exports = async function checkReleaseCheckboxes(browser, url) {
  for (const locale of ['ko-KR', 'en-US']) {
    for (const width of [360, 1440]) {
      const page = await browser.newPage({locale, viewport: {width, height: 850}});
      try {
        await page.goto(url);
        await page.getByText('관리자로 체험', {exact: true}).click();
        await page.locator('.dash-actions').waitFor();
        await page.evaluate(() => window.NervConsole.go('/releases'));
        await page.evaluate(() => {
          window.releaseCheckboxChanges = 0;
          document.addEventListener('change', event => {
            if (event.target.matches('.ms-chk-box, #new-rel-auto-merge')) window.releaseCheckboxChanges++;
          }, true);
        });
        const labels = page.locator('.milestone-board .ms-chk-label');
        await labels.first().waitFor({state: 'attached'});
        const names = await labels.allTextContents();
        assert.equal(names.length, 6);
        // Checklist labels are user content, independent of the console locale.
        // Test tab order before any saves can replace a sibling between key presses.
        for (const name of names) await checkKeyboardFocus(page, name);
        for (const name of names) {
          const row = page.locator('.milestone-board .ms-chk-item').filter({hasText: name});
          const initial = await row.evaluate(el => el.classList.contains('is-checked'));
          await checkToggle(page, name, row.locator('.ms-chk-label'), initial);
        }
        // The board and dialog can show the same item at the same time.
        const card = page.locator('.milestone-board [data-milestone-key]').filter({hasText: names[0]});
        await card.locator('.ms-detail-open-btn').click();
        const dialog = page.locator('#ms-detail-modal');
        await dialog.locator('.ms-chk-label').first().waitFor();
        assert.ok(await page.locator('.ms-chk-label').evaluateAll(labels =>
          labels.every(label => label.control === label.closest('.ms-chk-item').querySelector('.ms-chk-box'))));
        await dialog.locator('.ms-modal-close').click();
        await page.evaluate(() => window.NervConsole.go('/releases/new'));
        const label = page.locator('.rel-auto-merge-row span');
        const lang = locale.split('-')[0];
        const name = require('../releases-ui/src/main/i18n/language.' + lang + '.json')['releases.plan.autoMergePRs'];
        assert.equal(await label.textContent(), name);
        await checkKeyboardFocus(page, name);
        await checkToggle(page, name, label, true);
        console.log('PASS release checkbox names, Space and label click', locale, width);
      } finally {
        await page.close();
      }
    }
  }
};
