'use strict';

// CASE-NERV-1399: Desktop (1440x900) & Mobile (390x844) browser E2E regression for:
// 1. Smooth section height interpolation (.dash-box, [data-shell-region], <details>)
// 2. Continuous interrupt handling & <4px micro-jitter skip
// 3. Immediate inline style cleanup (height/overflow/transition cleared after transition)
// 4. Keyed item enter fade-in, leave fade-out -> DOM removal, unchanged live-refresh no-flicker, mid-leave restore
// 5. prefers-reduced-motion: reduce immediate (0ms) transitions
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19399';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const AGENTS_I18N_DIR = path.resolve(__dirname, '../agents-ui/src/main/i18n');

function loadMergedI18n(lang) {
  const base = JSON.parse(fs.readFileSync(path.join(I18N_DIR, `language.${lang}.json`), 'utf8'));
  const agents = JSON.parse(fs.readFileSync(path.join(AGENTS_I18N_DIR, `language.${lang}.json`), 'utf8'));
  return { ...base, ...agents };
}

async function openDashboard(browser, { width, height, reducedMotion = 'no-preference' }) {
  const context = await browser.newContext({
    locale: 'ko-KR',
    viewport: { width, height },
    hasTouch: width <= 720,
    reducedMotion
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);

  await page.addInitScript(() => {
    localStorage.setItem('nerv.theme', 'dark');
    localStorage.setItem('nerv.lang', 'ko');
  });

  await page.routeWebSocket('**/api/stream?*', (ws) => {
    ws.onMessage(() => {
      ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} }));
    });
  });

  await page.route('**/*', async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });

    if (u.pathname === '/auth/options') return send({});
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1399' });
    if (u.pathname === '/api/menus') {
      return send({
        zone: 'secure', role: 'admin', manager: true, can_operate: true,
        workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: '대시보드' },
          { id: 'inbox', path: '/inbox', title: '수신함' },
          { id: 'work', path: '/work', title: '업무' },
          { id: 'releases', path: '/releases', title: '릴리즈' }
        ]
      });
    }
    if (u.pathname === '/api/inbox') return send({ zone: 'secure', workspace_id: 'ws-nerv', items: [] });
    if (u.pathname === '/api/cases') return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: [], seats: {} });
    if (u.pathname === '/api/routines/runs') return send({ zone: 'secure', workspace_id: 'ws-nerv', routines: [], runs: [], seats: [] });
    if (u.pathname === '/api/releases') return send({ zone: 'secure', workspace_id: 'ws-nerv', releases: [] });
    if (u.pathname === '/api/agents') return send({ zone: 'secure', workspace_id: 'ws-nerv', agents: [], active_runs: [], companion_workloads: [] });
    if (u.pathname === '/api/seats') return send({ seats: [], active_runs: [] });
    if (u.pathname.startsWith('/api/')) return send({});
    if (u.pathname === '/i18n/language.ko.json') return send(loadMergedI18n('ko'));
    if (u.pathname === '/i18n/language.en.json') return send(loadMergedI18n('en'));
    if (u.pathname === '/shell/shell.nocache.js') {
      const built = path.join(WEB_ROOT, u.pathname);
      if (fs.existsSync(built) && fs.statSync(built).isFile()) return route.fulfill({ path: built });
      return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.start();' });
    }
    const filePath = path.join(WEB_ROOT, u.pathname);
    if (u.pathname !== '/' && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      return route.fulfill({ path: filePath });
    }
    if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
      return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
    }
    return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
  });

  await page.goto(`${ORIGIN}/dashboard`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled && window.NervSectionMotion);
  }, { timeout: 8000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
    const form = document.getElementById('login-form');
    if (form) form.requestSubmit();
  });
  await page.waitForSelector('.dash-box', { timeout: 12000 });
  await page.waitForTimeout(200);
  return { context, page };
}

