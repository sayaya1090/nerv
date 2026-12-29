'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1224 console-wide refresh stability across /work, /routines, /work/cases, /cases/{id},
// /agents, /companions, /companions/{id}, /hub, /cost, /settings — including:
//   - unchanged volatile-timestamp refresh (DOM identity, non-zero scroll, focus, input, <details>)
//   - 1-item partial mutation (mutated item updates while all OTHER unchanged items keep exact DOM node identity)
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const CAPTURE_PREFIX = process.env.CAPTURE_PREFIX || 'refresh-1224-after';

async function installRefreshInterceptor(page) {
  await page.evaluate(() => {
    window.__refreshTick = 0;
    window.__mutateOne = ''; // 'seat' | 'hub' | 'cost' | 'case' | ''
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
          // Optional single-item mutations to verify partial patching preserves sibling DOM nodes
          if (window.__mutateOne === 'seat' && /\/api\/seats(\?|$)/.test(u) && Array.isArray(data.seats) && data.seats.length >= 2) {
            data.seats[0].responsibility = 'Updated R&R tick ' + window.__refreshTick;
            window.__mutatedPanelKey = 'seat/' + data.seats[0].seat_id;
          }
          if (window.__mutateOne === 'hub' && /\/api\/hub(\?|$)/.test(u) && Array.isArray(data.artifacts) && data.artifacts.length >= 2) {
            data.artifacts[0].title = (data.artifacts[0].title || 'Doc') + ' [rev ' + window.__refreshTick + ']';
            const uri = String(data.artifacts[0].artifact_uri || '');
            const slash = uri.indexOf('/');
            window.__mutatedPanelKey = 'hub-folder/' + (slash > 0 ? uri.slice(0, slash) : '__root__');
          }
          if (window.__mutateOne === 'cost' && /\/api\/cost(\?|$)/.test(u) && Array.isArray(data.by_seat) && data.by_seat.length >= 2) {
            data.by_seat[0].tokens_used = Number(data.by_seat[0].tokens_used || 1000) + 777;
            window.__mutatedPanelKey = 'cost-seat/' + (data.by_seat[0].zone || 'secure') + '/' + data.by_seat[0].seat_id;
          }
          if (window.__mutateOne === 'case' && /\/api\/cases(\?|$)/.test(u) && Array.isArray(data.cases) && data.cases.length >= 2) {
            const active = data.cases.filter(c => !c.archived);
            if (active.length >= 2) {
              active[0].goal = (active[0].goal || 'Case') + ' [tick ' + window.__refreshTick + ']';
              window.__mutatedPanelKey = 'card/' + active[0].case_id;
            }
          }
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
    await installRefreshInterceptor(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    // 1. Unchanged volatile-timestamp refresh across ALL audited screens (including /work, /routines, detail views)
    const screens = [
      { name: 'work', route: '/work', selector: '.work-view', focusSel: '.work-tab-link, .work-view a', inputSel: '.work-search input' },
      { name: 'routines', route: '/routines', selector: '.work-view', focusSel: '.work-tab-link, .work-view a', inputSel: '.work-search input' },
      { name: 'work-cases', route: '/work/cases', selector: '[data-panel-key="triage"], [data-panel-key^="card/"]', focusSel: '[data-panel-key="triage"] summary, [data-panel-key^="card/"] a' },
      { name: 'agents', route: '/agents', selector: '[data-panel-key^="agent/"]', focusSel: '[data-panel-key^="agent/"] button, [data-panel-key^="agent/"] a', inputSel: '#agents-search-input input' },
      { name: 'companions', route: '/companions', selector: '[data-panel-key^="seat/"]', focusSel: '[data-panel-key^="seat/"] button, [data-panel-key^="seat/"] a', inputSel: '#seats-search-input input' },
      { name: 'hub', route: '/hub', selector: '.hub-home-folder-card', focusSel: '.hub-home-folder-card button', inputSel: '#hub-wiki-search input' },
      { name: 'cost', route: '/cost', selector: '[data-panel-key^="cost-seat/"], .cost-section', focusSel: '.cost-section button, .cost-section summary', inputSel: '#cost-target-search input' },
      { name: 'settings', route: '/settings', selector: '[data-panel-key="settings-scheduler"], [data-panel-key="settings-ws-scheduler"]', focusSel: '[data-panel-key="settings-scheduler"] button, [data-panel-key="settings-ws-scheduler"] button' },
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

      const result = await page.evaluate(async ({ sel, focusSel, inputSel }) => {
        const probe = document.querySelector(sel);
        if (!probe) return { ok: false, reason: 'missing probe' };

        // Optional active input value preservation check
        let inputEl = inputSel ? document.querySelector(inputSel) : null;
        let typedVal = '';
        if (inputEl && !inputEl.disabled) {
          typedVal = 'keep-me';
          inputEl.value = typedVal;
          inputEl.focus();
        } else {
          const focusEl = document.querySelector(focusSel);
          if (focusEl && typeof focusEl.focus === 'function') focusEl.focus();
        }
        const activeBefore = document.activeElement;
        const detailsEl = probe.matches('details') ? probe : probe.querySelector('details');
        if (detailsEl) detailsEl.open = true;

        const scroller = [document.querySelector('.desk'), document.scrollingElement || document.documentElement]
          .find(el => el && el.scrollHeight > el.clientHeight + 40) || document.scrollingElement;
        const isWin = scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body;
        const maxS = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
        const targetS = Math.min(120, maxS);
        if (isWin) window.scrollTo(0, targetS);
        else scroller.scrollTop = targetS;
        await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
        const scrollBefore = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);

        window.__probeEl = probe;
        window.__refreshTick += 1;
        document.getElementById('refresh')?.onclick?.();
        await new Promise(r => setTimeout(r, 400));

        const cur = document.querySelector(sel);
        const scrollAfter = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);
        const inputAfter = inputEl ? inputEl.value : '';
        return {
          ok: true,
          sameNode: Boolean(cur && window.__probeEl === cur && cur.isConnected),
          focusPreserved: !activeBefore || document.activeElement === activeBefore,
          detailsPreserved: !detailsEl || detailsEl.open === true,
          inputPreserved: !inputEl || inputAfter === typedVal,
          scrollBefore,
          scrollDelta: Math.abs(scrollAfter - scrollBefore),
        };
      }, { sel: s.selector, focusSel: s.focusSel, inputSel: s.inputSel || '' });

      assert.equal(result.ok, true, `${s.name} (${width}px/${lang}): ${result.reason || ''}`);
      assert.equal(result.sameNode, true, `${s.name} (${width}px/${lang}): unchanged DOM recreated on volatile refresh`);
      assert.equal(result.focusPreserved, true, `${s.name} (${width}px/${lang}): focus lost on refresh`);
      assert.equal(result.detailsPreserved, true, `${s.name} (${width}px/${lang}): <details> collapsed on refresh`);
      assert.equal(result.inputPreserved, true, `${s.name} (${width}px/${lang}): active input value lost on refresh`);
      assert.ok(result.scrollDelta <= 2, `${s.name} (${width}px/${lang}): scroll jumped by ${result.scrollDelta}px`);
    }

    // 2. Detail views: /cases/{id} and /companions/{id}
    await page.evaluate(() => NervConsole.go('/work/cases'));
    await page.waitForSelector('[data-panel-key^="card/"]', { timeout: 15000 });
    const firstCaseId = await page.evaluate(() => {
      const el = document.querySelector('[data-panel-key^="card/"]');
      return el ? el.getAttribute('data-panel-key').slice('card/'.length) : '';
    });
    if (firstCaseId) {
      await page.evaluate(cid => NervConsole.go('/cases/' + encodeURIComponent(cid)), firstCaseId);
      await page.waitForSelector('[data-panel-key="overview"]', { timeout: 15000 });
      const detailOk = await page.evaluate(async () => {
        const el = document.querySelector('[data-panel-key="overview"]');
        window.__refreshTick += 1;
        document.getElementById('refresh')?.onclick?.();
        await new Promise(r => setTimeout(r, 400));
        return el === document.querySelector('[data-panel-key="overview"]');
      });
      assert.equal(detailOk, true, `/cases/${firstCaseId} (${width}px/${lang}): overview panel recreated on volatile refresh`);
    }

    await page.evaluate(() => NervConsole.go('/companions'));
    await page.waitForSelector('[data-panel-key^="seat/"]', { timeout: 15000 });
    const firstSeatId = await page.evaluate(() => {
      const el = document.querySelector('[data-panel-key^="seat/"]');
      return el ? el.getAttribute('data-panel-key').slice('seat/'.length) : '';
    });
    if (firstSeatId) {
      await page.evaluate(sid => NervConsole.go('/companions/' + encodeURIComponent(sid)), firstSeatId);
      await page.waitForSelector('[data-panel-key^="seat-hub-content/"]', { timeout: 15000 });
      const seatDetailOk = await page.evaluate(async () => {
        const el = document.querySelector('[data-panel-key^="seat-hub-content/"]');
        window.__refreshTick += 1;
        document.getElementById('refresh')?.onclick?.();
        await new Promise(r => setTimeout(r, 400));
        return el === document.querySelector('[data-panel-key^="seat-hub-content/"]');
      });
      assert.equal(seatDetailOk, true, `/companions/${firstSeatId} (${width}px/${lang}): detail content recreated on volatile refresh`);
    }

    // 3. Single-item mutation partial patch tests (mutate 1 item -> sibling unchanged items MUST keep exact DOM identity!)
    const partialChecks = [
      { name: 'companions', route: '/companions', mutate: 'seat', selector: '[data-panel-key^="seat/"]' },
      { name: 'hub', route: '/hub', mutate: 'hub', selector: '[data-panel-key^="hub-folder/"]' },
      { name: 'cost', route: '/cost', mutate: 'cost', selector: '[data-panel-key^="cost-seat/"]' },
      { name: 'work-cases', route: '/work/cases', mutate: 'case', selector: '[data-panel-key^="card/"]' },
    ];
    for (const p of partialChecks) {
      await page.evaluate(r => NervConsole.go(r), p.route);
      await page.waitForSelector(p.selector, { timeout: 15000 });
      await page.waitForTimeout(200);
      const res = await page.evaluate(async ({ sel, mut }) => {
        const before = Array.from(document.querySelectorAll(sel));
        if (before.length < 2) return { skipped: true, count: before.length };
        const beforeMap = new Map(before.map(el => [el.getAttribute('data-panel-key'), el]));
        window.__mutatedPanelKey = '';
        window.__mutateOne = mut;
        window.__refreshTick += 1;
        document.getElementById('refresh')?.onclick?.();
        await new Promise(r => setTimeout(r, 400));
        window.__mutateOne = '';
        const mutatedKey = window.__mutatedPanelKey;
        const after = Array.from(document.querySelectorAll(sel));
        const afterSet = new Set(after);
        let siblings = 0;
        let keptSiblings = 0;
        const recreated = [];
        for (const [k, el] of beforeMap.entries()) {
          if (k === mutatedKey) continue;
          siblings++;
          if (afterSet.has(el) && el.isConnected) keptSiblings++;
          else recreated.push(k);
        }
        return { skipped: false, mutatedKey, total: before.length, siblings, keptSiblings, recreated };
      }, { sel: p.selector, mut: p.mutate });
      if (!res.skipped) {
        assert.equal(res.keptSiblings, res.siblings,
          `${p.name} (${width}px/${lang}): mutating ${res.mutatedKey} recreated sibling items (${res.keptSiblings}/${res.siblings} kept, recreated=${JSON.stringify(res.recreated)})`);
      }
    }

    console.log(`PASS ALL [${width}px/${lang}] 8 list screens + 2 detail screens + 4 partial-patch checks`);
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
    console.log('ALL CONSOLE REFRESH STABILITY & PARTIAL PATCH CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
