'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const consoleRoot = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19015';
const shotsDir = process.env.COMPANION_ORDER_SHOTS_DIR || '';

function makeSeatsPayload() {
  return {
    zone: 'secure',
    workspace_id: 'nerv',
    can_manage_workspace_seats: true,
    can_operate_workspace_seats: true,
    seats: [
      { seat_id: 'alpha', display_name: 'Alpha', name: 'Alpha', zone: 'secure', delegate: 'codex', model: 'gpt-5', responsibility: 'Backend API' },
      { seat_id: 'beta', display_name: '조직 분석', name: 'Beta', zone: 'secure', delegate: 'claude', model: 'sonnet', responsibility: 'Frontend UI' },
      { seat_id: 'gamma', display_name: 'Gamma', name: 'Gamma', zone: 'secure', delegate: 'agy', model: 'gemini', responsibility: 'Release QA' },
    ],
    dossiers: {},
    seat_runtime_states: {
      alpha: { state: 'idle' },
      beta: { state: 'running' },
      gamma: { state: 'idle' },
    },
    inquiries: [],
    active_runs: [],
  };
}

function makeDashboardPayload() {
  return {
    zone: 'secure',
    workspace_id: 'nerv',
    at: Date.now(),
    agents: [],
    companion_workloads: [
      { seat_id: 'alpha', display_name: 'Alpha', delegate: 'codex', model: 'gpt-5', status: 'idle', current_work: [], recent_work: [], upcoming_work: [] },
      { seat_id: 'beta', display_name: '조직 분석', delegate: 'claude', model: 'sonnet', status: 'running', current_work: [], recent_work: [], upcoming_work: [] },
      { seat_id: 'gamma', display_name: 'Gamma', delegate: 'agy', model: 'gemini', status: 'idle', current_work: [], recent_work: [], upcoming_work: [] },
    ],
    cases: [{case_id:'CASE-1437', state:'coordinating', zone:'secure', assigned_seat:'beta', goal:'Review'}],
    releases: [],
    runs: [],
    routines: [],
    decisions: [],
  };
}

function makeCasesPayload() {
  return {
    zone: 'secure',
    workspace_id: 'nerv',
    can_create_case: true,
    can_create_workspace_case: true,
    deployment_tier: 'hybrid-zones',
    seats: makeSeatsPayload().seats,
    cases: makeDashboardPayload().cases,
    issues: [],
    active_releases: [],
    workspace_projects: [],
  };
}

