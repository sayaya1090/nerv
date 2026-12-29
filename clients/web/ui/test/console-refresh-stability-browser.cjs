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
    window.__frozenBase = {};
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
          let data = await cloned.json();
          const apiKey = u.replace(/^https?:\/\/[^/]+/, '').split('?')[0];
          if (window.__mutateOne) {
            if (window.__frozenBase[apiKey]) {
              data = JSON.parse(window.__frozenBase[apiKey]);
            }
          } else {
            window.__frozenBase[apiKey] = JSON.stringify(data);
          }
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

async function runScreenCheck(page, s, { width, lang }) {
  const result = await page.evaluate(async ({ sel, focusSel, inputSel, checkSel }) => {
    const viewRoot = document.querySelector('#nerv-view') || document.body;
    const probe = document.querySelector(sel);
    if (!probe) return { ok: false, reason: 'missing probe: ' + sel };

    // 1. <details> open state preservation
    const detailsEl = probe.matches('details')
      ? probe
      : (probe.querySelector('details') || viewRoot.querySelector('details'));
    if (detailsEl) detailsEl.open = true;

    // 2. Checkbox / Radio / Switch selection preservation
    let checkEl = checkSel ? document.querySelector(checkSel) : null;
    if (!checkEl) {
      checkEl = Array.from(viewRoot.querySelectorAll('input[type="checkbox"], input[type="radio"], md-checkbox, md-radio, md-switch'))
        .find(e => !e.disabled);
    }
    let checkTested = false;
    let checkProp = '';
    let checkOrig = null;
    let checkExpected = null;
    let checkDesc = 'none';
    if (checkEl && !checkEl.disabled) {
      // Ensure ancestor <details> is open so control is interactive
      let p = checkEl.parentElement;
      while (p) {
        if (p.tagName === 'DETAILS') p.open = true;
        p = p.parentElement;
      }
      const tag = checkEl.tagName.toLowerCase();
      checkProp = tag === 'md-switch' ? 'selected' : 'checked';
      checkOrig = Boolean(checkEl[checkProp]);
      checkExpected = !checkOrig;
      checkEl[checkProp] = checkExpected;
      checkTested = true;
      checkDesc = `${tag}${checkEl.id ? '#' + checkEl.id : ''}:${checkOrig}->${checkExpected}`;
    }

    // 3. Input / md-outlined-text-field value + Focus preservation
    let inputEl = inputSel ? document.querySelector(inputSel) : null;
    if (!inputEl) {
      inputEl = Array.from(viewRoot.querySelectorAll('md-outlined-text-field, md-filled-text-field, input:not([type="checkbox"]):not([type="radio"]):not([type="hidden"]), textarea'))
        .find(e => !e.disabled && e.offsetParent !== null);
    }
    let origInputVal = '';
    let typedVal = '';
    if (inputEl && !inputEl.disabled) {
      let p = inputEl.parentElement;
      while (p) {
        if (p.tagName === 'DETAILS') p.open = true;
        p = p.parentElement;
      }
      origInputVal = inputEl.value || '';
      typedVal = 'keep-me-1224';
      inputEl.value = typedVal;
      inputEl.focus();
    } else {
      const focusEl = focusSel ? document.querySelector(focusSel) : null;
      if (focusEl && typeof focusEl.focus === 'function') focusEl.focus();
    }
    const activeBefore = document.activeElement;

    // 4. Outer/document scroll preservation
    const scroller = [document.querySelector('.desk'), document.scrollingElement || document.documentElement]
      .find(el => el && el.scrollHeight > el.clientHeight + 40) || document.scrollingElement;
    const isWin = scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body;
    const maxS = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
    const targetS = Math.min(120, maxS);
    if (isWin) window.scrollTo(0, targetS);
    else scroller.scrollTop = targetS;

    // 5. Inner scrollable container (vertical or horizontal overflow inside #nerv-view)
    const innerCandidates = Array.from(viewRoot.querySelectorAll('*')).filter(el => {
      if (el === scroller) return false;
      const st = getComputedStyle(el);
      const canY = (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 4;
      const canX = (st.overflowX === 'auto' || st.overflowX === 'scroll') && el.scrollWidth > el.clientWidth + 4;
      return canY || canX;
    });
    // Prefer vertical inner scroller if available, otherwise horizontal inner scroller
    let innerEl = innerCandidates.find(el => {
      const st = getComputedStyle(el);
      return (st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 4;
    }) || innerCandidates[0] || null;
    let innerAxis = '';
    let innerBefore = 0;
    let innerDesc = 'none';
    if (innerEl) {
      const st = getComputedStyle(innerEl);
      const canY = (st.overflowY === 'auto' || st.overflowY === 'scroll') && innerEl.scrollHeight > innerEl.clientHeight + 4;
      if (canY) {
        innerAxis = 'y';
        innerEl.scrollTop = Math.min(48, Math.max(12, innerEl.scrollHeight - innerEl.clientHeight));
      } else {
        innerAxis = 'x';
        innerEl.scrollLeft = Math.min(64, Math.max(12, innerEl.scrollWidth - innerEl.clientWidth));
      }
      const cls = (innerEl.className || '').toString().trim().split(/\s+/)[0] || '';
      innerDesc = `${innerEl.tagName.toLowerCase()}${cls ? '.' + cls : ''}(${innerAxis})`;
    }

    await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
    const scrollBefore = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);
    if (innerEl) {
      innerBefore = innerAxis === 'y' ? Math.round(innerEl.scrollTop) : Math.round(innerEl.scrollLeft);
    }

    // Trigger unchanged volatile-timestamp refresh
    window.__probeEl = probe;
    window.__refreshTick += 1;
    document.getElementById('refresh')?.onclick?.();
    await new Promise(r => setTimeout(r, 400));

    const cur = document.querySelector(sel);
    const scrollAfter = isWin ? Math.round(window.scrollY) : Math.round(scroller.scrollTop);
    const inputAfter = inputEl ? inputEl.value : '';
    const checkAfter = checkTested ? Boolean(checkEl[checkProp]) : null;
    const innerAfter = innerEl ? (innerAxis === 'y' ? Math.round(innerEl.scrollTop) : Math.round(innerEl.scrollLeft)) : 0;

    const res = {
      ok: true,
      sameNode: Boolean(cur && window.__probeEl === cur && cur.isConnected),
      focusPreserved: !activeBefore || document.activeElement === activeBefore,
      detailsTested: Boolean(detailsEl),
      detailsPreserved: !detailsEl || (detailsEl.isConnected && detailsEl.open === true),
      inputTested: Boolean(inputEl),
      inputPreserved: !inputEl || (inputEl.isConnected && inputAfter === typedVal),
      checkTested,
      checkDesc,
      checkPreserved: !checkTested || (checkEl.isConnected && checkAfter === checkExpected),
      scrollBefore,
      scrollAfter,
      scrollDelta: Math.abs(scrollAfter - scrollBefore),
      innerTested: Boolean(innerEl && innerBefore > 0),
      innerDesc,
      innerBefore,
      innerAfter,
      innerDelta: Math.abs(innerAfter - innerBefore),
      innerConnected: !innerEl || innerEl.isConnected,
    };

    // Clean up test mutations so subsequent route checks start from clean state
    if (inputEl && inputEl.isConnected) inputEl.value = origInputVal;
    if (checkTested && checkEl && checkEl.isConnected) checkEl[checkProp] = checkOrig;
    return res;
  }, { sel: s.selector, focusSel: s.focusSel || '', inputSel: s.inputSel || '', checkSel: s.checkSel || '' });

  assert.equal(result.ok, true, `${s.name} (${width}px/${lang}): ${result.reason || ''}`);
  assert.equal(result.sameNode, true, `${s.name} (${width}px/${lang}): unchanged DOM recreated on volatile refresh`);
  assert.equal(result.focusPreserved, true, `${s.name} (${width}px/${lang}): focus lost on refresh`);
  assert.equal(result.detailsPreserved, true, `${s.name} (${width}px/${lang}): <details> collapsed on refresh`);
  assert.equal(result.inputPreserved, true, `${s.name} (${width}px/${lang}): active input value lost on refresh`);
  assert.equal(result.checkPreserved, true, `${s.name} (${width}px/${lang}): checkbox/switch selection (${result.checkDesc}) lost on refresh`);
  assert.ok(result.scrollDelta <= 2, `${s.name} (${width}px/${lang}): outer scroll jumped by ${result.scrollDelta}px (${result.scrollBefore}->${result.scrollAfter})`);
  assert.equal(result.innerConnected, true, `${s.name} (${width}px/${lang}): inner scroller (${result.innerDesc}) disconnected on refresh`);
  assert.ok(result.innerDelta <= 2, `${s.name} (${width}px/${lang}): inner scroll (${result.innerDesc}) jumped by ${result.innerDelta}px (${result.innerBefore}->${result.innerAfter})`);
  console.log(
    `  [OK] ${width}px/${lang} ${s.name}: dom=same focus=ok input=${result.inputTested ? 'ok' : '-'} check=${result.checkTested ? result.checkDesc : '-'} details=${result.detailsTested ? 'open' : '-'} docScroll=${result.scrollBefore}->${result.scrollAfter} innerScroll=${result.innerTested ? `${result.innerDesc}:${result.innerBefore}->${result.innerAfter}` : '-'}`
  );
  return result;
}

async function verifyViewport(browser, { width, lang, capture }) {
  const page = await open(browser, width);
  try {
    await installRefreshInterceptor(page);
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));

    // 1. Unchanged volatile-timestamp refresh across ALL audited list/top-level screens
    const screens = [
      { name: 'work', route: '/work', selector: '.work-view', focusSel: '.work-tab-link, .work-view a', inputSel: '.work-search-field', checkSel: '#nerv-view md-checkbox' },
      { name: 'routines', route: '/routines', selector: '.work-view', focusSel: '.work-tab-link, .work-view a', inputSel: '.work-search-field' },
      { name: 'work-cases', route: '/work/cases', selector: '[data-panel-key="triage"], [data-panel-key^="card/"]', focusSel: '[data-panel-key="triage"] summary, [data-panel-key^="card/"] a', inputSel: '#archive-case-search, .work-search-field', checkSel: '.issue-triage-cb' },
      { name: 'work-issues', route: '/work/issues', selector: '.work-view', focusSel: '.work-tab-link, .work-view a', inputSel: '.work-search-field' },
      { name: 'agents', route: '/agents', selector: '[data-panel-key^="agent/"]', focusSel: '[data-panel-key^="agent/"] button, [data-panel-key^="agent/"] a', inputSel: '#agents-search-input' },
      { name: 'companions', route: '/companions', selector: '[data-panel-key^="seat/"]', focusSel: '[data-panel-key^="seat/"] button, [data-panel-key^="seat/"] a', inputSel: '#seats-search-input' },
      { name: 'hub', route: '/hub', selector: '.hub-home-folder-card', focusSel: '.hub-home-folder-card button', inputSel: '#hub-wiki-search' },
      { name: 'cost', route: '/cost', selector: '[data-panel-key^="cost-seat/"], .cost-section', focusSel: '.cost-section button, .cost-section summary', inputSel: '#cost-target-search' },
      { name: 'settings', route: '/settings', selector: '[data-panel-key="settings-scheduler"], [data-panel-key="settings-ws-scheduler"]', focusSel: '[data-panel-key="settings-scheduler"] button, [data-panel-key="settings-ws-scheduler"] button', inputSel: '#cfg-sched-sync', checkSel: '#peer-register-send-handoffs, #scanline-toggle' },
    ];

    let checkTestedCount = 0;
    let inputTestedCount = 0;
    let innerScrollTestedCount = 0;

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

      const r = await runScreenCheck(page, s, { width, lang });
      if (r.checkTested) checkTestedCount++;
      if (r.inputTested) inputTestedCount++;
      if (r.innerTested) innerScrollTestedCount++;
    }

    // 2. Detail views: /cases/{id} and /companions/{id} — FULL preservation (DOM, selection, input, focus, <details>, outer + inner scroll)
    await page.evaluate(() => NervConsole.go('/work/cases'));
    await page.waitForSelector('[data-panel-key^="card/"]', { timeout: 15000 });
    const firstCaseId = await page.evaluate(() => {
      const el = document.querySelector('[data-panel-key^="card/"]');
      return el ? el.getAttribute('data-panel-key').slice('card/'.length) : '';
    });
    assert.ok(firstCaseId, `expected at least one case card (${width}px/${lang})`);
    await page.evaluate(cid => NervConsole.go('/cases/' + encodeURIComponent(cid)), firstCaseId);
    await page.waitForSelector('[data-panel-key="overview"]', { timeout: 15000 });
    await page.waitForTimeout(250);
    const caseDetailRes = await runScreenCheck(page, {
      name: `case-detail(${firstCaseId})`,
      selector: '[data-panel-key="overview"]',
      inputSel: '#solve-memo-input, #case-steps-textarea',
      checkSel: '#case-auto-merge-checkbox, #steer-pin-dossier',
    }, { width, lang });
    assert.equal(caseDetailRes.inputTested, true, `case-detail (${width}px/${lang}): expected input preservation test`);
    assert.equal(caseDetailRes.checkTested, true, `case-detail (${width}px/${lang}): expected checkbox/switch preservation test`);
    if (caseDetailRes.checkTested) checkTestedCount++;
    if (caseDetailRes.inputTested) inputTestedCount++;
    if (caseDetailRes.innerTested) innerScrollTestedCount++;

    await page.evaluate(() => NervConsole.go('/companions'));
    await page.waitForSelector('[data-panel-key^="seat/"]', { timeout: 15000 });
    const firstSeatId = await page.evaluate(() => {
      const el = document.querySelector('[data-panel-key^="seat/"]');
      return el ? el.getAttribute('data-panel-key').slice('seat/'.length) : '';
    });
    assert.ok(firstSeatId, `expected at least one companion card (${width}px/${lang})`);
    await page.evaluate(sid => NervConsole.go('/companions/' + encodeURIComponent(sid)), firstSeatId);
    await page.waitForSelector('[data-panel-key^="seat-hub-content/"]', { timeout: 15000 });
    await page.waitForTimeout(250);
    const seatDetailRes = await runScreenCheck(page, {
      name: `companion-detail(${firstSeatId})`,
      selector: '[data-panel-key^="seat-hub-content/"]',
      inputSel: '.seat-custom-model-input, .seat-switch-start-dir, .seat-switch-id',
      focusSel: '[data-panel-key^="seat-hub-content/"] button, [data-panel-key^="seat-hub-content/"] summary',
    }, { width, lang });
    assert.equal(seatDetailRes.inputTested, true, `companion-detail (${width}px/${lang}): expected input preservation test`);
    if (seatDetailRes.checkTested) checkTestedCount++;
    if (seatDetailRes.inputTested) inputTestedCount++;
    if (seatDetailRes.innerTested) innerScrollTestedCount++;

    assert.ok(checkTestedCount >= 3, `[${width}px/${lang}] expected >=3 screens with checkbox/switch selection checks, got ${checkTestedCount}`);
    assert.ok(inputTestedCount >= 9, `[${width}px/${lang}] expected >=9 screens with input+focus checks, got ${inputTestedCount}`);
    if (width <= 390) {
      assert.ok(innerScrollTestedCount >= 2, `[${width}px/${lang}] expected >=2 screens with inner scroll checks on narrow viewport, got ${innerScrollTestedCount}`);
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

    console.log(
      `PASS ALL [${width}px/${lang}] 9 list + 2 detail screens (checks=${checkTestedCount}, inputs=${inputTestedCount}, innerScrolls=${innerScrollTestedCount}, caseDetail=${caseDetailRes.checkDesc}/${caseDetailRes.innerDesc}, seatDetail=input+focus+details) + 4 partial-patch checks`
    );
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
