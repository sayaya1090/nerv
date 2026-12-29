'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1215: 4-column single-card kanban carousel with flanking prev/next arrows,
// auto height = max visible card height, zero board/lane scroll, keyboard & touch swipe,
// desktop (1440px dock closed = 4 cols, dock open = 2 cols) & mobile (390px = 1 col),
// KO/EN and light/dark themes.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const CAPTURE_PREFIX = process.env.CAPTURE_PREFIX || 'kanban-1215-after';

async function inspectBoard(page, boardSel) {
  return page.evaluate((sel) => {
    const board = document.querySelector(sel);
    if (!board) return { found: false };
    const lanes = board.querySelector(':scope > .lanes');
    const laneEls = Array.from(lanes ? lanes.querySelectorAll(':scope > .lane') : []);
    const rects = laneEls.map(l => {
      const r = l.getBoundingClientRect();
      return { top: Math.round(r.top), left: Math.round(r.left), width: Math.round(r.width), height: Math.round(r.height) };
    });
    // Group rows by rounded top (±4px)
    const rows = [];
    for (const r of rects) {
      let grp = rows.find(g => Math.abs(g[0].top - r.top) <= 4);
      if (!grp) { grp = []; rows.push(grp); }
      grp.push(r);
    }
    const perLane = laneEls.map((lane, idx) => {
      const body = lane.querySelector('.lane-body');
      const prev = lane.querySelector('.lane-carousel-prev');
      const next = lane.querySelector('.lane-carousel-next');
      const range = lane.querySelector('.lane-carousel-range');
      const cards = body ? Array.from(body.children).filter(c => !c.classList.contains('lane-empty')) : [];
      const visibleCards = cards.filter(c => !c.hidden && getComputedStyle(c).display !== 'none');
      const prevRect = prev && !prev.hidden ? prev.getBoundingClientRect() : null;
      const nextRect = next && !next.hidden ? next.getBoundingClientRect() : null;
      const bodyRect = body ? body.getBoundingClientRect() : null;
      return {
        idx,
        total: cards.length,
        visibleCount: visibleCards.length,
        activeKey: visibleCards[0]?.getAttribute('data-panel-key') || visibleCards[0]?.getAttribute('data-milestone-key') || visibleCards[0]?.textContent?.slice(0, 30) || '',
        rangeText: range && !range.hidden ? range.textContent.trim() : '',
        arrowsVisible: Boolean(prev && !prev.hidden && next && !next.hidden),
        prevDisabled: Boolean(prev?.disabled),
        nextDisabled: Boolean(next?.disabled),
        arrowsFlankBody: !prevRect || !nextRect || !bodyRect
          ? true
          : (prevRect.right <= bodyRect.left + 4 && nextRect.left >= bodyRect.right - 4),
        bodyNoVScroll: body ? body.scrollHeight <= body.clientHeight + 2 : true,
        bodyNoHScroll: body ? body.scrollWidth <= body.clientWidth + 2 : true,
      };
    });
    return {
      found: true,
      laneCount: laneEls.length,
      rowCols: rows.map(g => g.length),
      rowHeightsUniform: rows.every(g => {
        const hs = g.map(x => x.height);
        return Math.max(...hs) - Math.min(...hs) <= 3;
      }),
      lanesNoHScroll: lanes ? lanes.scrollWidth <= lanes.clientWidth + 2 : false,
      docNoHScroll: document.documentElement.scrollWidth <= window.innerWidth + 2,
      perLane,
    };
  }, boardSel);
}

