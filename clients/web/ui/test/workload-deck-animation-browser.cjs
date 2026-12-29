'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies CASE-NERV-1210:
//   - Card deck expand (.is-expanding / workloadDeckDealIn) & collapse (.is-collapsing / workloadDeckRestackOut -> .is-restacked / workloadDeckSettle)
//   - prefers-reduced-motion: reduce transitions immediately without animation delay
//   - Expanded .workload-deck.is-expanded has zero outer border/background/padding
//   - .workload-kcard preserves diagonal linear-gradient on desktop & mobile (including desktop hover)
//   - Keyboard activation (Enter/Space) & focus restoration between trigger <-> collapse button
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const CAPTURE_PREFIX = process.env.CAPTURE_PREFIX || 'deck-1210-after';

async function verifyScenario(browser, { width, lang, theme, capture }) {
  const page = await open(browser, width);
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    if (theme === 'dark') {
      await page.emulateMedia({ colorScheme: 'dark', reducedMotion: 'no-preference' });
      await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
    } else {
      await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'no-preference' });
      await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'light'));
    }

    await page.evaluate(() => NervConsole.go('/dashboard'));
    await page.waitForSelector('.workload-deck-trigger', { timeout: 15000 });
    await page.waitForTimeout(250);

    // 1. Expand via keyboard (focus + Enter) and verify .is-expanding + workloadDeckDealIn + no outer border + gradient
    const trigger = page.locator('.workload-deck-trigger').first();
    await trigger.focus();
    await page.keyboard.press('Enter');

    const expandState = await page.evaluate(() => {
      const deck = document.querySelector('.workload-deck.is-expanded');
      if (!deck) return { found: false };
      const ds = getComputedStyle(deck);
      const card = deck.querySelector('.workload-kcard');
      const cs = card ? getComputedStyle(card) : null;
      return {
        found: true,
        isExpanding: deck.classList.contains('is-expanding'),
        borderTopWidth: ds.borderTopWidth,
        borderTopStyle: ds.borderTopStyle,
        backgroundColor: ds.backgroundColor,
        paddingTop: ds.paddingTop,
        animName: cs ? cs.animationName : '',
        bgImg: cs ? cs.backgroundImage : '',
        focusOnCollapse: Boolean(document.activeElement && document.activeElement.classList.contains('workload-deck-collapse')),
      };
    });

    assert.equal(expandState.found, true, `[${width}/${lang}/${theme}] deck must expand on Enter`);
    assert.equal(expandState.isExpanding, true, `[${width}/${lang}/${theme}] expanded deck must have .is-expanding`);
    assert.equal(expandState.animName, 'workloadDeckDealIn', `[${width}/${lang}/${theme}] expanded cards must animate with workloadDeckDealIn`);
    assert.equal(expandState.borderTopWidth, '0px', `[${width}/${lang}/${theme}] expanded deck must have 0px outer border`);
    assert.equal(expandState.borderTopStyle, 'none', `[${width}/${lang}/${theme}] expanded deck border style must be none`);
    assert.equal(expandState.backgroundColor, 'rgba(0, 0, 0, 0)', `[${width}/${lang}/${theme}] expanded deck background must be transparent`);
    assert.equal(expandState.paddingTop, '0px', `[${width}/${lang}/${theme}] expanded deck padding must be 0px`);
    assert.match(expandState.bgImg, /linear-gradient\(/, `[${width}/${lang}/${theme}] workload-kcard must render linear-gradient`);
    assert.equal(expandState.focusOnCollapse, true, `[${width}/${lang}/${theme}] focus must move to collapse button on expand`);

    // Verify desktop hover preserves card gradient
    if (width >= 1200) {
      const firstCard = page.locator('.workload-deck.is-expanded .workload-kcard').first();
      await firstCard.hover();
      const hoverBg = await firstCard.evaluate(el => getComputedStyle(el).backgroundImage);
      assert.match(hoverBg, /linear-gradient\(/, `[${width}/${lang}/${theme}] desktop hover must preserve linear-gradient`);
    }

    await page.waitForTimeout(320);
    if (capture && CAPTURE_DIR) {
      await page.locator('.workload-deck.is-expanded').first().scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(CAPTURE_DIR, `${CAPTURE_PREFIX}-${width}-${lang}-${theme}.png`) });
    }

    // 2. Collapse via keyboard Space and verify .is-collapsing (workloadDeckRestackOut) -> .is-stacked.is-restacked (workloadDeckSettle)
    await page.locator('.workload-deck.is-expanded .workload-deck-collapse').first().focus();
    await page.keyboard.press('Space');

    const collapsingState = await page.evaluate(() => {
      const deck = document.querySelector('.workload-deck.is-expanded.is-collapsing');
      if (!deck) return { found: false };
      const card = deck.querySelector('.workload-kcard');
      return {
        found: true,
        animName: card ? getComputedStyle(card).animationName : '',
      };
    });
    assert.equal(collapsingState.found, true, `[${width}/${lang}/${theme}] collapsing deck must apply .is-collapsing`);
    assert.equal(collapsingState.animName, 'workloadDeckRestackOut', `[${width}/${lang}/${theme}] collapsing cards must animate with workloadDeckRestackOut`);

    await page.waitForTimeout(230);
    const restackedState = await page.evaluate(() => {
      const deck = document.querySelector('.workload-deck.is-stacked.is-restacked');
      if (!deck) return { found: false };
      const top = deck.querySelector('.workload-deck-top');
      return {
        found: true,
        animName: top ? getComputedStyle(top).animationName : '',
        focusOnTrigger: Boolean(document.activeElement && document.activeElement.classList.contains('workload-deck-trigger')),
      };
    });
    assert.equal(restackedState.found, true, `[${width}/${lang}/${theme}] collapsed deck must settle with .is-stacked.is-restacked`);
    assert.equal(restackedState.animName, 'workloadDeckSettle', `[${width}/${lang}/${theme}] restacked top card must animate with workloadDeckSettle`);
    assert.equal(restackedState.focusOnTrigger, true, `[${width}/${lang}/${theme}] focus must return to deck trigger on collapse`);

    // 3. prefers-reduced-motion: reduce -> immediate transition without .is-expanding / .is-collapsing delay
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.locator('.workload-deck-trigger').first().click();
    const rmExpand = await page.evaluate(() => {
      const deck = document.querySelector('.workload-deck.is-expanded');
      return { expanded: Boolean(deck), hasExpanding: Boolean(deck && deck.classList.contains('is-expanding')) };
    });
    assert.equal(rmExpand.expanded, true, `[${width}/${lang}/${theme}] reduced-motion expand must succeed immediately`);
    assert.equal(rmExpand.hasExpanding, false, `[${width}/${lang}/${theme}] reduced-motion expand must omit .is-expanding`);

    await page.locator('.workload-deck.is-expanded .workload-deck-collapse').first().click();
    const rmCollapse = await page.evaluate(() => ({
      expandedCount: document.querySelectorAll('.workload-deck.is-expanded').length,
      collapsingCount: document.querySelectorAll('.workload-deck.is-collapsing').length,
    }));
    assert.equal(rmCollapse.expandedCount, 0, `[${width}/${lang}/${theme}] reduced-motion collapse must complete immediately`);
    assert.equal(rmCollapse.collapsingCount, 0, `[${width}/${lang}/${theme}] reduced-motion collapse must omit .is-collapsing`);

    console.log(`PASS CASE-NERV-1210 [${width}px/${lang}/${theme}] expand/collapse/restack animations + 0px border + gradient + keyboard + reduced-motion`);
  } finally {
    await page.close();
  }
}

async function run() {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyScenario(browser, { width: 1440, lang: 'ko', theme: 'light', capture: true });
    await verifyScenario(browser, { width: 1440, lang: 'ko', theme: 'dark', capture: true });
    await verifyScenario(browser, { width: 390, lang: 'ko', theme: 'light', capture: true });
    await verifyScenario(browser, { width: 390, lang: 'en', theme: 'dark', capture: true });
    console.log('ALL CASE-NERV-1210 WORKLOAD DECK ANIMATION & STYLE CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
