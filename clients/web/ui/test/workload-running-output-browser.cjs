'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies CASE-NERV-1208:
//   - Running workload cards on /dashboard and /agents render normalized 1-2 line output summary (.workload-kcard-output)
//   - Queued / Done cards never render .workload-kcard-output
//   - Markdown/code-fence noise is stripped into clean plain text with -webkit-line-clamp: 2 and zero horizontal overflow
//   - Live SSE/polling refresh (both unchanged and streaming latest_output update) patches in-place with exact DOM node identity and <= 2px scroll delta
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

async function verifyScenario(browser, { width, lang, theme, capture }) {
  const page = await open(browser, width);
  try {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate(({ l, th }) => {
      document.documentElement.setAttribute('data-theme', th);
      if (l === 'en') NervConsole.setLang('en');
      window.__streamOutOverride = '';
      const origFetch = window.fetch;
      window.fetch = async (url, init) => {
        const resp = await origFetch(url, init);
        const u = String(url);
        if (window.__streamOutOverride && /\/api\/agents(\?|$)/.test(u)) {
          const data = await resp.clone().json();
          if (Array.isArray(data.active_runs) && data.active_runs.length > 0) {
            data.active_runs[0].latest_output = window.__streamOutOverride;
            data.active_runs[0].output_headline = window.__streamOutOverride;
          }
          if (Array.isArray(data.companion_workloads)) {
            for (const wl of data.companion_workloads) {
              if (Array.isArray(wl.current_work) && wl.current_work.length > 0) {
                wl.current_work[0].latest_output = window.__streamOutOverride;
              }
            }
          }
          return Response.json(data, { status: resp.status });
        }
        return resp;
      };
      NervConsole.go('/dashboard');
    }, { l: lang, th: theme });

    await page.waitForSelector('.workload-kcard.is-running .workload-kcard-output', { timeout: 15000 });
    await page.waitForTimeout(250);

    // 1. Verify /dashboard running card output presence, 2-line clamp, zero overflow, and absence on queued/done cards
    const dashMetrics = await page.evaluate(() => {
      const runningOut = Array.from(document.querySelectorAll('#companion-workloads-panel .workload-kcard.is-running .workload-kcard-output'));
      const nonRunningOut = document.querySelectorAll('#companion-workloads-panel .workload-kcard.is-queued .workload-kcard-output, #companion-workloads-panel .workload-kcard.is-done .workload-kcard-output').length;
      const first = runningOut[0];
      const st = first ? getComputedStyle(first) : null;
      return {
        runningOutCount: runningOut.length,
        nonRunningOut,
        text: first ? first.textContent.trim() : '',
        lineClamp: st ? st.webkitLineClamp : '',
        overflow: st ? st.overflow : '',
        noHOverflow: first ? first.scrollWidth <= first.clientWidth + 2 : false,
        docNoHOverflow: document.documentElement.scrollWidth <= window.innerWidth + 2,
      };
    });
    assert.ok(dashMetrics.runningOutCount >= 1, `[${width}/${lang}/${theme}] expected >=1 running card with .workload-kcard-output`);
    assert.equal(dashMetrics.nonRunningOut, 0, `[${width}/${lang}/${theme}] queued/done cards must not render .workload-kcard-output`);
    assert.ok(dashMetrics.text.length > 5, `[${width}/${lang}/${theme}] output snippet must be non-empty`);
    assert.equal(dashMetrics.lineClamp, '2', `[${width}/${lang}/${theme}] .workload-kcard-output must use -webkit-line-clamp: 2`);
    assert.equal(dashMetrics.overflow, 'hidden', `[${width}/${lang}/${theme}] .workload-kcard-output must hide overflow`);
    assert.equal(dashMetrics.noHOverflow, true, `[${width}/${lang}/${theme}] .workload-kcard-output must not overflow horizontally`);
    assert.equal(dashMetrics.docNoHOverflow, true, `[${width}/${lang}/${theme}] document must not overflow horizontally`);

    if (capture && CAPTURE_DIR) {
      fs.mkdirSync(CAPTURE_DIR, { recursive: true });
      await page.locator('#companion-workloads-panel').scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(CAPTURE_DIR, `workload-output-1208-after-${width}-${lang}-${theme}.png`) });
    }

    // 2. Verify live streaming output update patches in-place (exact same card DOM node + <= 2px scroll delta + markdown noise stripped)
    const livePatch = await page.evaluate(async () => {
      const card = document.querySelector('#companion-workloads-panel .workload-kcard.is-running');
      const scroller = [document.querySelector('.desk'), document.scrollingElement || document.documentElement]
        .find(el => el && el.scrollHeight > el.clientHeight + 40) || document.scrollingElement;
      const isWin = scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body;
      const targetS = Math.min(100, Math.max(0, scroller.scrollHeight - scroller.clientHeight));
      if (isWin) window.scrollTo(0, targetS);
      else scroller.scrollTop = targetS;
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      const scrollBefore = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);

      window.__cardRef = card;
      window.__streamOutOverride = '```go\n### Step 2\n- **Verifying** `token_refresh` race test (5/5)\n```';
      document.getElementById('refresh')?.onclick?.();
      await new Promise(r => setTimeout(r, 450));

      const cardAfter = document.querySelector('#companion-workloads-panel .workload-kcard.is-running');
      const outEl = cardAfter ? cardAfter.querySelector('.workload-kcard-output') : null;
      const scrollAfter = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);
      return {
        sameCardNode: Boolean(cardAfter && cardAfter === window.__cardRef && cardAfter.isConnected),
        textAfter: outEl ? outEl.textContent.trim() : '',
        scrollDelta: Math.abs(scrollAfter - scrollBefore),
      };
    });
    assert.equal(livePatch.sameCardNode, true, `[${width}/${lang}/${theme}] live output update must patch in-place without recreating card DOM`);
    assert.ok(livePatch.textAfter.includes('Step 2') && livePatch.textAfter.includes('Verifying token_refresh race test (5/5)'),
      `[${width}/${lang}/${theme}] normalized text must strip markdown fences/bullets (got: ${livePatch.textAfter})`);
    assert.equal(livePatch.textAfter.includes('```') || livePatch.textAfter.includes('###') || livePatch.textAfter.includes('**'), false,
      `[${width}/${lang}/${theme}] raw markdown noise must be stripped (got: ${livePatch.textAfter})`);
    assert.ok(livePatch.scrollDelta <= 2, `[${width}/${lang}/${theme}] live output update must not jump scroll (delta=${livePatch.scrollDelta}px)`);

    // 3. Verify /agents companion workloads matrix also renders .workload-kcard-output
    await page.evaluate(() => NervConsole.go('/agents'));
    await page.waitForSelector('#companion-workloads-panel .workload-kcard.is-running .workload-kcard-output', { timeout: 15000 });
    const agentsOut = await page.evaluate(() => {
      const el = document.querySelector('#companion-workloads-panel .workload-kcard.is-running .workload-kcard-output');
      const nonRun = document.querySelectorAll('#companion-workloads-panel .workload-kcard.is-queued .workload-kcard-output, #companion-workloads-panel .workload-kcard.is-done .workload-kcard-output').length;
      return { text: el ? el.textContent.trim() : '', nonRun };
    });
    assert.ok(agentsOut.text.includes('Verifying token_refresh race test'), `[${width}/${lang}/${theme}] /agents running card must show normalized output`);
    assert.equal(agentsOut.nonRun, 0, `[${width}/${lang}/${theme}] /agents queued/done cards must not render output`);

    console.log(`PASS CASE-NERV-1208 [${width}px/${lang}/${theme}] /dashboard + /agents running output preview, markdown strip, 2-line clamp, in-place patch`);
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
    await verifyScenario(browser, { width: 390, lang: 'ko', theme: 'dark', capture: true });
    await verifyScenario(browser, { width: 1440, lang: 'en', theme: 'light', capture: false });
    console.log('ALL CASE-NERV-1208 WORKLOAD RUNNING OUTPUT PREVIEW CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
