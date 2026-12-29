'use strict';

// Run after assembleConsole with Playwright Chromium. Verifies #1223 /inbox & #inbox-drawer refresh stability.
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function setupInboxPollMock(page) {
  await page.evaluate(() => {
    window.__inboxMock = {tick: 0, addExtra: false};
    const origFetch = window.fetch;
    window.fetch = async (url, init) => {
      const resp = await origFetch(url, init);
      if (/\/api\/inbox(\?|$)/.test(String(url))) {
        const data = await resp.json();
        data.snapshot_token = 'snap-token-' + window.__inboxMock.tick;
        if (!data.seat_runtime_states || typeof data.seat_runtime_states !== 'object') {
          data.seat_runtime_states = {};
        }
        data.seat_runtime_states['unrelated-seat'] = {
          state: window.__inboxMock.tick % 2 === 0 ? 'idle' : 'working'
        };
        if (window.__inboxMock.addExtra && Array.isArray(data.items) && data.items.length > 0) {
          const clone = structuredClone(data.items[0]);
          clone.decision_id = 'dec_added_1223';
          clone.headline = 'New decision added during live refresh';
          data.items.push(clone);
        }
        return Response.json(data);
      }
      return resp;
    };
  });
}

async function verifyViewport(browser, {width, lang, capture}) {
  const page = await open(browser, width);
  try {
    await setupInboxPollMock(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    await page.evaluate(() => NervConsole.go('/inbox'));
    await page.waitForSelector('md-outlined-card[data-decision-id]', {timeout: 15000});
    await page.waitForTimeout(200);

    // 1. Unchanged items refresh (only snapshot_token + unrelated seat_runtime_states change)
    const tick1 = await page.evaluate(async () => {
      const toolbar = document.getElementById('inbox-triage-toolbar');
      const cardsBefore = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      const cb = document.querySelector('.inbox-batch-check');
      if (cb) {
        cb.click();
        cb.focus();
      }
      const checkedBefore = cb ? Boolean(cb.checked || cb.hasAttribute('checked')) : null;
      const activeBefore = document.activeElement;
      window.scrollTo(0, 120);
      await new Promise(r => requestAnimationFrame(r));
      const scrollBefore = Math.round(window.scrollY);

      window.__inboxMock.tick = 1;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));

      const cardsAfter = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      const allSameCards = cardsBefore.length === cardsAfter.length && cardsBefore.every((el, idx) => el === cardsAfter[idx]);
      const cbAfter = document.querySelector('.inbox-batch-check');
      const checkedAfter = cbAfter ? Boolean(cbAfter.checked || cbAfter.hasAttribute('checked')) : null;
      return {
        sameToolbar: toolbar === document.getElementById('inbox-triage-toolbar'),
        allSameCards,
        cardCount: cardsAfter.length,
        checkedBefore,
        checkedAfter,
        focusPreserved: document.activeElement === activeBefore,
        scrollDelta: Math.round(window.scrollY) - scrollBefore,
      };
    });

    assert.equal(tick1.sameToolbar, true, 'triage toolbar DOM must stay identical on refresh');
    assert.equal(tick1.allSameCards, true, 'all unchanged decision card DOM nodes must stay identical');
    if (tick1.checkedBefore !== null) {
      assert.equal(tick1.checkedAfter, tick1.checkedBefore, 'batch checkbox selection must be preserved');
    }
    assert.equal(tick1.focusPreserved, true, 'focused element must stay activeElement on refresh');
    assert.equal(tick1.scrollDelta, 0, 'document scroll must not move (0px)');

    // 2. Partial refresh: add 1 new decision -> existing cards MUST keep exact DOM identity!
    const tick2 = await page.evaluate(async () => {
      const existingBefore = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      window.__inboxMock.tick = 2;
      window.__inboxMock.addExtra = true;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));
      const existingAfter = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      return {
        beforeCount: existingBefore.length,
        afterCount: existingAfter.length,
        preservedAllExisting: existingBefore.every((el, idx) => el === existingAfter[idx]),
        addedPresent: Boolean(document.querySelector('md-outlined-card[data-decision-id="dec_added_1223"]')),
      };
    });

    assert.equal(tick2.afterCount, tick2.beforeCount + 1, 'new decision must be appended');
    assert.equal(tick2.preservedAllExisting, true, 'existing unchanged decision cards must not be recreated when a new item arrives');
    assert.equal(tick2.addedPresent, true, 'new decision card must be mounted');

    if (capture && CAPTURE_DIR) {
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.waitForTimeout(100);
      await page.screenshot({path: path.join(CAPTURE_DIR, `inbox-1223-after-${width}-${lang}.png`), fullPage: false});
    }

    console.log(`PASS CASE-NERV-1223 browser ${width}px ${lang} (cards=${tick1.cardCount}, 0px scroll, DOM/selection/focus preserved)`);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await verifyViewport(browser, {width: 1440, lang: 'ko', capture: true});
    await verifyViewport(browser, {width: 390, lang: 'ko', capture: true});
    await verifyViewport(browser, {width: 1440, lang: 'en', capture: false});
    await verifyViewport(browser, {width: 390, lang: 'en', capture: false});
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