async function run() {
  const browser = await chromium.launch();
  try {
    let serverOrder = { seat_ids: [], revision: 'r0', initialized: false };
    let orderBehavior = 'normal'; // normal | conflict | browser_only | save_error
    let putCount = 0;

    const createPage = async ({ width = 1440, height = 900, seedLegacy = false, lang = 'ko' } = {}) => {
      const page = await browser.newPage({ viewport: { width, height }, locale: lang === 'en' ? 'en-US' : 'ko-KR', reducedMotion: 'reduce' });
      page.setDefaultTimeout(12000);
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));
      await page.addInitScript(({ langCode, legacy }) => {
        localStorage.setItem('nerv.lang', langCode);
        localStorage.setItem('nerv.zone', 'secure');
        if (legacy) {
          localStorage.setItem('nerv.companion_order.secure.nerv', JSON.stringify(['gamma', 'ghost-seat', 'alpha']));
        }
      }, { langCode: lang, legacy: seedLegacy });

      await page.route('**/*', async route => {
        const req = route.request();
        const url = new URL(req.url());
        if (url.origin !== origin) return route.abort();
        const p = url.pathname;
        if (p.startsWith('/api/')) {
          if (p === '/api/auth/options') {
            return route.fulfill({ contentType: 'application/json', body: JSON.stringify({ setup_required: false, local_auth: true }) });
          }
          if (p === '/api/menus') {
            return route.fulfill({
              contentType: 'application/json',
              body: JSON.stringify({
                zone: 'secure',
                manager: true,
                can_operate: true,
                can_switch_zone: true,
                workspace_id: 'nerv',
                workspaces: [{ workspace_id: 'nerv', name: 'NERV' }],
                menus: [
                  { id: 'dashboard', title: '대시보드', path: '/dashboard' },
                  { id: 'cases', title: '업무', path: '/work' },
                  { id: 'agents', title: '런타임', path: '/agents' },
                  { id: 'seats', title: '컴패니언', path: '/companions' },
                ],
              }),
            });
          }
          if (p === '/api/me/companion-order') {
            if (orderBehavior === 'browser_only') {
              return route.fulfill({ status: 403, contentType: 'application/json', body: JSON.stringify({ error: 'shared auth', code: 'personal_scope_unavailable' }) });
            }
            if (req.method() === 'PUT') {
              putCount++;
              const body = JSON.parse(req.postData() || '{}');
              if (orderBehavior === 'conflict') {
                orderBehavior = 'normal';
                serverOrder = { seat_ids: ['beta', 'gamma', 'alpha'], revision: 'r-conflict', initialized: true };
                return route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'stale revision' }) });
              }
              if (orderBehavior === 'save_error') {
                return route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: 'internal error' }) });
              }
              serverOrder = {
                seat_ids: Array.isArray(body.seat_ids) ? body.seat_ids : [],
                revision: 'r' + putCount,
                initialized: true,
              };
              return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(serverOrder) });
            }
            return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(serverOrder) });
          }
          if (p === '/api/seats') {
            return route.fulfill({ contentType: 'application/json', body: JSON.stringify(makeSeatsPayload()) });
          }
          if (p === '/api/dashboard' || p === '/api/agents' || p === '/api/releases' || p === '/api/routines/runs') {
            return route.fulfill({ contentType: 'application/json', body: JSON.stringify(makeDashboardPayload()) });
          }
          if (p === '/api/cases') {
            return route.fulfill({ contentType: 'application/json', body: JSON.stringify(makeCasesPayload()) });
          }
          if (p === '/api/work/history') {
            return route.fulfill({ contentType: 'application/json', body: JSON.stringify({ items: [], routines: [], seat_names: {} }) });
          }
          if (p === '/api/events' || p === '/api/stream') {
            return route.fulfill({ status: 200, contentType: 'text/event-stream', body: '' });
          }
          return route.fulfill({ contentType: 'application/json', body: JSON.stringify({}) });
        }
        const file = path.join(consoleRoot, p === '/' ? 'index.html' : p);
        if (fs.existsSync(file) && fs.statSync(file).isFile()) return route.fulfill({ path: file });
        return route.fulfill({ path: path.join(consoleRoot, 'index.html') });
      });

      const loginTo = async (targetPath) => {
        await page.goto(origin + targetPath);
        const tokenInput = page.locator('#token input');
        if (await tokenInput.isVisible({ timeout: 1500 }).catch(() => false)) {
          await tokenInput.fill('nerv_sec_e2e_1205_token');
          await tokenInput.press('Enter');
          await page.locator('#login').waitFor({ state: 'hidden', timeout: 8000 });
        }
      };

      return { page, pageErrors, loginTo };
    };

    // 1. Legacy opt-in import + /companions order editing + focus preservation + cross-surface sync
    {
      const { page, pageErrors, loginTo } = await createPage({ width: 1440, height: 900, seedLegacy: true });
      await loginTo('/companions');
      await page.locator('[data-seat-card="alpha"]').waitFor();
      await page.locator('#seats-order-banner[data-order-banner-mode="legacy_import"]').waitFor();
      assert.equal(putCount, 0, 'legacy order must not auto-upload');

      // User confirms legacy import -> ghost-seat filtered out -> ['gamma', 'alpha'] saved
      await page.locator('#seats-order-banner .companion-order-import-btn').click();
      await page.waitForFunction(() => {
        const cards = Array.from(document.querySelectorAll('[data-seat-card]')).map(el => el.getAttribute('data-seat-card'));
        return cards[0] === 'gamma' && cards[1] === 'alpha' && cards[2] === 'beta';
      });
      assert.equal(await page.evaluate(() => localStorage.getItem('nerv.companion_order.secure.nerv')), null, 'legacy localStorage cleared after save');

      // Enter order edit mode & move 'beta' up using KEYBOARD (focus + Enter) and verify focus preservation!
      await page.locator('#seats-order-edit-btn').click();
      const betaUp = page.locator('[data-seat-card="beta"] .seat-order-btn[data-order-action="up"]');
      assert.match(await betaUp.getAttribute('aria-label'), /조직 분석/);
      assert.match(await page.locator('[data-seat-card="beta"]').textContent(), /조직 분석/);
      await betaUp.focus();
      await page.keyboard.press('Enter');
      await page.waitForFunction(() => {
        const cards = Array.from(document.querySelectorAll('[data-seat-card]')).map(el => el.getAttribute('data-seat-card'));
        return cards[0] === 'gamma' && cards[1] === 'beta' && cards[2] === 'alpha';
      });
      await page.waitForFunction(() => Boolean(document.activeElement && document.activeElement.closest('[data-seat-card="beta"]')), { timeout: 3000 });
      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'companion-order-companions-edit-1440-ko.png') });

      // Verify #dock-seat immediately uses the same order ['gamma', 'beta', 'alpha']
      const dockOpts = await page.locator('#dock-seat md-select-option').evaluateAll(els => els.map(e => e.getAttribute('value')));
      assert.deepEqual(dockOpts, ['gamma', 'beta', 'alpha'], '#dock-seat must match unified companion order');

      // Verify /dashboard uses the same order
      await loginTo('/dashboard');
      await page.locator('#companion-workloads-panel tr[data-seat-workload]').first().waitFor();
      assert.match(await page.locator('[data-seat-workload="beta"] .workload-seat-name').textContent(), /조직 분석/);
      const dashRows = await page.locator('#companion-workloads-panel tr[data-seat-workload]').evaluateAll(els => els.map(e => e.getAttribute('data-seat-workload')));
      assert.deepEqual(dashRows, ['gamma', 'beta', 'alpha'], '/dashboard must match unified companion order');

      // Verify /agents runtime workload matrix uses the same order
      await loginTo('/agents');
      await page.locator('#companion-workloads-panel tr[data-seat-workload]').first().waitFor();
      const agentRows = await page.locator('#companion-workloads-panel tr[data-seat-workload]').evaluateAll(els => els.map(e => e.getAttribute('data-seat-workload')));
      assert.deepEqual(agentRows, ['gamma', 'beta', 'alpha'], '/agents must match unified companion order');

      // Verify /work/cases assignee selector uses the same order & preserves selected value across refresh
      await page.evaluate(() => NervConsole.go('/work/cases'));
      await page.locator('#new-case-seat').waitFor({ state: 'attached' });
      await page.evaluate(() => { const d = document.querySelector('details.new-case-panel'); if (d) d.open = true; });
      await page.locator('#new-case-seat').waitFor({ state: 'visible' });
      assert.match(await page.locator('[data-case-id="CASE-1437"] .case-seat-pill').first().textContent(), /조직 분석/);
      assert.match(await page.locator('#new-case-seat md-select-option[value="beta"]').textContent(), /조직 분석/);
      const caseSeatOpts = await page.locator('#new-case-seat md-select-option').evaluateAll(els =>
        els.map(e => e.getAttribute('value')).filter(v => ['alpha', 'beta', 'gamma'].includes(v))
      );
      assert.deepEqual(caseSeatOpts, ['gamma', 'beta', 'alpha'], '/work/cases assignee selector must match unified companion order');
      await page.locator('#new-case-seat').click();
      await page.locator('#new-case-seat md-select-option[value="alpha"]').click();
      assert.equal(await page.locator('#new-case-seat').evaluate(el => el.value), 'alpha');
      await page.evaluate(() => { document.getElementById('refresh')?.onclick?.(); });
      await page.waitForTimeout(250);
      assert.equal(await page.locator('#new-case-seat').evaluate(el => el.value), 'alpha', '#new-case-seat selection must survive refresh');

      // Re-login & other device (fresh page/session) preserves ['gamma', 'beta', 'alpha']
      {
        const otherDevice = await createPage({ width: 1440, height: 900, seedLegacy: false });
        await otherDevice.loginTo('/companions');
        await otherDevice.page.locator('[data-seat-card="gamma"]').waitFor();
        const otherCards = await otherDevice.page.locator('[data-seat-card]').evaluateAll(els => els.map(e => e.getAttribute('data-seat-card')));
        assert.deepEqual(otherCards, ['gamma', 'beta', 'alpha'], 'other device / re-login must load synced server order');
        assert.deepEqual(otherDevice.pageErrors, []);
        await otherDevice.page.close();
      }

      // Verify 409 conflict notice & re-fetch on /companions
      await loginTo('/companions');
      await page.locator('#seats-order-edit-btn').click();
      orderBehavior = 'conflict';
      await page.locator('[data-seat-card="alpha"] .seat-order-btn[data-order-action="up"]').click();
      await page.locator('#seats-order-banner[data-order-banner-mode="conflict"]').waitFor();
      await page.waitForFunction(() => {
        const cards = Array.from(document.querySelectorAll('[data-seat-card]')).map(el => el.getAttribute('data-seat-card'));
        return cards[0] === 'beta' && cards[1] === 'gamma' && cards[2] === 'alpha';
      });

      // Reset to default -> reload stays default (initialized=true prevents legacy resurrection)
      await page.locator('#seats-order-reset-btn').click();
      await page.waitForFunction(() => {
        const cards = Array.from(document.querySelectorAll('[data-seat-card]')).map(el => el.getAttribute('data-seat-card'));
        return cards[0] === 'alpha' && cards[1] === 'beta' && cards[2] === 'gamma';
      });
      await loginTo('/companions');
      await page.locator('[data-seat-card="alpha"]').waitFor();
      const afterReload = await page.locator('[data-seat-card]').evaluateAll(els => els.map(e => e.getAttribute('data-seat-card')));
      assert.deepEqual(afterReload, ['alpha', 'beta', 'gamma']);

      assert.deepEqual(pageErrors, []);
      await page.close();
      console.log('PASS /companions edit, legacy opt-in, #dock-seat, /dashboard, 409 conflict, reset+reload');
    }

    // 2. Shared auth (personal_scope_unavailable -> browser_only) + 390px mobile zero overflow
    {
      orderBehavior = 'browser_only';
      const { page, pageErrors, loginTo } = await createPage({ width: 390, height: 844, seedLegacy: false });
      await loginTo('/companions');
      await page.locator('#seats-order-banner[data-order-banner-mode="browser_only"]').waitFor();
      await page.locator('#seats-order-edit-btn').click();
      if (shotsDir) await page.screenshot({ path: path.join(shotsDir, 'companion-order-companions-390-ko.png') });
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(overflow, false, '390px mobile /companions order edit must not overflow horizontally');
      assert.deepEqual(pageErrors, []);
      await page.close();
      console.log('PASS browser_only mode + 390px mobile zero overflow');
    }

    console.log('ALL COMPANION ORDER E2E TESTS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
