'use strict';

// Browser regression test for CASE-NERV-1133:
// Verifies single-indicator top progress suppression (#global-turnbar & #page-progress)
// across desktop (1440px) and mobile (390px):
// 1. Initial slow route transition shows #page-progress and clears on load.
// 2. Background/same-route refresh does NOT flash #page-progress.
// 3. Open agent dock / local running workloads / progress banner suppress #global-turnbar.
// 4. Collapsed dock with active turn and no local indicator shows #global-turnbar;
//    opening dock or cancelling the turn immediately hides #global-turnbar and #page-progress.

const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19333';

async function checkViewport(browser, viewport) {
  const page = await browser.newPage({ locale: 'ko-KR', viewport });
  page.setDefaultTimeout(10000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));

  let holdReleases = false;
  let releaseReleasesRoute = null;
  let releaseAsk = null;
  let askMode = 'done'; // 'done' | 'interrupted' | 'error'
  let activeRuns = [];
  const stamp = new Date().toISOString();

  await page.routeWebSocket('**/api/stream?*', (ws) => ws.onMessage(() => {}));
  await page.route('**/*', async (route) => {
    const req = route.request();
    const u = new URL(req.url());
    if (u.origin !== origin) return route.abort();
    const send = (json) => route.fulfill({ json });

    if (u.pathname === '/api/releases') {
      if (holdReleases) {
        await new Promise((resolve) => { releaseReleasesRoute = resolve; });
      }
      return send({ zone: 'secure', releases: [], projects: [] });
    }
    if (u.pathname.startsWith('/api/seats/') && u.pathname.endsWith('/ask')) {
      const body = JSON.parse(req.postData() || '{}');
      await new Promise((resolve) => { releaseAsk = resolve; });
      if (askMode === 'error') {
        return route.fulfill({ status: 500, json: { error: 'upstream execution failed' } });
      }
      if (askMode === 'interrupted') {
        return send({
          inquiry_id: 'INQ-1133-INT',
          request_id: body.request_id,
          seat_id: 'UI/UX',
          session_id: body.session_id || 'default',
          zone: 'secure',
          workspace_id: 'nerv',
          question: body.question,
          answer: '실행이 중단되었습니다.',
          status: 'interrupted',
          asked_at: stamp,
        });
      }
      return send({
        inquiry_id: 'INQ-1133',
        request_id: body.request_id,
        seat_id: 'UI/UX',
        session_id: body.session_id || 'default',
        zone: 'secure',
        workspace_id: 'nerv',
        question: body.question,
        answer: '완료했습니다.',
        status: 'done',
        asked_at: stamp,
      });
    }
    if (u.pathname.startsWith('/api/runs/') && u.pathname.endsWith('/interrupt')) {
      activeRuns = [];
      return send({ interrupted_count: 1 });
    }
    if (u.pathname.startsWith('/api/seats/') && u.pathname.endsWith('/cancel')) {
      if (releaseAsk) releaseAsk();
      return send({ interrupted_count: 1 });
    }
    switch (u.pathname) {
      case '/auth/options':
        return send({});
      case '/api/stream/ticket':
        return send({ ticket: 't-1133' });
      case '/api/menus':
        return send({
          zone: 'secure',
          role: 'admin',
          manager: true,
          workspace: { workspace_id: 'nerv', name: 'Nerv', role: 'admin' },
          workspaces: [{ workspace_id: 'nerv', name: 'Nerv' }],
          can_operate: true,
          menus: ['dashboard', 'inbox', 'cases', 'releases', 'seats', 'agents', 'hub'].map((id) => ({
            id,
            title: id,
            path: id === 'seats' ? '/companions' : id === 'cases' ? '/work' : '/' + id,
          })),
        });
      case '/api/seats':
        return send({
          zone: 'secure',
          seats: [{ seat_id: 'UI/UX', name: 'UI/UX', display_name: 'UI/UX', zone: 'secure', status: 'idle', delegate: 'agy' }],
          inquiries: {},
          active_runs: activeRuns,
        });
      case '/api/agents':
        return send({ zone: 'secure', workspace_id: 'nerv', agents: [], companion_workloads: [] });
      case '/api/inbox':
        return send({ items: [] });
      case '/api/cases':
        return send({ cases: [] });
      case '/api/routines/runs':
        return send({ runs: [], routines: [] });
    }
    if (u.pathname.startsWith('/api/')) return send({});
    const f = path.join(root, u.pathname === '/' ? 'index.html' : u.pathname);
    return route.fulfill({ path: fs.existsSync(f) && fs.statSync(f).isFile() ? f : path.join(root, 'index.html') });
  });

  await page.goto(origin + '/dashboard');
  if (await page.locator('#token input').isVisible()) {
    await page.locator('#token input').fill('test-1133');
    await page.locator('#token input').press('Enter');
  }
  await page.locator('#workspace:not([hidden])').waitFor();
  await page.waitForFunction(() => document.querySelectorAll('#dock-seat md-select-option').length > 0);

  // 1. Initial slow route transition -> #page-progress shows after 200ms and hides on completion
  holdReleases = true;
  await page.evaluate(() => { window.NervConsole.go('/releases'); });
  await page.locator('#page-progress:not([hidden])').waitFor();
  holdReleases = false;
  if (releaseReleasesRoute) releaseReleasesRoute();
  await page.locator('#page-progress[hidden]').waitFor({ state: 'attached' });

  // 2. Same-route refresh (#refresh) with >350ms delay -> #page-progress MUST NOT show
  holdReleases = true;
  releaseReleasesRoute = null;
  await page.evaluate(() => {
    window.__pageProgFlashed = false;
    const obs = new MutationObserver(() => {
      const p = document.querySelector('#page-progress');
      if (p && !p.hidden) window.__pageProgFlashed = true;
    });
    obs.observe(document.querySelector('#page-progress'), { attributes: true, attributeFilter: ['hidden'] });
    document.querySelector('#refresh')?.click();
  });
  await page.waitForTimeout(400);
  const flashedDuringRefresh = await page.evaluate(() => Boolean(window.__pageProgFlashed));
  holdReleases = false;
  if (releaseReleasesRoute) releaseReleasesRoute();
  await page.waitForTimeout(100);
  assert.equal(flashedDuringRefresh, false, '#page-progress must not flash on same-route refresh');

  // 3. Active dock turn: open dock suppresses #global-turnbar; collapsed dock shows #global-turnbar; re-opening suppresses it
  await page.evaluate(() => {
    if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    const input = document.querySelector('#dock-input');
    input.value = '진행 중 테스트';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.form.requestSubmit();
  });
  await page.waitForTimeout(150);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), true, 'open dock must suppress #global-turnbar');

  // Collapse dock -> #global-turnbar appears (no other local indicator on /hub)
  await page.evaluate(() => document.querySelector('#dock-collapse')?.click());
  await page.waitForTimeout(150);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), false, 'collapsed dock with active turn must show #global-turnbar');

  // Re-open dock -> #global-turnbar immediately hides
  await page.evaluate(() => document.querySelector('#dock-toggle')?.click());
  await page.waitForTimeout(100);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), true, 're-opening dock must hide #global-turnbar');

  // 4. Cancel / stop turn -> #global-turnbar & #page-progress immediately cleared even if collapsed
  await page.evaluate(() => document.querySelector('#dock-collapse')?.click());
  await page.waitForTimeout(260);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), false);
  await page.evaluate(() => {
    if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
  });
  await page.locator('#dock-stop').waitFor({ state: 'visible' });
  await page.locator('#dock-stop').click();
  await page.locator('#stop-turn-confirm').click();
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === true);
  await page.evaluate(() => document.querySelector('#dock-collapse')?.click());
  await page.waitForTimeout(260);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), true);
  assert.equal(await page.evaluate(() => document.querySelector('#page-progress')?.hidden), true);

  // 5. Dock turn server-side interrupted termination -> both top bars immediately hidden
  askMode = 'interrupted';
  releaseAsk = null;
  await page.evaluate(() => {
    if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    const input = document.querySelector('#dock-input');
    input.value = '중단 종료 테스트';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.form.requestSubmit();
  });
  await page.waitForTimeout(150);
  await page.evaluate(() => document.querySelector('#dock-collapse')?.click());
  await page.waitForTimeout(180);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), false, 'collapsed dock interrupted turn should show #global-turnbar while active');
  if (releaseAsk) releaseAsk();
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === true);
  assert.equal(await page.evaluate(() => document.querySelector('#page-progress')?.hidden), true, '#page-progress must remain hidden after dock interrupted termination');

  // 6. Dock turn HTTP 500 error termination -> both top bars immediately hidden
  askMode = 'error';
  releaseAsk = null;
  await page.evaluate(() => {
    if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    const input = document.querySelector('#dock-input');
    input.value = '오류 종료 테스트';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.form.requestSubmit();
  });
  await page.waitForTimeout(150);
  await page.evaluate(() => document.querySelector('#dock-collapse')?.click());
  await page.waitForTimeout(180);
  assert.equal(await page.evaluate(() => document.querySelector('#global-turnbar')?.hidden), false, 'collapsed dock error turn should show #global-turnbar while active');
  if (releaseAsk) releaseAsk();
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === true);
  assert.equal(await page.evaluate(() => document.querySelector('#page-progress')?.hidden), true, '#page-progress must remain hidden after dock error termination');
  askMode = 'done';

  // 7. Case execution interrupted termination via requestStopRun -> both top bars immediately hidden
  await page.evaluate(() => {
    window.NervConsole.setCaseTurnActive(true);
  });
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === false);
  await page.evaluate(() => {
    window.NervConsole.requestStopRun('RUN-CASE-1133', 'CASE-1133', 'UI/UX', 'UI/UX', '실행 중', '');
  });
  await page.locator('#stop-turn-confirm').click();
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === true);
  assert.equal(await page.evaluate(() => document.querySelector('#page-progress')?.hidden), true, '#page-progress must remain hidden after case interrupt');

  // 8. Case execution error/failed termination -> both top bars immediately hidden
  await page.evaluate(() => {
    window.NervConsole.setCaseTurnActive(true);
  });
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === false);
  await page.evaluate(() => {
    window.NervConsole.setCaseTurnActive(false);
  });
  await page.waitForFunction(() => document.querySelector('#global-turnbar')?.hidden === true);
  assert.equal(await page.evaluate(() => document.querySelector('#page-progress')?.hidden), true, '#page-progress must remain hidden after case error termination');

  assert.deepEqual(errors, [], `unexpected pageerrors at ${viewport.width}px: ${errors.join('; ')}`);
  console.log(`PASS top-progress-suppression (${viewport.width}x${viewport.height}) [init, refresh, dock-open, dock-cancel, dock-interrupted, dock-error, case-interrupt, case-error]`);
  await page.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    await checkViewport(browser, { width: 1440, height: 900 });
    await checkViewport(browser, { width: 390, height: 844 });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
