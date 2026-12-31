'use strict';

// Browser regression test for CASE-NERV-1126:
// Verifies immediate non-blocking progress banner & bg-ops sync for release plan creation
// across delayed responses, auto-merge ON/OFF, included cases ON/OFF, rapid clicks,
// route transitions, failure draft preservation + retry, and lost-response reconciliation.

const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const consoleDir = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:4226';

async function runScenario(browser, viewport) {
  const context = await browser.newContext({ locale: 'ko-KR', viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const pageErrors = [];
  page.on('pageerror', (e) => pageErrors.push(e.message));

  const state = {
    releases: [],
    postCalls: [],
    mode: 'delay_ok', // delay_ok | delay_merge_ok | fail_400 | lost_saved
    pendingPostResolve: null,
  };

  let activeSocket = null;
  await page.routeWebSocket('**/api/stream?*', (ws) => {
    activeSocket = ws;
    ws.onMessage(() => {});
  });

  await page.route('**/*', async (route) => {
    const req = route.request();
    const u = new URL(req.url());
    if (u.origin !== origin) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });

    switch (u.pathname) {
      case '/auth/options':
        return send({});
      case '/api/stream/ticket':
        return send({ ticket: 't-1126' });
      case '/api/menus':
        return send({
          zone: 'secure',
          role: 'admin',
          manager: true,
          workspace: { workspace_id: 'ws-alpha', name: 'Alpha', role: 'admin' },
          workspaces: [{ workspace_id: 'ws-alpha', name: 'Alpha' }],
          can_operate: true,
          menus: ['dashboard', 'inbox', 'cases', 'releases', 'seats', 'hub'].map((id) => ({
            id,
            title: id,
            path: id === 'seats' ? '/companions' : id === 'cases' ? '/work' : '/' + id,
          })),
        });
      case '/api/releases':
        if (req.method() === 'POST') {
          const body = JSON.parse(req.postData() || '{}');
          state.postCalls.push(body);
          if (state.mode === 'fail_400') {
            return send({ error: 'invalid release version format' }, 400);
          }
          if (state.mode === 'lost_saved') {
            // Simulate server saving the release, then connection dropping before HTTP response arrives.
            const created = {
              release: {
                release_id: body.release_id,
                version: body.version,
                title: body.title,
                state: 'planned',
                target_ids: body.target_ids || ['nerv-staging'],
                stage_states: { 'nerv-staging': 'planned' },
              },
              readiness: { milestones_total: 1, milestones_passed: 0 },
            };
            state.releases.push(created);
            await new Promise((r) => setTimeout(r, 250));
            return route.abort('failed');
          }
          await new Promise((resolve) => {
            state.pendingPostResolve = resolve;
          });
          const created = {
            release: {
              release_id: body.release_id,
              version: body.version,
              title: body.title,
              state: 'planned',
              target_ids: body.target_ids || ['nerv-staging'],
              stage_states: { 'nerv-staging': 'planned' },
            },
            readiness: { milestones_total: 1, milestones_passed: 0 },
          };
          state.releases.push(created);
          const resp = { release: created.release };
          if (state.mode === 'delay_merge_ok') {
            resp.auto_merge_result = { attempted: true, summary: 'PR 2건 자동 병합 완료' };
          }
          return send(resp);
        }
        return send({
          zone: 'secure',
          can_operate_workspace_release: true,
          can_plan_workspace_release: true,
          can_manage_workspace_targets: true,
          next_release_id: 'REL-2026.12.29-v0.10.105',
          next_version: 'v0.10.105',
          today: '2026-12-29',
          releases: state.releases,
          projects: [
            {
              project_id: 'nerv-staging',
              name: 'NERV Staging',
              repo_id: 'sayaya1090/nerv',
              environment: 'staging',
              branch: 'main',
              enabled: true,
            },
          ],
          cases: Array.from({ length: 11 }, (_, idx) => ({
            case_id: `CASE-1126-${idx + 1}`,
            title: `Included case ${idx + 1}`,
            status: 'done',
            repo_id: 'sayaya1090/nerv',
          })),
        });
      case '/api/seats':
        return send({ zone: 'secure', seats: [], inquiries: {}, active_runs: [] });
      case '/api/cases':
      case '/api/work':
      case '/api/dashboard':
      case '/api/inbox':
      case '/api/agents':
      case '/api/hub':
      case '/api/settings':
        return send({ zone: 'secure', cases: [], items: [], decisions: [], seats: [], releases: state.releases, projects: [] });
    }
    if (u.pathname.startsWith('/api/')) return send({});
    const file = path.join(consoleDir, u.pathname === '/' ? 'index.html' : u.pathname);
    return route.fulfill({
      path: fs.existsSync(file) && fs.statSync(file).isFile() ? file : path.join(consoleDir, 'index.html'),
    });
  });

  await page.goto(origin + '/releases/new');
  if (await page.locator('#token input').isVisible()) {
    await page.locator('#token input').fill('test-1126');
    await page.locator('#token input').press('Enter');
  }
  await page.locator('#workspace:not([hidden])').waitFor();
  await page.locator('#new-rel-id').waitFor();

  const banner = page.locator('#release-plan-progress-banner');

  // 1. Auto-merge OFF + included cases + delayed response + rapid consecutive clicks + route transition
  state.mode = 'delay_ok';
  state.postCalls = [];
  await page.evaluate(() => {
    const idEl = document.querySelector('#new-rel-id');
    idEl.value = 'REL-OFF-11';
    idEl.dispatchEvent(new Event('input', { bubbles: true }));
    const verEl = document.querySelector('#new-rel-version');
    verEl.value = 'v0.10.105';
    verEl.dispatchEvent(new Event('input', { bubbles: true }));
    const titleEl = document.querySelector('#new-rel-title');
    titleEl.value = 'Auto-merge OFF 11 cases';
    titleEl.dispatchEvent(new Event('input', { bubbles: true }));
    const cb = document.querySelector('#new-rel-auto-merge');
    cb.checked = false;
    cb.removeAttribute('checked');
    cb.dispatchEvent(new Event('change', { bubbles: true }));
    const casesEl = document.querySelector('#new-rel-cases');
    if (casesEl) {
      casesEl.value = 'CASE-1126-1, CASE-1126-2, CASE-1126-3';
      casesEl.dispatchEvent(new Event('input', { bubbles: true }));
    }
  });

  // Rapid consecutive clicks on submit button + duplicate direct planRelease call
  await page.evaluate(() => {
    const btn = document.querySelector('#submit-new-release');
    btn.click();
    btn.click();
    btn.click();
  });

  await banner.waitFor({ state: 'visible' });
  assert.equal(await banner.evaluate((el) => el.classList.contains('is-running')), true);
  assert.equal(await banner.locator('md-linear-progress[indeterminate]').count(), 1, 'indeterminate progress bar must show immediately');
  assert.match(await banner.innerText(), /저장하고 있습니다/);
  assert.equal(await page.locator('#confirm[open]').count(), 0, 'must NOT open blocking confirm modal');
  assert.equal(state.postCalls.length, 1, 'rapid consecutive clicks must send exactly 1 POST /api/releases');

  // Verify duplicate planRelease call while in-flight is deduplicated
  await page.evaluate(() => {
    window.NervConsole.planRelease(JSON.stringify({ release_id: 'REL-OFF-11', version: 'v0.10.105', title: 'Auto-merge OFF 11 cases', auto_merge_prs: false }));
  });
  assert.equal(state.postCalls.length, 1, 'duplicate in-flight planRelease must send 0 extra POSTs');

  // Navigate to /work while still saving -> progress banner stays visible and other work is not blocked
  await page.evaluate(() => window.NervConsole.go('/work'));
  await page.waitForTimeout(150);
  assert.equal(await banner.isVisible(), true, 'progress banner must remain visible across route transitions');

  // Finish delayed POST -> banner transitions to done and created release is recorded
  state.pendingPostResolve();
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-done'));
  assert.equal(await banner.locator('md-linear-progress').count(), 0, 'progress bar must end after completion');
  assert.match(await banner.innerText(), /REL-OFF-11/);

  // Check zero horizontal overflow
  const overflow1 = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
  assert.equal(overflow1, false, `horizontal overflow detected at ${viewport.width}px`);

  // 2. Auto-merge ON + included cases -> phase 1 (indeterminate) -> phase 2 (determinate WS progress) -> separated summary, single bg-op
  state.mode = 'delay_merge_ok';
  state.postCalls = [];
  state.pendingPostResolve = null;
  await page.evaluate(() => {
    window.NervConsole.planRelease(
      JSON.stringify({
        release_id: 'REL-MERGE-1',
        version: 'v0.10.106',
        title: 'Auto-merge ON',
        cases_csv: 'CASE-1126-1, CASE-1126-2',
        auto_merge_prs: true,
      })
    );
  });
  const isMobile = viewport.width <= 720;
  const dialog = page.locator('#release-plan-progress-dialog');
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-running'));
  assert.match(await banner.innerText(), /1\/2 단계/);
  assert.equal(await banner.locator('md-linear-progress[indeterminate]').count(), 1);
  assert.equal(await page.evaluate(() => Array.from(window.__nervBgOps.map.values()).filter((o) => o.targetId === 'REL-MERGE-1').length), 1, 'single unified bg-op (no duplicate entry)');

  if (isMobile) {
    // CASE-NERV-1457: mobile (<= 720px) shows centered progress dialog immediately with focus & aria-live
    await dialog.waitFor({ state: 'visible' });
    assert.match(await dialog.innerText(), /1\/2 단계/);
    assert.equal(await dialog.locator('md-linear-progress[indeterminate]').count(), 1);
    assert.equal(await page.locator('#release-plan-dialog-msg').getAttribute('aria-live'), 'polite');
    await page.waitForFunction(() => Boolean(document.activeElement && document.querySelector('#release-plan-progress-dialog')?.contains(document.activeElement)), { timeout: 3000 });
    for (const [lg, theme, expectedBgBtn] of [['ko', 'dark', '백그라운드로 전환'], ['ko', 'light', '백그라운드로 전환'], ['en', 'dark', 'Run in background'], ['en', 'light', 'Run in background']]) {
      await page.evaluate(({ lg, theme }) => {
        if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
        if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
        else document.documentElement.dataset.theme = theme;
      }, { lg, theme });
      await page.waitForFunction(expected => document.documentElement.lang === expected, lg, { timeout: 5000 });
      await page.evaluate(() => window.__nervBgOps?.update?.('plan_release:REL-MERGE-1', {}));
      await page.waitForTimeout(60);
      assert.equal((await page.locator('#release-plan-dialog-bg-btn').innerText()).trim(), expectedBgBtn);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1), false, `no overflow on mobile ${lg}/${theme}`);
    }
    await page.evaluate(() => {
      if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang('ko');
    });
    await page.waitForFunction(() => document.documentElement.lang === 'ko', { timeout: 5000 });
    await page.evaluate(() => window.__nervBgOps?.update?.('plan_release:REL-MERGE-1', {}));
    await page.waitForTimeout(60);
  } else {
    assert.equal(await dialog.isVisible(), false, 'desktop (> 720px) must keep top banner/popover and hide mobile dialog');
  }

  // Emit merge_release_prs progress -> transitions to determinate phase 2
  if (activeSocket) {
    activeSocket.send(
      JSON.stringify({
        type: 'operation.progress',
        kind: 'merge_release_prs',
        target_id: 'REL-MERGE-1',
        current: 2,
        total: 4,
        label: 'PR #1120',
      })
    );
    await page.waitForFunction(() => {
      const p = document.querySelector('#release-plan-progress-banner md-linear-progress');
      return p && !p.hasAttribute('indeterminate') && Math.abs(Number(p.value) - 0.5) < 0.01;
    });
    assert.match(await banner.innerText(), /2\/2 단계/);
    assert.match(await banner.innerText(), /2\/4/);
    if (isMobile) {
      assert.match(await dialog.innerText(), /2\/2 단계/);
      assert.match(await dialog.innerText(), /2\/4/);
      // Switch to background on mobile -> dialog closes without cancelling the op
      await page.locator('#release-plan-dialog-bg-btn').click();
      await page.waitForFunction(() => document.querySelector('#release-plan-progress-dialog')?.hidden === true);
    }
  }
  state.pendingPostResolve();
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-done'));
  assert.equal(await dialog.isVisible(), false, 'dialog must remain hidden after completion');
  assert.match(await banner.innerText(), /PR 자동 병합: PR 2건 자동 병합 완료/);
  assert.equal(state.postCalls.length, 1);

  // 3. No included cases + auto-merge OFF -> immediate indeterminate progress -> done
  state.mode = 'delay_ok';
  state.postCalls = [];
  state.pendingPostResolve = null;
  await page.evaluate(() => {
    window.NervConsole.planRelease(
      JSON.stringify({
        release_id: 'REL-NOCASE-1',
        version: 'v0.10.107',
        title: 'No cases release',
        cases_csv: '',
        auto_merge_prs: false,
      })
    );
  });
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-running'));
  assert.equal(await banner.locator('md-linear-progress[indeterminate]').count(), 1);
  if (isMobile) {
    await dialog.waitFor({ state: 'visible' });
    // Escape moves running dialog to background without cancelling
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-dialog')?.hidden === true);
  }
  state.pendingPostResolve();
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-done'));
  assert.equal(state.postCalls.length, 1);

  // 4. Failure (400) -> error banner/dialog with cause + draft preserved on edit + retry succeeds
  state.mode = 'fail_400';
  state.postCalls = [];
  await page.evaluate(() => {
    window.NervConsole.planRelease(
      JSON.stringify({
        release_id: 'REL-FAIL-1',
        version: 'v0.10.108',
        title: 'Preserved Draft Title',
        release_branch: 'release/v0.10.108',
        auto_merge_prs: false,
      })
    );
  });
  await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-error'));
  assert.match(await banner.innerText(), /invalid release version format/);
  if (isMobile) {
    await dialog.waitFor({ state: 'visible' });
    assert.match(await dialog.innerText(), /invalid release version format/);
    // Retry directly from mobile error dialog -> succeeds & auto-closes dialog
    state.mode = 'delay_ok';
    state.pendingPostResolve = null;
    await page.locator('#release-plan-dialog-retry-btn').click();
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-dialog')?.classList.contains('is-running'));
    assert.equal(state.postCalls.length, 2);
    state.pendingPostResolve();
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-done'));
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-dialog')?.hidden === true);
  } else {
    await page.locator('#release-plan-edit-draft-btn').click();
    await page.locator('#new-rel-id').waitFor();
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-id')?.value), 'REL-FAIL-1');
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-title')?.value), 'Preserved Draft Title');
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-auto-merge')?.checked), false);

    // Click retry -> succeeds with 1 retry POST
    state.mode = 'delay_ok';
    state.pendingPostResolve = null;
    await page.locator('#release-plan-retry-btn').click();
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-running'));
    assert.equal(state.postCalls.length, 2);
    state.pendingPostResolve();
    await page.waitForFunction(() => document.querySelector('#release-plan-progress-banner')?.classList.contains('is-done'));
  }

  // 5. Lost/aborted response -> re-query by release_id finds saved plan and marks recovered without duplicate POST
  state.mode = 'lost_saved';
  state.postCalls = [];
  await page.evaluate(() => {
    window.NervConsole.planRelease(
      JSON.stringify({
        release_id: 'REL-LOST-1',
        version: 'v0.10.109',
        title: 'Lost response release',
        auto_merge_prs: false,
      })
    );
  });
  await page.waitForFunction(() => {
    const b = document.querySelector('#release-plan-progress-banner');
    return b && b.classList.contains('is-done') && b.innerText.includes('REL-LOST-1');
  });
  assert.match(await banner.innerText(), /정상 저장된 것을 확인/);
  assert.equal(state.postCalls.length, 1, 'lost response reconciliation must not create duplicate POST');

  assert.deepEqual(pageErrors, [], `unexpected pageerrors at ${viewport.width}px: ${pageErrors.join('; ')}`);
  console.log(`PASS release-plan-progress (${viewport.width}x${viewport.height})`);
  await context.close();
}

async function run() {
  const browser = await chromium.launch();
  try {
    await runScenario(browser, { width: 1440, height: 900 });
    await runScenario(browser, { width: 390, height: 844 });
  } finally {
    await browser.close();
  }
}

run().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
