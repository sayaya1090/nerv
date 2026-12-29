'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1224 console-wide refresh stability across /agents, /companions, /hub, /cost, /settings, /work/cases.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const CAPTURE_PREFIX = process.env.CAPTURE_PREFIX || 'refresh-1224-after';

async function installVolatileTimestampInjector(page) {
  await page.evaluate(() => {
    window.__refreshTick = 0;
    const origFetch = window.fetch;
    function bumpVolatile(obj, ts) {
      if (!obj || typeof obj !== 'object') return obj;
      if (Array.isArray(obj)) {
        for (const item of obj) bumpVolatile(item, ts);
        return obj;
      }
      obj.updated_at = ts;
      obj.checked_at = ts;
      obj.observed_at = ts;
      obj.last_seen = ts;
      obj.last_heartbeat = ts;
      obj.fetched_at = ts;
      obj.synced_at = ts;
      obj.last_run_at = ts;
      for (const k of Object.keys(obj)) {
        if (obj[k] && typeof obj[k] === 'object') bumpVolatile(obj[k], ts);
      }
      return obj;
    }
    window.fetch = async (url, init) => {
      const resp = await origFetch(url, init);
      const u = String(url);
      if (u.includes('/api/')) {
        try {
          const cloned = resp.clone();
          const data = await cloned.json();
          const ts = `2026-12-29T10:${String(10 + window.__refreshTick).padStart(2, '0')}:00Z`;
          bumpVolatile(data, ts);
          return Response.json(data, { status: resp.status });
        } catch {
          return resp;
        }
      }
      return resp;
    };
  });
}

async function verifyViewport(browser, { width, lang, capture }) {
  const page = await open(browser, width);
  try {
    await installVolatileTimestampInjector(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    const screens = [
      { name: 'agents', route: '/agents', selector: '[data-panel-key^="agent/"]', focusSel: '[data-panel-key^="agent/"] button, [data-panel-key^="agent/"] a' },
      { name: 'companions', route: '/companions', selector: '[data-panel-key^="seat/"]', focusSel: '[data-panel-key^="seat/"] button, [data-panel-key^="seat/"] a' },
      { name: 'hub', route: '/hub', selector: '.hub-home-folder-card', focusSel: '.hub-home-folder-card button' },
      { name: 'cost', route: '/cost', selector: '.cost-section', focusSel: '.cost-section button, .cost-section summary' },
      { name: 'settings', route: '/settings', selector: '[data-panel-key="settings-scheduler"], [data-panel-key="settings-ws-scheduler"]', focusSel: '[data-panel-key="settings-scheduler"] button, [data-panel-key="settings-ws-scheduler"] button' },
      { name: 'work-cases', route: '/work/cases', selector: '[data-panel-key="triage"], [data-panel-key^="card/"]', focusSel: '[data-panel-key="triage"] summary, [data-panel-key^="card/"] a' },
    ];

    for (const s of screens) {
      await page.evaluate(r => NervConsole.go(r), s.route);
      await page.waitForSelector(s.selector, { timeout: 15000 });
      await page.waitForTimeout(250);

      if (capture && CAPTURE_DIR && (width === 1440 ? ['hub', 'companions', 'cost', 'agents'].includes(s.name) : s.name === 'hub')) {
        await page.screenshot({
          path: path.join(CAPTURE_DIR, `${CAPTURE_PREFIX}-${s.name}-${width}-${lang}.png`),
          fullPage: false,
        });
      }

      const result = await page.evaluate(async ({ sel, focusSel }) => {
        const probe = document.querySelector(sel);
        if (!probe) return { ok: false, reason: 'missing probe' };
        const focusEl = document.querySelector(focusSel);
        if (focusEl && typeof focusEl.focus === 'function') focusEl.focus();
        const detailsEl = probe.matches('details') ? probe : probe.querySelector('details');
        if (detailsEl) detailsEl.open = true;

        window.scrollTo(0, 80);
        await new Promise(r => requestAnimationFrame(r));
        const scrollBefore = Math.round(window.scrollY);

        window.__probeEl = probe;
        window.__focusEl = focusEl || null;
        window.__detailsEl = detailsEl || null;
        window.__refreshTick += 1;

        const btn = document.getElementById('refresh');
        if (btn && typeof btn.onclick === 'function') btn.onclick();
        await new Promise(r => setTimeout(r, 450));

        const cur = document.querySelector(sel);
        const scrollAfter = Math.round(window.scrollY);
        return {
          ok: true,
          sameNode: Boolean(cur && window.__probeEl === cur && cur.isConnected),
          focusPreserved: !window.__focusEl || document.activeElement === window.__focusEl,
          detailsPreserved: !window.__detailsEl || window.__detailsEl.open === true,
          scrollDelta: Math.abs(scrollAfter - scrollBefore),
        };
      }, { sel: s.selector, focusSel: s.focusSel });

      assert.equal(result.ok, true, `${s.name} (${width}px/${lang}): ${result.reason || ''}`);
      assert.equal(result.sameNode, true, `${s.name} (${width}px/${lang}): unchanged panel DOM must not be recreated on volatile timestamp refresh`);
      assert.equal(result.focusPreserved, true, `${s.name} (${width}px/${lang}): keyboard focus must remain preserved on refresh`);
      assert.equal(result.detailsPreserved, true, `${s.name} (${width}px/${lang}): expanded <details> must remain open on refresh`);
      assert.ok(result.scrollDelta <= 2, `${s.name} (${width}px/${lang}): scroll jumped by ${result.scrollDelta}px`);
      console.log(`PASS [${s.name}] ${width}px/${lang} sameNode=${result.sameNode} focus=${result.focusPreserved} details=${result.detailsPreserved} scrollDelta=${result.scrollDelta}px`);
    }
  } finally {
    await page.close();
  }
}

async function run() {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyViewport(browser, { width: 1440, lang: 'ko', capture: true });
    await verifyViewport(browser, { width: 390, lang: 'ko', capture: true });
    await verifyViewport(browser, { width: 1440, lang: 'en', capture: false });
    console.log('ALL CONSOLE REFRESH STABILITY CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
