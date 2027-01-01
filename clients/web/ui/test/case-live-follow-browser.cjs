'use strict';

// CASE-NERV-1568: Verify case detail "Runs & controls" live output auto-follow pauses on
// wheel/touch/keyboard scroll away from bottom, keeps reading position across repeated updates,
// auto-resumes when returning to bottom or clicking Follow, and preserves explicit manual Follow off.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

function makeLiveLines(count) {
  const lines = [];
  for (let i = 1; i <= count; i++) {
    const idx = String(i).padStart(2, '0');
    lines.push(`LIVE-LINE-${idx}: executing diagnostic step ${idx} with enough text to occupy a full readable row in both desktop and mobile viewports.`);
  }
  return lines.join('\n\n');
}

async function runScenario(browser, { name, width, height, lang, theme, mobile }) {
  const page = await open(browser, width, {
    height,
    lang,
    theme,
    isMobile: mobile,
    hasTouch: mobile,
  });
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err)));

  try {
    const initialLines = makeLiveLines(4);
    await page.evaluate(({ initialText }) => {
      const cardEl = document.querySelector('[data-panel-key^="card/"]');
      if (!cardEl) throw new Error('No case card found in demo');
      const id = cardEl.dataset.panelKey.slice(5);
      const originalFetch = window.fetch.bind(window);
      const state = window.__followTest = {
        id,
        lineCount: 4,
        text: initialText,
        reads: 0,
      };
      window.fetch = async (url, init) => {
        const u = new URL(url, location.origin);
        const resp = await originalFetch(url, init);
        if (u.pathname !== '/api/cases/' + encodeURIComponent(id)) return resp;
        const data = await resp.json();
        state.reads++;
        const row = data.cases && data.cases[0];
        if (row) {
          row.state = 'cell_running';
          row.aborted = false;
          row.active_runs = [{
            run_id: 'run-live-1568',
            case_id: id,
            seat_id: row.assigned_seat || 'seat-ui',
            delegate: 'agy',
            task_id: 'case_solve',
            mode: 'execute',
            started_at: '2027-01-01T10:00:00Z',
            updated_at: `2027-01-01T10:00:${String(Math.min(59, state.reads)).padStart(2, '0')}Z`,
            request_summary: 'Verify live output follow scroll pause and resume',
            latest_output: state.text,
          }];
        }
        return Response.json(data);
      };
      NervConsole.go('/work/cases/' + encodeURIComponent(id));
    }, { initialText: initialLines });

    // Switch to Runs & controls tab if not already active
    const runsTab = page.locator('[data-case-tab="runs"]');
    await runsTab.waitFor({ state: 'visible', timeout: 10000 });
    const isRunsActive = await runsTab.evaluate((el) => el.getAttribute('aria-selected') === 'true' || el.hasAttribute('active'));
    if (!isRunsActive) {
      await runsTab.click();
    }

    const followBtn = page.locator('#case-agent-output-feed [data-log-follow]');
    const liveEl = page.locator('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
    await followBtn.waitFor({ state: 'visible', timeout: 10000 });
    await liveEl.waitFor({ state: 'visible', timeout: 10000 });
    await page.waitForFunction(() => {
      const el = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      return el && el.textContent && el.textContent.includes('LIVE-LINE-04');
    });

    const triggerLiveAppend = async (newLineCount) => {
      const nextText = makeLiveLines(newLineCount);
      const prevReads = await page.evaluate(({ text, count }) => {
        window.__followTest.lineCount = count;
        window.__followTest.text = text;
        return window.__followTest.reads;
      }, { text: nextText, count: newLineCount });
      await page.evaluate(() => {
        const refreshBtn = document.getElementById('refresh');
        if (refreshBtn) refreshBtn.click();
      });
      await page.waitForFunction(
        ({ reads, marker }) => {
          const el = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
          return window.__followTest.reads > reads && el && el.textContent.includes(marker);
        },
        { reads: prevReads, marker: `LIVE-LINE-${String(newLineCount).padStart(2, '0')}` },
        { timeout: 10000 }
      );
      await page.waitForTimeout(80);
    };

    // Wait for initial programmatic scroll grace window to finish
    await page.waitForTimeout(260);

    // 1. Initial state is Follow ON; manually turning Follow OFF persists even when reaching bottom
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'true', `${name}: initial Follow must be true`);
    assert.equal(await followBtn.getAttribute('data-log-follow-state'), 'following', `${name}: initial state must be following`);

    await followBtn.click();
    await page.waitForTimeout(80);
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'false', `${name}: manual click must disable Follow`);
    assert.equal(await followBtn.getAttribute('aria-pressed'), 'false', `${name}: aria-pressed must be false on manual off`);
    assert.equal(await followBtn.getAttribute('data-log-follow-state'), 'manual-off', `${name}: state must be manual-off`);

    const scrollBeforeManualGrowth = await page.evaluate(() => window.scrollY);
    await triggerLiveAppend(44);
    await triggerLiveAppend(45);
    const afterManualGrowth = await page.evaluate(() => ({
      scrollY: window.scrollY,
      follow: document.querySelector('#case-agent-output-feed [data-log-follow]').getAttribute('data-log-follow'),
      state: document.querySelector('#case-agent-output-feed [data-log-follow]').getAttribute('data-log-follow-state'),
    }));
    assert.equal(afterManualGrowth.follow, 'false', `${name}: manual off must stay false during output growth`);
    assert.equal(afterManualGrowth.state, 'manual-off', `${name}: state must remain manual-off`);
    assert.ok(
      Math.abs(afterManualGrowth.scrollY - scrollBeforeManualGrowth) <= 2,
      `${name}: manual off must not auto-scroll (${scrollBeforeManualGrowth} -> ${afterManualGrowth.scrollY})`
    );

    // Scroll all the way to the bottom of live output: manual-off MUST NOT auto-resume
    await page.evaluate(() => {
      const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const r = live.getBoundingClientRect();
      window.scrollBy(0, r.bottom - window.innerHeight);
    });
    await page.waitForTimeout(120);
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'false', `${name}: manual off must NOT auto-resume at bottom`);
    assert.equal(await followBtn.getAttribute('data-log-follow-state'), 'manual-off', `${name}: manual-off state must persist at bottom`);

    // 2. Explicitly clicking Follow resumes tracking and jumps to latest output
    await followBtn.click();
    await page.waitForTimeout(260);
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'true', `${name}: clicking Follow must re-enable Follow`);
    assert.equal(await followBtn.getAttribute('data-log-follow-state'), 'following', `${name}: state must be following`);

    await triggerLiveAppend(46);
    await page.waitForTimeout(260);
    const afterActiveFollow = await page.evaluate(() => {
      const el = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const r = el.getBoundingClientRect();
      return { bottom: r.bottom, vh: window.innerHeight, scrollY: window.scrollY };
    });
    assert.ok(
      afterActiveFollow.bottom <= afterActiveFollow.vh + 32,
      `${name}: active follow should keep live output bottom near viewport (${afterActiveFollow.bottom} vs ${afterActiveFollow.vh})`
    );

    // 3. Scroll UP via wheel (desktop) or touch drag + scroll (mobile) to read earlier output
    if (!mobile) {
      await page.mouse.move(Math.floor(width / 2), Math.floor(height / 2));
      for (let i = 0; i < 6; i++) {
        await page.mouse.wheel(0, -260);
        await page.waitForTimeout(40);
      }
    } else {
      await page.evaluate(() => {
        const startY = 220;
        const endY = 520;
        const target = document.querySelector('#case-agent-output-feed .agent-live-activity') || document.body;
        try {
          const t1 = new Touch({ identifier: 1, target, clientX: 180, clientY: startY, pageX: 180, pageY: startY });
          const t2 = new Touch({ identifier: 1, target, clientX: 180, clientY: endY, pageX: 180, pageY: endY });
          target.dispatchEvent(new TouchEvent('touchstart', { bubbles: true, cancelable: true, touches: [t1], changedTouches: [t1] }));
          target.dispatchEvent(new TouchEvent('touchmove', { bubbles: true, cancelable: true, touches: [t2], changedTouches: [t2] }));
          target.dispatchEvent(new TouchEvent('touchend', { bubbles: true, cancelable: true, touches: [], changedTouches: [t2] }));
        } catch (_) {}
        window.scrollBy(0, -900);
      });
    }
    await page.waitForTimeout(120);

    const pausedState = await page.evaluate(() => {
      const btn = document.querySelector('#case-agent-output-feed [data-log-follow]');
      const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const paras = Array.from(live.querySelectorAll('p'));
      const anchor = paras.find((p) => {
        const r = p.getBoundingClientRect();
        return r.top >= 80 && r.bottom <= window.innerHeight - 40;
      }) || paras[Math.floor(paras.length / 3)];
      return {
        follow: btn.getAttribute('data-log-follow'),
        pressed: btn.getAttribute('aria-pressed'),
        state: btn.getAttribute('data-log-follow-state'),
        activeClass: btn.classList.contains('is-active'),
        scrollY: window.scrollY,
        anchorText: anchor ? anchor.textContent.slice(0, 12) : '',
        anchorTop: anchor ? anchor.getBoundingClientRect().top : -1,
      };
    });
    assert.equal(pausedState.follow, 'false', `${name}: scrolling up must pause Follow`);
    assert.equal(pausedState.pressed, 'false', `${name}: aria-pressed must be false when paused`);
    assert.equal(pausedState.state, 'paused', `${name}: state must be paused`);
    assert.equal(pausedState.activeClass, false, `${name}: is-active class must be removed when paused`);
    assert.ok(pausedState.anchorText.startsWith('LIVE-LINE-'), `${name}: anchor line must be visible`);

    // Deliver 5 consecutive live output updates while paused; reading position MUST NOT move
    for (let n = 47; n <= 51; n++) {
      await triggerLiveAppend(n);
      const check = await page.evaluate((marker) => {
        const btn = document.querySelector('#case-agent-output-feed [data-log-follow]');
        const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
        const anchor = Array.from(live.querySelectorAll('p')).find((p) => p.textContent.startsWith(marker));
        return {
          follow: btn.getAttribute('data-log-follow'),
          scrollY: window.scrollY,
          anchorTop: anchor ? anchor.getBoundingClientRect().top : -9999,
        };
      }, pausedState.anchorText);
      assert.equal(check.follow, 'false', `${name}: update #${n} must stay paused`);
      assert.ok(
        Math.abs(check.anchorTop - pausedState.anchorTop) <= 2,
        `${name}: update #${n} moved reading line ${pausedState.anchorText} from ${pausedState.anchorTop} to ${check.anchorTop}`
      );
      assert.ok(
        Math.abs(check.scrollY - pausedState.scrollY) <= 2,
        `${name}: update #${n} changed scrollY from ${pausedState.scrollY} to ${check.scrollY}`
      );
    }

    // 4. Scroll back down to the bottom of live output -> auto-resumes Follow
    await page.evaluate(() => {
      const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const r = live.getBoundingClientRect();
      window.scrollBy(0, r.bottom - window.innerHeight);
    });
    await page.waitForTimeout(120);
    const resumedByScroll = await page.evaluate(() => {
      const btn = document.querySelector('#case-agent-output-feed [data-log-follow]');
      return {
        follow: btn.getAttribute('data-log-follow'),
        state: btn.getAttribute('data-log-follow-state'),
        activeClass: btn.classList.contains('is-active'),
      };
    });
    assert.equal(resumedByScroll.follow, 'true', `${name}: scrolling back to bottom must auto-resume Follow`);
    assert.equal(resumedByScroll.state, 'following', `${name}: state must return to following`);
    assert.equal(resumedByScroll.activeClass, true, `${name}: is-active must be restored`);

    await triggerLiveAppend(52);
    await page.waitForTimeout(260);
    const followedAfterResume = await page.evaluate(() => {
      const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const r = live.getBoundingClientRect();
      return { bottom: r.bottom, vh: window.innerHeight };
    });
    assert.ok(
      followedAfterResume.bottom <= followedAfterResume.vh + 32,
      `${name}: resumed follow must track update #52 to bottom (${followedAfterResume.bottom} vs ${followedAfterResume.vh})`
    );

    // 5. Pause via keyboard (PageUp) and resume via Follow button click
    await page.evaluate(() => {
      if (document.activeElement && document.activeElement !== document.body) {
        document.activeElement.blur();
      }
    });
    await page.keyboard.press('PageUp');
    await page.keyboard.press('PageUp');
    await page.waitForTimeout(120);
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'false', `${name}: keyboard PageUp must pause Follow`);
    assert.equal(await followBtn.getAttribute('data-log-follow-state'), 'paused', `${name}: keyboard PageUp must set state=paused`);

    await triggerLiveAppend(53);
    assert.equal(await followBtn.getAttribute('data-log-follow'), 'false', `${name}: must stay paused after keyboard pause`);

    await followBtn.click();
    await page.waitForTimeout(260);
    const resumedByClick = await page.evaluate(() => {
      const btn = document.querySelector('#case-agent-output-feed [data-log-follow]');
      const live = document.querySelector('#case-agent-output-feed .agent-output-item[data-live-run="true"] > .agent-live-activity');
      const r = live.getBoundingClientRect();
      return {
        follow: btn.getAttribute('data-log-follow'),
        state: btn.getAttribute('data-log-follow-state'),
        bottom: r.bottom,
        vh: window.innerHeight,
        overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      };
    });
    assert.equal(resumedByClick.follow, 'true', `${name}: clicking Follow must resume`);
    assert.equal(resumedByClick.state, 'following', `${name}: clicking Follow must set state=following`);
    assert.ok(
      resumedByClick.bottom <= resumedByClick.vh + 32,
      `${name}: clicking Follow must scroll latest output into view (${resumedByClick.bottom} vs ${resumedByClick.vh})`
    );
    assert.equal(resumedByClick.overflow, 0, `${name}: horizontal overflow must be 0`);
    assert.equal(pageErrors.length, 0, `${name}: page errors must be 0 (${pageErrors.join('; ')})`);

    console.log(`PASS ${name}: manual-off persistence, follow-track, wheel/touch/keyboard pause, 5x stable reading position, scroll-bottom auto-resume, click resume, overflow=0`);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await runScenario(browser, { name: 'desktop-dark-ko', width: 1440, height: 900, lang: 'ko', theme: 'dark', mobile: false });
    await runScenario(browser, { name: 'desktop-light-en', width: 1440, height: 900, lang: 'en', theme: 'light', mobile: false });
    await runScenario(browser, { name: 'mobile-dark-ko', width: 390, height: 844, lang: 'ko', theme: 'dark', mobile: true });
    await runScenario(browser, { name: 'mobile-light-en', width: 390, height: 844, lang: 'en', theme: 'light', mobile: true });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
