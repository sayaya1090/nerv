'use strict';

// Run after assembleConsole with Playwright Chromium. Verifies #1222 zero-blink in-place back-merge updates and 0px kanban shift.
const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function setupBackmergePollMock(page) {
  await page.evaluate(() => {
    window.__bmState = {
      tick: 0,
      status: 'ci_running',
      attempt: 2,
      reason: '필수 CI 진행 중',
      nextAction: 'CI 완료 대기',
      runCount: 2,
    };
    const origFetch = window.fetch;
    window.fetch = async (url, init) => {
      const resp = await origFetch(url, init);
      if (/\/api\/releases(\?|$)/.test(String(url))) {
        const data = await resp.json();
        if (Array.isArray(data.releases) && data.releases.length > 0) {
          const row = data.releases[0];
          const st = window.__bmState;
          const baseSec = 1766990000;
          const updatedSec = baseSec + st.tick * 10;
          row.release.state = 'back_merging';
          row.release.back_merge_milestone = {
            status: st.status,
            attempt: st.attempt,
            started_at: baseSec - 600,
            updated_at: updatedSec,
            pr_number: 1058,
            pr_url: 'https://github.com/sayaya1090/nerv/pull/1058',
            reason: st.reason,
            next_action: st.nextAction,
          };
          row.back_merge = {
            status: st.status,
            attempt: st.attempt,
            updated_at: updatedSec,
            pr_number: 1058,
            pr_url: 'https://github.com/sayaya1090/nerv/pull/1058',
            reason: st.reason,
            next_action: st.nextAction,
          };
          const runs = [
            {attempt: 1, purpose: 'prepare', result: 'ok', requested_at: baseSec - 600, completed_at: baseSec - 500},
            {attempt: 2, purpose: 'merge', result: 'ci_running', requested_at: baseSec - 300},
          ];
          if (st.runCount >= 3) {
            runs.push({attempt: 3, purpose: 'merge', result: 'resolving', requested_at: updatedSec});
          }
          row.release.back_merge_runs = runs;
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
    await setupBackmergePollMock(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    await page.evaluate(() => NervConsole.go('/releases'));
    await page.waitForSelector('.rel-backmerge-panel', {timeout: 15000});
    await page.waitForSelector('.kanban-board', {timeout: 15000});
    await page.waitForTimeout(200);

    // Tick 1: updated_at changes by +10s while <details> is open, summary focused, and page scrolled
    const tick1 = await page.evaluate(async () => {
      const detailEl = document.querySelector('.rel-pipe-detail');
      const cardEl = document.querySelector('.rel-detail-card');
      const bmEl = document.querySelector('.rel-backmerge-panel');
      const kanbanEl = document.querySelector('.kanban-board');
      const histDetails = document.querySelector('.rel-backmerge-history');
      const histSummary = histDetails?.querySelector('summary');
      const updatedBefore = document.querySelector('[data-bm-slot="meta-updated"]')?.textContent || '';

      if (histDetails) histDetails.open = true;
      if (histSummary) histSummary.focus();
      window.scrollTo(0, 120);
      await new Promise(r => requestAnimationFrame(r));

      const scrollBefore = Math.round(window.scrollY);
      const kanbanTopBefore = Math.round(kanbanEl.getBoundingClientRect().top);

      window.__bmState.tick = 1;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));

      const updatedAfter = document.querySelector('[data-bm-slot="meta-updated"]')?.textContent || '';
      const kanbanRectAfter = document.querySelector('.kanban-board')?.getBoundingClientRect();
      return {
        sameDetail: detailEl === document.querySelector('.rel-pipe-detail'),
        sameCard: cardEl === document.querySelector('.rel-detail-card'),
        sameBm: bmEl === document.querySelector('.rel-backmerge-panel'),
        sameHist: histDetails === document.querySelector('.rel-backmerge-history'),
        histStillOpen: Boolean(document.querySelector('.rel-backmerge-history')?.open),
        focusPreserved: document.activeElement === histSummary,
        scrollDelta: Math.round(window.scrollY) - scrollBefore,
        kanbanTopDelta: kanbanRectAfter ? Math.round(kanbanRectAfter.top) - kanbanTopBefore : 999,
        kanbanVisible: Boolean(kanbanRectAfter && kanbanRectAfter.height > 0),
        updatedChanged: updatedBefore !== updatedAfter,
      };
    });

    assert.equal(tick1.sameDetail, true, 'releases-detail DOM must stay identical');
    assert.equal(tick1.sameCard, true, 'rel-detail-card DOM must stay identical');
    assert.equal(tick1.sameBm, true, 'rel-backmerge-panel DOM must stay identical');
    assert.equal(tick1.sameHist, true, 'rel-backmerge-history <details> DOM must stay identical');
    assert.equal(tick1.histStillOpen, true, 'expanded <details> must remain open');
    assert.equal(tick1.focusPreserved, true, 'focused summary must remain activeElement');
    assert.equal(tick1.scrollDelta, 0, 'document scroll must not move (0px)');
    assert.equal(tick1.kanbanTopDelta, 0, 'lower MilestoneKanban must not shift (0px)');
    assert.equal(tick1.kanbanVisible, true, 'lower MilestoneKanban must remain visible');
    assert.equal(tick1.updatedChanged, true, 'meta-updated timestamp must patch in-place');

    // Tick 2: status transitions ci_running -> resolving, attempt 2 -> 3, runs 2 -> 3
    const tick2 = await page.evaluate(async () => {
      const cardEl = document.querySelector('.rel-detail-card');
      const bmEl = document.querySelector('.rel-backmerge-panel');
      const histDetails = document.querySelector('.rel-backmerge-history');

      window.__bmState.tick = 2;
      window.__bmState.status = 'resolving';
      window.__bmState.attempt = 3;
      window.__bmState.reason = '충돌 자동 해소 중';
      window.__bmState.runCount = 3;
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 350));

      return {
        sameCard: cardEl === document.querySelector('.rel-detail-card'),
        sameBm: bmEl === document.querySelector('.rel-backmerge-panel'),
        sameHist: histDetails === document.querySelector('.rel-backmerge-history'),
        histStillOpen: Boolean(document.querySelector('.rel-backmerge-history')?.open),
        bmState: document.querySelector('.rel-backmerge-panel')?.getAttribute('data-bm-state'),
        attemptText: document.querySelector('[data-bm-slot="attempt-badge"]')?.textContent || '',
        historyCount: document.querySelectorAll('.rel-bm-history-item').length,
      };
    });

    assert.equal(tick2.sameCard, true, 'card DOM must stay identical on status transition');
    assert.equal(tick2.sameBm, true, 'backmerge panel DOM must stay identical on status transition');
    assert.equal(tick2.sameHist, true, '<details> DOM must stay identical when runs grow');
    assert.equal(tick2.histStillOpen, true, '<details> must remain open when runs grow');
    assert.equal(tick2.bmState, 'resolving');
    assert.match(tick2.attemptText, /#3/);
    assert.equal(tick2.historyCount, 3);

    if (capture && CAPTURE_DIR) {
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.waitForTimeout(100);
      await page.screenshot({path: path.join(CAPTURE_DIR, `backmerge-1222-after-${width}-${lang}.png`), fullPage: false});
    }

    console.log(`PASS CASE-NERV-1222 browser ${width}px ${lang} (0px shift, DOM/focus/details preserved)`);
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