async function runSuite(browser, { width, height, tag }) {
  const { context, page } = await openDashboard(browser, { width, height, reducedMotion: 'no-preference' });
  try {
    // 1. Height interpolation + continuous interrupt + cleanup + micro-jitter skip + <details> + item enter/leave
    const result = await page.evaluate(async () => {
      const M = window.NervSectionMotion;
      const host = document.createElement('section');
      host.className = 'dash-box';
      host.style.margin = '12px';
      const list = document.createElement('div');
      list.className = 'dash-actions-list';
      host.append(list);

      const makeItem = (id, text) => {
        const el = document.createElement('article');
        el.className = 'dash-row';
        el.setAttribute('data-motion-key', id);
        el.style.padding = '12px';
        el.textContent = text;
        return el;
      };
      list.append(makeItem('k1', '항목 1'));
      document.getElementById('nerv-view').prepend(host);

      // A. Micro-jitter (<4px) skipped
      const h0 = host.getBoundingClientRect().height;
      const skippedMicro = M.animateHeight(host, h0, h0 + 2);

      // B. Expand height smoothly + mid-flight interrupt
      const startedExpand = M.animateHeightChange(host, () => {
        list.append(makeItem('k2', '항목 2'), makeItem('k3', '항목 3'));
      });
      const duringExpand = {
        hasClass: host.classList.contains('nerv-height-animating'),
        overflow: host.style.overflow,
        hasTransition: host.style.transition.includes('height')
      };

      // Interrupt mid-flight (~80ms) with another expansion
      await new Promise(r => setTimeout(r, 80));
      const startedInterrupt = M.animateHeightChange(host, () => {
        list.append(makeItem('k4', '항목 4'));
      });
      await new Promise(r => setTimeout(r, 380));
      const afterCleanup = {
        hasClass: host.classList.contains('nerv-height-animating'),
        inlineHeight: host.style.height,
        inlineOverflow: host.style.overflow,
        inlineTransition: host.style.transition
      };

      // C. Item enter fade-in & leave fade-out -> DOM removal
      const newItem = makeItem('k5', '신규 추가 항목 5');
      list.append(newItem);
      const entered = M.animateItemEnter(newItem);
      const hasEnterClass = newItem.classList.contains('nerv-item-entering');

      const leaveTarget = list.querySelector('[data-motion-key="k2"]');
      const leftStarted = M.animateItemLeave(leaveTarget, { key: 'test::k2' });
      const duringLeave = {
        hasLeaveClass: leaveTarget.classList.contains('nerv-item-leaving'),
        stillConnected: leaveTarget.isConnected
      };
      await new Promise(r => setTimeout(r, 300));
      const removedAfterLeave = !leaveTarget.isConnected;

      // D. Mid-leave re-appearance cancels leave immediately
      const leaveRestore = list.querySelector('[data-motion-key="k3"]');
      M.animateItemLeave(leaveRestore, { key: 'test::k3' });
      const cancelledMidLeave = M.cancelItemLeave('test::k3');

      // E. <details> open & close smooth height animation + cleanup
      const det = document.createElement('details');
      det.style.margin = '12px';
      const sum = document.createElement('summary');
      sum.textContent = '세부 정보 토글';
      const body = document.createElement('div');
      body.style.height = '120px';
      body.textContent = '펼쳐진 상세 내용';
      det.append(sum, body);
      document.getElementById('nerv-view').prepend(det);

      sum.click();
      await new Promise(r => setTimeout(r, 350));
      const detailsOpenedClean = det.open && det.style.height === '' && det.style.overflow === '';
      sum.click();
      await new Promise(r => setTimeout(r, 350));
      const detailsClosedClean = !det.open && det.style.height === '' && det.style.overflow === '';

      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        skippedMicro,
        startedExpand,
        duringExpand,
        startedInterrupt,
        afterCleanup,
        entered,
        hasEnterClass,
        leftStarted,
        duringLeave,
        removedAfterLeave,
        cancelledMidLeave,
        detailsOpenedClean,
        detailsClosedClean
      };
    });

    assert.equal(result.overflowX, false, `[${tag}] must not overflow horizontally`);
    assert.equal(result.skippedMicro, false, `[${tag}] <4px height delta must skip animation`);
    assert.equal(result.startedExpand, true, `[${tag}] section height expansion must start`);
    assert.equal(result.duringExpand.hasClass, true);
    assert.equal(result.duringExpand.overflow, 'hidden');
    assert.equal(result.duringExpand.hasTransition, true);
    assert.equal(result.startedInterrupt, true, `[${tag}] mid-flight interrupt must re-interpolate smoothly`);
    assert.equal(result.afterCleanup.hasClass, false, `[${tag}] .nerv-height-animating must be cleared after transition`);
    assert.equal(result.afterCleanup.inlineHeight, '', `[${tag}] inline height must be cleared after transition`);
    assert.equal(result.afterCleanup.inlineOverflow, '', `[${tag}] inline overflow must be cleared after transition`);
    assert.equal(result.afterCleanup.inlineTransition, '', `[${tag}] inline transition must be cleared after transition`);
    assert.equal(result.entered, true);
    assert.equal(result.hasEnterClass, true, `[${tag}] newly added item must receive .nerv-item-entering`);
    assert.equal(result.leftStarted, true);
    assert.equal(result.duringLeave.hasLeaveClass, true, `[${tag}] leaving item must receive .nerv-item-leaving`);
    assert.equal(result.duringLeave.stillConnected, true, `[${tag}] leaving item must animate before DOM removal`);
    assert.equal(result.removedAfterLeave, true, `[${tag}] leaving item must be removed after fade-out completes`);
    assert.equal(result.cancelledMidLeave, true, `[${tag}] mid-leave cancel must succeed`);
    assert.equal(result.detailsOpenedClean, true, `[${tag}] <details> open must finish with clean inline styles`);
    assert.equal(result.detailsClosedClean, true, `[${tag}] <details> close must finish with clean inline styles`);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1399-after-${tag}.png`) });
    }
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runSuite(browser, { width: 1440, height: 900, tag: 'desktop-1440' });
    await runSuite(browser, { width: 390, height: 844, tag: 'mobile-390' });

    // Reduced-motion check: both height and item enter/leave must resolve immediately (0ms)
    const rm = await openDashboard(browser, { width: 1440, height: 900, reducedMotion: 'reduce' });
    try {
      const rmRes = await rm.page.evaluate(() => {
        const M = window.NervSectionMotion;
        const box = document.querySelector('.dash-box');
        const startedH = M.animateHeight(box, 100, 260);
        const row = document.createElement('div');
        row.className = 'dash-row';
        box.append(row);
        const startedEnter = M.animateItemEnter(row);
        const startedLeave = M.animateItemLeave(row);
        return {
          startedH,
          startedEnter,
          startedLeave,
          removedImmediately: !row.isConnected,
          inlineHeight: box.style.height,
          inlineOverflow: box.style.overflow
        };
      });
      assert.equal(rmRes.startedH, false, 'reduced-motion must disable height transition');
      assert.equal(rmRes.startedEnter, false, 'reduced-motion must disable item enter fade');
      assert.equal(rmRes.startedLeave, false, 'reduced-motion must disable item leave fade');
      assert.equal(rmRes.removedImmediately, true, 'reduced-motion must remove item immediately');
      assert.equal(rmRes.inlineHeight, '');
      assert.equal(rmRes.inlineOverflow, '');
    } finally {
      await rm.context.close();
    }

    console.log('CASE-NERV-1399 browser E2E PASSED (desktop 1440 + mobile 390 + continuous interrupt + cleanup + details + enter/leave + reduced-motion)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