async function verifyInteractions(page, boardSel, label) {
  const info = await inspectBoard(page, boardSel);
  assert.equal(info.found, true, `${label}: board ${boardSel} must exist`);
  assert.equal(info.laneCount, 4, `${label}: must render 4 lanes`);
  assert.equal(info.lanesNoHScroll, true, `${label}: .lanes must have 0 horizontal scroll`);
  assert.equal(info.docNoHScroll, true, `${label}: document must have 0 horizontal overflow`);
  assert.equal(info.rowHeightsUniform, true, `${label}: lanes in same grid row must stretch to uniform height`);

  for (const l of info.perLane) {
    assert.ok(l.visibleCount <= 1, `${label} lane ${l.idx}: must show at most 1 active card (got ${l.visibleCount})`);
    assert.equal(l.bodyNoVScroll, true, `${label} lane ${l.idx}: .lane-body must have 0 vertical scroll`);
    assert.equal(l.bodyNoHScroll, true, `${label} lane ${l.idx}: .lane-body must have 0 horizontal scroll`);
    assert.equal(l.arrowsFlankBody, true, `${label} lane ${l.idx}: prev/next arrows must flank .lane-body`);
    if (l.total <= 1) {
      assert.equal(l.arrowsVisible, false, `${label} lane ${l.idx}: 0-1 cards must hide arrows`);
    } else {
      assert.equal(l.arrowsVisible, true, `${label} lane ${l.idx}: 2+ cards must show arrows`);
      assert.equal(l.rangeText, `1 / ${l.total}`, `${label} lane ${l.idx}: initial range must be 1 / ${l.total}`);
      assert.equal(l.prevDisabled, true, `${label} lane ${l.idx}: prev must be disabled at index 0`);
      assert.equal(l.nextDisabled, false, `${label} lane ${l.idx}: next must be enabled at index 0`);
    }
  }

  // Test click next, keyboard ArrowLeft, and touch swipe on first multi-card lane
  const multi = info.perLane.find(l => l.total >= 2);
  if (multi) {
    const laneLoc = page.locator(`${boardSel} > .lanes > .lane`).nth(multi.idx);
    await laneLoc.locator('.lane-carousel-next').click();
    await page.waitForTimeout(120);
    const afterNext = await inspectBoard(page, boardSel);
    const mAfterNext = afterNext.perLane[multi.idx];
    assert.equal(mAfterNext.rangeText, `2 / ${multi.total}`, `${label}: clicking next must advance to 2 / ${multi.total}`);
    assert.equal(mAfterNext.prevDisabled, false, `${label}: prev must be enabled at index 1`);
    assert.notEqual(mAfterNext.activeKey, multi.activeKey, `${label}: active card must change after clicking next`);
    assert.equal(mAfterNext.visibleCount, 1, `${label}: strictly 1 card visible after next`);

    // Keyboard ArrowLeft back to index 0
    await laneLoc.locator('.lane-body').focus();
    await page.keyboard.press('ArrowLeft');
    await page.waitForTimeout(120);
    const afterKey = await inspectBoard(page, boardSel);
    assert.equal(afterKey.perLane[multi.idx].rangeText, `1 / ${multi.total}`, `${label}: ArrowLeft must return to 1 / ${multi.total}`);

    // Touch swipe left -> advance to index 1
    await laneLoc.locator('.lane-carousel-stage').evaluate((el) => {
      const makeTouch = (x, y) => new Touch({ identifier: 1, target: el, clientX: x, clientY: y });
      el.dispatchEvent(new TouchEvent('touchstart', { touches: [makeTouch(220, 100)], changedTouches: [makeTouch(220, 100)], bubbles: true }));
      el.dispatchEvent(new TouchEvent('touchend', { touches: [], changedTouches: [makeTouch(120, 102)], bubbles: true }));
    });
    await page.waitForTimeout(120);
    const afterSwipe = await inspectBoard(page, boardSel);
    assert.equal(afterSwipe.perLane[multi.idx].rangeText, `2 / ${multi.total}`, `${label}: touch swipe left must advance to 2 / ${multi.total}`);
    // Reset back to card 1 for clean screenshot
    await laneLoc.locator('.lane-carousel-prev').click();
    await page.waitForTimeout(120);
  }
  return info;
}

