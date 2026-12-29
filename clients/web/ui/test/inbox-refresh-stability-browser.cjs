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
        // Seed deterministic extra items so both /inbox document/list and #inbox-drawer overflow vertically on 1440px & 390px
        if (Array.isArray(data.items) && data.items.length > 0) {
          const template = data.items[0];
          for (let i = 1; i <= 10; i++) {
            const c = structuredClone(template);
            c.decision_id = `dec_scroll_seed_${i}`;
            c.headline = `Decision item #${i} for non-zero scroll preservation check`;
            data.items.push(c);
          }
          if (window.__inboxMock.addExtra) {
            const clone = structuredClone(template);
            clone.decision_id = 'dec_added_1223';
            clone.headline = 'New decision added during live refresh';
            data.items.push(clone);
          }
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
    await page.waitForSelector('md-outlined-card[data-decision-id="dec_scroll_seed_10"]', {timeout: 15000});
    await page.waitForTimeout(200);

    // 1. Unchanged items refresh at NON-ZERO scroll position (>= 120px)
    const tick1 = await page.evaluate(async () => {
      const findScroller = () => {
        const candidates = [
          document.querySelector('.desk'),
          document.querySelector('main'),
          document.scrollingElement || document.documentElement,
        ].filter(Boolean);
        for (const el of candidates) {
          if (el.scrollHeight > el.clientHeight + 120) return el;
        }
        return document.scrollingElement || document.documentElement;
      };
      const scroller = findScroller();
      const toolbar = document.getElementById('inbox-triage-toolbar');
      const cardsBefore = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      const cb = document.querySelector('.inbox-batch-check');
      if (cb) {
        cb.click();
        cb.focus();
      }
      const checkedBefore = cb ? Boolean(cb.checked || cb.hasAttribute('checked')) : null;
      const activeBefore = document.activeElement;

      const targetScroll = Math.min(320, Math.max(160, scroller.scrollHeight - scroller.clientHeight - 20));
      if (scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body) {
        window.scrollTo(0, targetScroll);
      } else {
        scroller.scrollTop = targetScroll;
      }
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      const readScroll = () => (scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body)
        ? Math.round(window.scrollY)
        : Math.round(scroller.scrollTop);
      const scrollBefore = readScroll();

      window.__inboxMock.tick = 1;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));

      const cardsAfter = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      const allSameCards = cardsBefore.length === cardsAfter.length && cardsBefore.every((el, idx) => el === cardsAfter[idx]);
      const cbAfter = document.querySelector('.inbox-batch-check');
      const checkedAfter = cbAfter ? Boolean(cbAfter.checked || cbAfter.hasAttribute('checked')) : null;
      const scrollAfter = readScroll();
      return {
        scrollerTag: scroller.className || scroller.tagName,
        sameToolbar: toolbar === document.getElementById('inbox-triage-toolbar'),
        allSameCards,
        cardCount: cardsAfter.length,
        checkedBefore,
        checkedAfter,
        focusPreserved: document.activeElement === activeBefore,
        scrollBefore,
        scrollAfter,
        scrollDelta: scrollAfter - scrollBefore,
      };
    });

    assert.equal(tick1.sameToolbar, true, 'triage toolbar DOM must stay identical on refresh');
    assert.equal(tick1.allSameCards, true, 'all unchanged decision card DOM nodes must stay identical');
    if (tick1.checkedBefore !== null) {
      assert.equal(tick1.checkedAfter, tick1.checkedBefore, 'batch checkbox selection must be preserved');
    }
    assert.equal(tick1.focusPreserved, true, 'focused element must stay activeElement on refresh');
    assert.ok(tick1.scrollBefore >= 120, `${width}px ${lang}: expected non-zero scrollBefore >= 120px, got ${tick1.scrollBefore}px (${tick1.scrollerTag})`);
    assert.ok(Math.abs(tick1.scrollDelta) <= 2, `${width}px ${lang}: scroll jumped from ${tick1.scrollBefore}px to ${tick1.scrollAfter}px`);

    // 2. Partial refresh at non-zero scroll: add 1 new decision -> existing cards & scroll MUST stay preserved!
    const tick2 = await page.evaluate(async () => {
      const candidates = [
        document.querySelector('.desk'),
        document.querySelector('main'),
        document.scrollingElement || document.documentElement,
      ].filter(Boolean);
      const scroller = candidates.find(el => el.scrollHeight > el.clientHeight + 120) || document.scrollingElement;
      const readScroll = () => (scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body)
        ? Math.round(window.scrollY)
        : Math.round(scroller.scrollTop);
      const scrollBefore = readScroll();
      const existingBefore = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      window.__inboxMock.tick = 2;
      window.__inboxMock.addExtra = true;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));
      const existingAfter = Array.from(document.querySelectorAll('md-outlined-card[data-decision-id]'));
      const scrollAfter = readScroll();
      return {
        beforeCount: existingBefore.length,
        afterCount: existingAfter.length,
        preservedAllExisting: existingBefore.every((el, idx) => el === existingAfter[idx]),
        addedPresent: Boolean(document.querySelector('md-outlined-card[data-decision-id="dec_added_1223"]')),
        scrollBefore,
        scrollAfter,
        scrollDelta: scrollAfter - scrollBefore,
      };
    });

    assert.equal(tick2.afterCount, tick2.beforeCount + 1, 'new decision must be appended');
    assert.equal(tick2.preservedAllExisting, true, 'existing unchanged decision cards must not be recreated when a new item arrives');
    assert.equal(tick2.addedPresent, true, 'new decision card must be mounted');
    assert.ok(tick2.scrollBefore >= 120, `${width}px ${lang}: partial refresh must run at non-zero scroll`);
    assert.ok(Math.abs(tick2.scrollDelta) <= 2, `${width}px ${lang}: partial refresh scroll jumped by ${tick2.scrollDelta}px`);

    // 3. #inbox-drawer scrollable list preservation at non-zero scrollTop
    await page.evaluate(() => {
      document.getElementById('inbox-drawer-toggle')?.click();
    });
    await page.waitForSelector('#inbox-drawer:not([hidden]) [data-decision-id], #inbox-drawer:not([hidden]) .inbox-drawer-card', {timeout: 10000});
    await page.waitForTimeout(200);
    const drawerCheck = await page.evaluate(async () => {
      const drawer = document.getElementById('inbox-drawer');
      if (!drawer || drawer.hidden) return {ok: false, reason: 'drawer hidden'};
      const list = document.getElementById('inbox-drawer-body') || drawer;
      const itemsBefore = Array.from(list.querySelectorAll('.inbox-drawer-card, [data-decision-id]'));
      if (list.scrollHeight <= list.clientHeight + 40) {
        return {ok: false, reason: `drawer not scrollable (${list.scrollHeight}/${list.clientHeight})`};
      }
      const target = Math.min(220, list.scrollHeight - list.clientHeight - 10);
      list.scrollTop = target;
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      const before = Math.round(list.scrollTop);
      window.__inboxMock.tick = 3;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));
      const after = Math.round(list.scrollTop);
      const itemsAfter = Array.from(list.querySelectorAll('.inbox-drawer-card, [data-decision-id]'));
      return {
        ok: true,
        before,
        after,
        delta: after - before,
        itemCount: itemsAfter.length,
        sameItems: itemsBefore.length > 0 && itemsBefore.every((el, idx) => el === itemsAfter[idx]),
      };
    });
    assert.equal(drawerCheck.ok, true, `${width}px ${lang}: #inbox-drawer check failed: ${drawerCheck.reason || ''}`);
    assert.ok(drawerCheck.before >= 80, `${width}px ${lang}: drawer list scrollBefore must be >= 80px, got ${drawerCheck.before}px`);
    assert.ok(Math.abs(drawerCheck.delta) <= 2, `${width}px ${lang}: drawer list scroll jumped from ${drawerCheck.before}px to ${drawerCheck.after}px`);
    assert.equal(drawerCheck.sameItems, true, `${width}px ${lang}: unchanged #inbox-drawer items must preserve DOM identity`);
    const drawerInfo = `drawerScroll=${drawerCheck.before}->${drawerCheck.after}px`;
    await page.evaluate(() => { document.getElementById('inbox-drawer-close')?.click(); });

    if (capture && CAPTURE_DIR) {
      await page.screenshot({path: path.join(CAPTURE_DIR, `inbox-1223-after-${width}-${lang}.png`), fullPage: false});
    }

    console.log(`PASS CASE-NERV-1223 browser ${width}px ${lang} (cards=${tick1.cardCount}, pageScroll=${tick1.scrollBefore}->${tick1.scrollAfter}px, partialScroll=${tick2.scrollBefore}->${tick2.scrollAfter}px, ${drawerInfo}, DOM/selection/focus preserved)`);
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