async function runScenario(browser, { width, lang, theme, capture }) {
  const page = await open(browser, width);
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    if (theme === 'light') {
      await page.evaluate(() => {
        document.documentElement.setAttribute('data-theme', 'light');
      });
    }

    // 1. /work/cases (.case-board)
    await page.evaluate(() => NervConsole.go('/work/cases'));
    await page.waitForSelector('.case-board > .lanes > .lane', { timeout: 15000 });
    await page.waitForTimeout(300);

    // Ensure dock closed for 4-col desktop check
    if (width >= 1200) {
      await page.evaluate(() => document.body.classList.add('dock-collapsed'));
      await page.waitForTimeout(150);
    }

    const casesInfo = await verifyInteractions(page, '.case-board', `cases(${width}/${lang}/${theme})`);
    if (width >= 1200) {
      assert.deepEqual(casesInfo.rowCols, [4], `desktop 1440px dock-closed must render 4 lanes in 1 row (got ${JSON.stringify(casesInfo.rowCols)})`);
    } else if (width <= 680) {
      assert.deepEqual(casesInfo.rowCols, [1, 1, 1, 1], `mobile 390px must render 1 lane per row (got ${JSON.stringify(casesInfo.rowCols)})`);
    }

    if (capture && CAPTURE_DIR) {
      await page.locator('.case-board').scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(CAPTURE_DIR, `${CAPTURE_PREFIX}-cases-${width}-${lang}-${theme}.png`) });
    }

    // Desktop dock-open check -> 2 columns (2x2), zero horizontal overflow
    if (width >= 1200 && lang === 'ko' && theme === 'dark') {
      await page.evaluate(() => {
        document.body.classList.add('dock-side-right');
        document.body.classList.remove('dock-collapsed');
      });
      await page.waitForTimeout(150);
      const dockedInfo = await inspectBoard(page, '.case-board');
      assert.deepEqual(dockedInfo.rowCols, [2, 2], `desktop 1440px dock-open must wrap to 2x2 grid (got ${JSON.stringify(dockedInfo.rowCols)})`);
      assert.equal(dockedInfo.lanesNoHScroll, true, 'dock-open 2x2 grid must have 0 horizontal scroll');
      if (capture && CAPTURE_DIR) {
        await page.locator('.case-board').scrollIntoViewIfNeeded();
        await page.screenshot({ path: path.join(CAPTURE_DIR, `${CAPTURE_PREFIX}-cases-docked-${width}-${lang}-${theme}.png`) });
      }
      await page.evaluate(() => document.body.classList.add('dock-collapsed'));
      await page.waitForTimeout(150);
    }

    // 2. /releases (.milestone-board)
    await page.evaluate(() => NervConsole.go('/releases'));
    await page.waitForSelector('.milestone-board > .lanes > .lane', { timeout: 15000 });
    await page.waitForTimeout(300);
    const relInfo = await verifyInteractions(page, '.milestone-board', `releases(${width}/${lang}/${theme})`);
    if (width >= 1200) {
      assert.deepEqual(relInfo.rowCols, [4], `releases desktop 1440px dock-closed must render 4 lanes in 1 row (got ${JSON.stringify(relInfo.rowCols)})`);
    } else if (width <= 680) {
      assert.deepEqual(relInfo.rowCols, [1, 1, 1, 1], `releases mobile 390px must render 1 lane per row (got ${JSON.stringify(relInfo.rowCols)})`);
    }

    if (capture && CAPTURE_DIR) {
      await page.locator('.milestone-board').scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(CAPTURE_DIR, `${CAPTURE_PREFIX}-releases-${width}-${lang}-${theme}.png`) });
    }

    console.log(`PASS CASE-NERV-1215 [${width}px/${lang}/${theme}] cases=${JSON.stringify(casesInfo.rowCols)} releases=${JSON.stringify(relInfo.rowCols)}`);
  } finally {
    await page.close();
  }
}

async function run() {
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, { width: 1440, lang: 'ko', theme: 'dark', capture: true });
    await runScenario(browser, { width: 390, lang: 'ko', theme: 'dark', capture: true });
    await runScenario(browser, { width: 1440, lang: 'en', theme: 'light', capture: true });
    await runScenario(browser, { width: 390, lang: 'en', theme: 'light', capture: false });
    console.log('ALL CASE-NERV-1215 KANBAN SINGLE-CARD CAROUSEL CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
