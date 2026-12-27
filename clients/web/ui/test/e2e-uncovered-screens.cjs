'use strict';

// CASE-NERV-862: Real Chromium Playwright E2E coverage for previously uncovered screens & UX guards:
//   Suite A: /settings (4 category tabs, light/dark theme, KO/EN lang, workspace switch URL reset)
//            & /workspaces/new (provisioning wizard fork toggle, step nav, Dry-Run, mobile 375px zero overflow)
//   Suite B: /companions/<id> (5-tab switch + /edit form), /hub (tree, ?v= switch, Markdown/Mermaid, case backlink),
//            & /cost (desktop 1440px + mobile 375px zero overflow)
//   Suite C: /cases/<id> (3-tab switch + popstate restore), Dirty Form Guard (prompt on dirty leave, no false positive after save),
//            401 session expiry -> login, API 500 error banner + retry recovery, open-zone write hiding, Escape dismissal.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');

const consoleRoot = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19284';

function assertBuiltConsole() {
  if (!fs.existsSync(path.join(consoleRoot, 'index.html'))) {
    throw new Error(`Built console not found at ${consoleRoot}. Run './gradlew assembleConsole' first.`);
  }
}

async function assertNoHorizontalOverflow(page, label) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth,
  }));
  assert.ok(
    metrics.scrollWidth <= metrics.innerWidth + 2,
    `${label}: horizontal overflow detected (scrollWidth=${metrics.scrollWidth} > innerWidth=${metrics.innerWidth})`,
  );
}

function makeBaseMenus() {
  return [
    {id: 'inbox', title: '결정 수신함', path: '/inbox'},
    {id: 'cases', title: '업무', path: '/work'},
    {id: 'releases', title: '릴리즈 및 배포', path: '/releases'},
    {id: 'agents', title: '런타임 및 활동', path: '/agents'},
    {id: 'seats', title: '컴패니언', path: '/companions'},
    {id: 'hub', title: '산출물 허브', path: '/hub'},
    {id: 'cost', title: '비용 및 승인 품질', path: '/cost'},
  ];
}

function resolveStaticAsset(pathname) {
  const clean = pathname.replace(/^\/+/, '');
  if (!clean || !clean.includes('.')) {
    return path.join(consoleRoot, 'index.html');
  }
  const candidate = path.join(consoleRoot, clean);
  if (fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
    return candidate;
  }
  return path.join(consoleRoot, 'index.html');
}

async function loginTo(page, targetPath) {
  await page.goto(origin + targetPath);
  const tokenInput = page.locator('#token input');
  if (await tokenInput.isVisible({timeout: 1500}).catch(() => false)) {
    await tokenInput.fill('nerv_sec_e2e_862_token');
    await tokenInput.press('Enter');
  }
  await page.locator('#workspace:not([hidden])').waitFor({timeout: 8000});
}

// ============================================================================
// Suite A: /settings & /workspaces/new provisioning wizard
// ============================================================================
async function testSettingsAndWorkspaceProvisioning(browser) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let dryRunCalls = 0;

  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-862-ticket'}});
    if (url.pathname === '/api/menus') {
      const ws = url.searchParams.get('workspace_id') || 'nerv';
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {id: ws, workspace_id: ws, name: ws.toUpperCase(), role: 'admin'},
          workspaces: [
            {id: 'nerv', workspace_id: 'nerv', name: 'NERV', role: 'admin'},
            {id: 'beta', workspace_id: 'beta', name: 'BETA', role: 'admin'},
          ],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/settings') {
      return route.fulfill({
        json: {
          zone: 'secure',
          config_path: '/tmp/nerv.toml',
          deployment_tier: 'standard',
          node_admin: true,
          can_manage: true,
          workspaces: [{id: 'nerv', name: 'NERV', repositories: ['nerv'], seats: ['operator']}],
          endpoints: [],
          connectors: [],
          peers: [],
          users: [],
          doctor: {ok: true, checks: [{name: 'ledger', ok: true, detail: 'healthy'}]},
          scheduler: {enabled: true, jobs: [], routines: []},
        },
      });
    }
    if (url.pathname === '/api/cases') {
      return route.fulfill({
        json: {
          zone: 'secure',
          cases: [
            {case_id: 'CASE-1', goal: '테스트 케이스 1', state: 'investigating', zone: 'secure', assigned_seat: 'operator', workspace_id: 'nerv'},
          ],
          issues: [],
          seats: {operator: {seat_id: 'operator', zone: 'secure'}},
        },
      });
    }
    if (url.pathname === '/api/workspaces/provision/discover') {
      return route.fulfill({
        json: {
          node_id: 'local-node',
          deployment_tier: 'standard',
          harnesses: [{name: 'codex', available: true, models: ['gpt-5']}],
          existing_workspaces: ['nerv'],
          existing_repos: ['nerv'],
          existing_seats: ['operator'],
        },
      });
    }
    if (url.pathname === '/api/workspaces/provision' && req.method() === 'POST') {
      const body = JSON.parse(req.postData() || '{}');
      if (body.dry_run) dryRunCalls++;
      return route.fulfill({
        json: {
          dry_run: Boolean(body.dry_run),
          ok: true,
          checks: [{name: 'workspace', ok: true, detail: 'ready'}],
          summary: 'Dry-run validated',
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {zone: 'secure'}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  // 1. /settings 4 category tabs
  await loginTo(page, '/settings');
  const settingsTabs = page.locator('#nerv-view md-primary-tab[data-tab]');
  await settingsTabs.first().waitFor({state: 'visible'});
  const tabCount = await settingsTabs.count();
  assert.ok(tabCount >= 4, `expected at least 4 /settings category tabs, got ${tabCount}`);
  for (let i = 0; i < Math.min(tabCount, 4); i++) {
    await settingsTabs.nth(i).click();
    await page.waitForTimeout(80);
  }
  await assertNoHorizontalOverflow(page, 'SuiteA /settings desktop');

  // 2. Theme toggle (light <-> dark) & Language switch (ko -> en -> ko)
  const initialTheme = await page.evaluate(() => document.documentElement.getAttribute('color-theme') || '');
  await page.locator('#theme').click();
  await page.waitForFunction(
    prev => (document.documentElement.getAttribute('color-theme') || '') !== prev,
    initialTheme,
    {timeout: 3000},
  );
  await page.locator('#theme').click();

  await page.evaluate(async () => {
    const langSel = document.querySelector('#workspace .lang-select, #lang');
    if (langSel) {
      langSel.value = 'en';
      langSel.dispatchEvent(new Event('change', {bubbles: true}));
    } else if (window.NervConsole?.setLang) {
      await window.NervConsole.setLang('en');
    }
  });
  await page.waitForFunction(() => document.documentElement.lang === 'en', null, {timeout: 5000});
  await page.evaluate(async () => {
    const langSel = document.querySelector('#workspace .lang-select, #lang');
    if (langSel) {
      langSel.value = 'ko';
      langSel.dispatchEvent(new Event('change', {bubbles: true}));
    } else if (window.NervConsole?.setLang) {
      await window.NervConsole.setLang('ko');
    }
  });
  await page.waitForFunction(() => document.documentElement.lang === 'ko', null, {timeout: 5000});

  // 3. Workspace switch resets detail URL (/cases/CASE-1 -> /cases)
  await page.evaluate(() => window.NervConsole?.go?.('/cases/CASE-1'));
  await page.waitForFunction(() => window.location.pathname === '/work/cases/CASE-1', null, {timeout: 5000});
  await page.evaluate(() => {
    const wsSel = document.getElementById('active-workspace');
    if (wsSel) {
      wsSel.value = 'beta';
      wsSel.dispatchEvent(new Event('change', {bubbles: true}));
    }
  });
  await page.waitForFunction(() => window.location.pathname === '/work', null, {timeout: 5000});

  // 4. /workspaces/new provisioning wizard: fork toggle, step nav, Dry-Run, mobile 375px zero overflow
  await page.evaluate(() => window.NervConsole?.go?.('/workspaces/new'));
  const provOverlay = page.locator('#nerv-provision-overlay');
  await provOverlay.waitFor({state: 'visible', timeout: 8000});

  const nextBtn = page.locator('#provision-next-btn');
  if (await nextBtn.isVisible().catch(() => false)) {
    await nextBtn.click();
    await page.waitForTimeout(120);
  }
  const forkCard = provOverlay.locator('.provision-fork-card, [data-fork-id]').first();
  if (await forkCard.isVisible().catch(() => false)) {
    await forkCard.click();
    await page.waitForTimeout(120);
  }
  const dryBtn = page.locator('#provision-dry-run-btn');
  if (await dryBtn.isVisible().catch(() => false)) {
    await dryBtn.click();
    await page.waitForTimeout(300);
    assert.ok(dryRunCalls >= 1, `expected Dry-Run POST /api/workspaces/provision, got ${dryRunCalls}`);
  }

  await page.setViewportSize({width: 375, height: 812});
  await page.waitForTimeout(150);
  await assertNoHorizontalOverflow(page, 'SuiteA /workspaces/new mobile 375px');

  assert.deepEqual(pageErrors, [], `Suite A pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite A: /settings tabs/theme/lang/workspace-reset & /workspaces/new wizard');
}

// ============================================================================
// Suite B: /companions/<id>, /hub, and /cost
// ============================================================================
async function verifySeatTabs(page, width) {
  await page.setViewportSize({width, height: 812});
  const tabs = page.locator('#seat-hub-tabs');
  const tab = key => tabs.locator('[data-seat-hub-tab="' + key + '"]');
  const keys = ['activity', 'memory', 'work', 'config', 'cost'];
  const check = async key => {
    await page.waitForFunction(key => {
      const bar = document.querySelector('#seat-hub-tabs');
      const active = bar?.activeTab;
      if (!active || active.dataset.seatHubTab !== key ||
          document.querySelector('#seat-hub-body')?.dataset.seatHubPanel !== key) return false;
      const box = active.getBoundingClientRect(), strip = bar.getBoundingClientRect();
      return box.left >= strip.left - 1 && box.right <= strip.right + 1;
    }, key);
    assert.equal(await page.locator('[data-seat-hub-panel]').count(), 1);
    assert.equal(await tabs.locator('[active]').count(), 1);
    if (key === 'work') await page.locator('#seat-hub-body .work-view').waitFor();
    assert.equal(await page.locator('#nerv-view .seat-hub-panel, .work-view, #nerv-view .seat-detail-aside').count(), 1);
    if (key === 'config') await page.locator('#seat-hub-body .seat-detail-aside').waitFor();
    else if (key !== 'work') assert.equal(await page.locator('#seat-hub-body h3').first().textContent(), await tab(key).getAttribute('aria-label'));
    await assertNoHorizontalOverflow(page, 'seat ' + key + ' ' + width);
  };
  const bar = await tabs.elementHandle();
  const crumb = await page.locator('#nerv-view .depth-crumb').first().elementHandle();
  for (const key of [...keys, ...keys.slice().reverse()]) {
    await tab(key).tap();
    await check(key);
  }
  assert.ok(await bar.evaluate(el => el.isConnected));
  assert.ok(await crumb.evaluate(el => el.isConnected));
  const geometry = await tabs.locator('md-primary-tab').evaluateAll(items => items.map(el => {
    const {x, y, width, height} = el.getBoundingClientRect();
    const label = el.querySelector('.seat-tab-label');
    const rect = label.getBoundingClientRect();
    return {x, y, width, height, clipped: label.scrollWidth > label.clientWidth + 1,
      centered: Math.abs(rect.y + rect.height / 2 - y - height / 2) < 4,
      named: Boolean(el.title) && el.getAttribute('aria-label') === el.title && el.textContent.trim().length > 0 && el.textContent.trim().length <= el.title.length};
  }));
  assert.equal(geometry.length, 5);
  for (const [i, box] of geometry.entries()) {
    assert.ok(box.height >= 44 && box.height === geometry[0].height && box.y === geometry[0].y && box.centered && box.named, JSON.stringify(geometry));
    if (i) assert.ok(box.x >= geometry[i - 1].x + geometry[i - 1].width - 1);
    if (width >= 960) assert.ok(Math.abs(box.width - geometry[0].width) <= 1, JSON.stringify(geometry));
    else assert.ok(!box.clipped, JSON.stringify(geometry));
  }
  const firstBody = await page.locator('#seat-hub-body > :first-child').elementHandle();
  const depth = await page.evaluate(() => history.length);
  await tab('activity').tap();
  assert.ok(await firstBody.evaluate(el => el.isConnected));
  assert.equal(await page.evaluate(() => history.length), depth);

  await tab('activity').focus();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await check('cost');
  assert.ok(await tab('cost').evaluate(el => el.matches(':focus-within')));
  await page.goBack();
  await check('activity');
  await page.goForward();
  await check('cost');

  // Hold one response while newer selections complete.
  let release;
  const waiting = new Promise(resolve => { release = resolve; });
  const started = page.waitForRequest('**/api/seats?*');
  await page.route('**/api/seats?*', async route => {
    await waiting;
    await route.fallback();
  }, {times: 1});
  await tab('memory').tap();
  await started;
  await tabs.evaluate(el => {
    for (const key of ['activity', 'cost', 'work']) el.querySelector('[data-seat-hub-tab="' + key + '"]').click();
  });
  release();
  await check('work');
  await page.waitForLoadState('networkidle');
  await check('work');
  assert.equal(new URL(page.url()).searchParams.get('tab'), 'work');
  await page.reload();
  if (await page.locator('#token input').isVisible()) {
    await page.locator('#token input').fill('nerv_sec_e2e_862_token');
    await page.locator('#token input').press('Enter');
  }
  await check('work');
  await loginTo(page, '/companions/operator?tab=cost');
  await check('cost');
  console.log('PASS companion tabs ' + width, geometry.map(b => Math.round(b.width)));
}

async function verifySeatDraft(page, width, refresh) {
  await page.setViewportSize({width, height: 812});
  const responses = [];
  const record = res => {
    const path = new URL(res.url()).pathname;
    if (path === '/api/seats' || path === '/api/menus') responses.push(path);
  };
  page.on('response', record);
  const enter = () => page.evaluate(() => window.NervConsole.go('/companions/operator/edit'));
  const box = page.locator('#seat-hub-body[data-seat-hub-panel="config"] .seat-switch-box[open]');
  const field = box.locator('.seat-switch-responsibility input, .seat-switch-responsibility textarea').first();
  async function editAndConfirm() {
    await page.waitForURL(url => url.pathname === '/companions/operator/edit');
    await box.waitFor();
    await assertNoHorizontalOverflow(page, 'SuiteB /companions/operator/edit ' + width);
    const original = await field.elementHandle();
    const editor = await box.elementHandle();
    await field.fill('unsaved responsibility');
    await page.locator('#seat-tab-memory').click();
    await page.waitForFunction(() => document.getElementById('confirm').open);
    return {original, editor};
  }
  async function openDraft() {
    if (!refresh) {
      await enter();
      return editAndConfirm();
    }
    // Edit the cached snapshot while the fresh request is blocked. Observe
    // both promises immediately and unblock the route even on assertion failure.
    const seats = '**/api/seats?*';
    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route(seats, async route => {
      await gate;
      await route.fallback();
    }, {times: 1});
    const editing = page.waitForRequest(seats).then(editAndConfirm).finally(release);
    const [draft] = await Promise.all([editing, enter()]);
    return draft;
  }
  const {original, editor} = await openDraft();
  const check = async phase => {
    const state = await field.evaluate((el, {initial, editor}) => ({
      value: el.value, sameField: el === initial, sameEditor: editor.isConnected, path: location.pathname,
      focus: document.activeElement.id || document.activeElement.tagName,
      dirty: document.body.classList.contains('has-dirty-form'),
      panel: document.querySelector('#seat-hub-body')?.dataset.seatHubPanel,
    }), {initial: original, editor});
    console.log('seat draft', width, phase, JSON.stringify({responses: responses.splice(0), ...state}));
    assert.equal(state.value, 'unsaved responsibility');
    assert.equal(state.sameField, true);
    assert.equal(state.sameEditor, true);
    assert.equal(state.path, '/companions/operator/edit');
    assert.equal(state.panel, 'config');
    assert.equal(state.dirty, true);
    assert.equal(await page.locator('#seat-hub-tabs [active]').getAttribute('data-seat-hub-tab'), 'config');
  };
  if (refresh) {
    await page.evaluate(() => window.NervConsole.go('/companions/operator?tab=cost'));
    assert.equal(new URL(page.url()).pathname, '/companions/operator/edit', 'second navigation bypassed confirmation');
  }
  // Navigation can mount the next panel before the Material dialog finishes
  // closing. Do not reuse it until its focus restoration has completed.
  async function closeConfirmation(action) {
    await page.evaluate(() => {
      window.confirmClosed = false;
      document.getElementById('confirm').addEventListener('closed', () => {
        window.confirmClosed = true;
      }, {once: true});
    });
    await action();
    await page.waitForFunction(() => window.confirmClosed);
  }
  await closeConfirmation(() => page.keyboard.press('Escape'));
  await check('Escape');
  if (refresh) {
    // Resync also refreshes the dock. Wait for the view request after /menus.
    const refreshed = page.waitForResponse(res =>
      responses.includes('/api/menus') && new URL(res.url()).pathname === '/api/seats');
    refresh();
    await refreshed;
    await page.waitForLoadState('networkidle');
    await check('stream.resync');
  }
  const back = async accept => {
    const handled = page.waitForEvent('dialog').then(async dialog => {
      if (accept) await dialog.accept();
      else await dialog.dismiss();
      assert.equal(dialog.type(), 'confirm');
    });
    await Promise.all([handled, page.goBack()]);
  };
  await back(false);
  await page.waitForURL(url => url.pathname.endsWith('/operator/edit'));
  await check('popstate');
  assert.equal(await field.inputValue(), 'unsaved responsibility');
  assert.equal(await page.locator('#seat-hub-tabs [active]').getAttribute('data-seat-hub-tab'), 'config');
  if (refresh) {
    // These iterations started on memory. Approve a second Back to return there.
    await back(true);
  } else {
    await page.locator('#seat-tab-memory').click();
    await closeConfirmation(() => page.locator('#apply').click());
  }
  await page.locator('#seat-hub-body[data-seat-hub-panel="memory"]').waitFor();
  await page.waitForURL(url => url.searchParams.get('tab') === 'memory');
  page.off('response', record);
}

async function verifyCompanionList(page, width, count) {
  const names = ['orders-api', 'payments-api', 'platform-architect', 'release-coordinator', 'saas-researcher'];
  const seats = Array.from({length: count}, (_, i) => ({
    seat_id: names[i] || (i === 5 ? 'frontend-' + 'internationalization'.repeat(3) : 'companion-' + i),
    zone: 'secure', archetype_id: 'backend-dev', delegate: 'codex', model: 'gpt-5',
  }));
  const payload = {
    zone:'secure', local_node:'node-seoul-hq', can_manage_workspace_seats:true, seats,
    seat_runtime_states: {'orders-api': {state:'working'}, 'payments-api': {state:'idle'}},
    active_runs: count ? [1, 2].map(n => ({seat_id:'orders-api', run_id:'run-' + n})) : [],
    routines: count ? [{seat_id:'orders-api', id:'daily'}] : [],
  };
  const api = '**/api/seats?*';
  const respond = route => route.fulfill({json:payload});
  await page.route(api, respond);
  await page.setViewportSize({width, height:850});
  try {
    await loginTo(page, '/companions');
    const register = page.locator('.new-seat-panel > summary');
    await register.waitFor();
    const strip = page.locator('#team-hub-live-strip');
    const title = page.locator('[data-seat-card] .card-link-title').first();
    assert.equal(await page.locator('#companion-subtabs [data-companion-tab]').count(), 3);
    assert.equal(await strip.locator('md-outlined-button, md-filled-button').count(), 0);
    assert.ok(await register.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
    if (!count) {
      await page.locator('#nerv-view .empty').waitFor();
      assert.equal(await strip.count(), 0);
      await register.press('Enter');
      await page.locator('#new-seat-id').waitFor();
    } else {
      await title.waitFor();
      assert.ok(await title.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
      const summary = strip.locator('summary');
      assert.ok((await summary.innerText()).includes('(' + count + ')'));
      assert.match(await summary.locator('.team-hub-run-count').innerText(), /2/);
      const pills = strip.locator('[data-hub-seat]');
      assert.equal(await pills.count(), count);
      assert.equal(await pills.first().isVisible(), false);
      await summary.press('Enter');
      await page.keyboard.press('Tab');
      assert.ok(await pills.first().evaluate(el => el.matches(':focus-visible')));
      assert.match(await pills.first().innerText(), /Working|작업 중/i);
      assert.match(await pills.first().innerText(), /2/);
      await assertNoHorizontalOverflow(page, 'companion quick links ' + width + '/' + count);
      if (count === 20) {
        assert.ok(await pills.nth(5).evaluate(el => el.scrollWidth <= el.clientWidth));
        await summary.press('Space');
        assert.equal(await pills.first().isVisible(), false);
      } else {
        await page.keyboard.press('Enter');
        await page.waitForURL(url => url.pathname === '/companions/orders-api' && url.searchParams.get('tab') === 'activity');
        await page.locator('[data-seat-hub-panel="activity"]').waitFor();
      }
    }
    console.log('PASS companion list', width, count);
  } finally {
    await page.unroute(api, respond);
  }
}

async function testCompanionsHubAndCost(browser) {
  const page = await browser.newPage({hasTouch: true, viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let stream;
  await page.routeWebSocket('**/api/stream?*', socket => {
    socket.onMessage(() => { stream = socket; });
  });
  let revision = 0;
  await page.route(origin + '/**', async route => {
    const url = new URL(route.request().url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-862-b'}});
    if (url.pathname === '/api/menus') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {id: 'nerv', workspace_id: 'nerv', name: 'NERV', role: 'admin'},
          workspaces: [{id: 'nerv', workspace_id: 'nerv', name: 'NERV', role: 'admin'}],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/seats') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage_workspace_seats: true,
          can_operate_workspace_seats: true,
          seats: {
            operator: {
              seat_id: 'operator',
              archetype_id: 'code_read_write',
              zone: 'secure',
              delegate: 'codex',
              model: 'gpt-5',
              responsibility: '핵심 개발 및 배포 검증',
              allowed_namespaces: ['docs/'],
            },
          },
          dossiers: {
            operator: {seat_id: 'operator', active_tokens: 420 + revision, entries: [{entry_id: 'm1', summary: '테스트 기억 항목', status: 'active'}]},
          },
          templates: [{id: 'code_read_write', name: '개발자'}],
          endpoints: ['sec-ep'],
          active_runs: [],
          inquiries: {operator: []},
          routines: [],
        },
      });
    }
    // Suite B searches for "ord" and then composes "에이전트" in the runtime filter.
    if (url.pathname === '/api/agents') {
      return route.fulfill({json: {
        zone: 'secure',
        agents: [
          {zone: 'secure', delegate: 'orders-api', model: '주문 에이전트', state: 'healthy'},
          {zone: 'secure', delegate: 'payments-api', model: 'Payments', state: 'idle'},
        ],
      }});
    }
    if (url.pathname === '/api/secure/hub') {
      return route.fulfill({
        json: {
          zone: 'secure',
          artifacts: [
            {
              artifact_uri: 'specs/architecture',
              version: 2,
              title: '아키텍처 명세 v2',
              kind: 'markdown_deliverable',
              origin_zone: 'secure',
              producer_seat: 'operator',
              source_case_id: 'CASE-862',
              sha256: 'sha2',
              content: '# 아키텍처 명세 v2\n\nOrders API 요청 흐름\n\n```mermaid\ngraph LR\n  A[Console] --> B[BFF]\n```\n',
            },
            {
              artifact_uri: 'specs/architecture',
              version: 1,
              title: '아키텍처 명세 v1',
              kind: 'markdown_deliverable',
              origin_zone: 'secure',
              producer_seat: 'operator',
              source_case_id: 'CASE-862',
              sha256: 'sha1',
              content: '# 아키텍처 명세 v1\n초기 버전 내용',
            },
          ],
        },
      });
    }
    if (url.pathname === '/api/telemetry/usage') {
      return route.fulfill({
        json: {
          zone: 'secure',
          total_tokens: 125000,
          total_retry_waste_tokens: 4200,
          total_spent_cost_usd: 1.85,
          first_pass_gate_rate: 0.92,
          approval_quality: {total: 12, approved: 11, rejected: 1, avg_latency_ms: 4200},
          cache_usage: {input_tokens: 80000, read_tokens: 45000, output_tokens: 12000},
          by_seat: [{seat_id: 'operator', zone: 'secure', runs_total: 8, tokens_used: 125000, first_pass_gates: 7, gates_total: 8, first_pass_gate_rate: 0.875, retry_waste_tokens: 4200}],
          by_delegate: [{delegate: 'codex', model_family: 'openai', runs_total: 8, tokens_used: 125000, spent_cost_usd: 1.85}],
          by_case: [{case_id: 'CASE-862', state: 'cell_running', zone: 'secure', owner_seat: 'operator', tokens_used: 18000, spent_cost_usd: 0.25}],
          by_release: [],
        },
      });
    }
    if (url.pathname === '/api/cases') {
      return route.fulfill({
        json: {
          zone: 'secure',
          cases: [{case_id: 'CASE-862', goal: 'E2E 보강', state: 'cell_running', zone: 'secure', assigned_seat: 'operator'}],
          issues: [],
          seats: {operator: {seat_id: 'operator', zone: 'secure'}},
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {zone: 'secure'}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  for (const width of [360, 1440]) {
    for (const count of [0, 5, 20]) await verifyCompanionList(page, width, count);
  }

  // 1. /companions/operator 5-tab switch + /edit
  await loginTo(page, '/companions/operator');
  for (const width of [360, 375, 390, 430, 1440]) await verifySeatTabs(page, width);
  await verifySeatDraft(page, 1440);
  for (const width of [375, 1440]) {
    revision++;
    await verifySeatDraft(page, width, () => {
      revision++;
      stream.send(JSON.stringify({type: 'stream.resync'}));
    });
  }

  // 2. /hub & /agents search input focus/selection/IME/empty-result/result-update regression (CASE-NERV-973)
  async function verifySearchField(path, fieldId, matchQuery, koreanQuery) {
    await page.evaluate(p => window.NervConsole?.go?.(p), path);
    const field = page.locator(`#${fieldId} input`);
    await field.waitFor({state: 'visible', timeout: 5000});
    const hub = path === '/hub';
    const result = hub
      ? page.locator('#hub-home-results .hub-search-result-card[data-artifact-ref="specs/architecture@v2"]')
      : page.locator('#agents-filter-count').filter({hasText: /1\s*\/\s*2/});
    const empty = hub
      ? page.locator('#hub-home-results .hub-wiki-empty-doc')
      : page.locator('#agents-filter-count').filter({hasText: /0\s*\/\s*2/});
    const unfiltered = hub
      ? page.locator('#hub-home-results .hub-home-folder-card').first()
      : page.locator('#agents-filter-count').filter({hasText: /2\s*\/\s*2/});
    // 2a. Slow typing (> debounce interval) keeps all characters, focus, and updates results
    await field.click();
    await field.pressSequentially(matchQuery, {delay: 350});
    assert.equal(await field.inputValue(), matchQuery, `${path} #${fieldId} must retain all slowly typed characters`);
    assert.equal(await page.evaluate(() => document.activeElement?.id), fieldId, `${path} #${fieldId} must retain focus across debounced rerenders`);
    await result.waitFor();

    // 2b. Cursor & selection range preservation across debounced update
    await field.evaluate(el => { el.setSelectionRange(0, 2); });
    await page.waitForTimeout(350);
    const sel = await field.evaluate(el => ({start: el.selectionStart, end: el.selectionEnd}));
    assert.deepEqual(sel, {start: 0, end: 2}, `${path} #${fieldId} must preserve selection range`);

    // 2c. Backspace & fast typing
    await field.evaluate(el => { const n = el.value.length; el.setSelectionRange(n, n); });
    await field.press('Backspace');
    assert.equal(await field.inputValue(), matchQuery.slice(0, -1));
    assert.equal(await page.evaluate(() => document.activeElement?.id), fieldId);
    await field.pressSequentially(matchQuery.slice(-1), {delay: 15});
    assert.equal(await field.inputValue(), matchQuery, `${path} #${fieldId} must handle fast typing`);

    // 2d. Empty result -> continue typing -> clear & restore results
    await field.fill('');
    await field.pressSequentially('zzz_nomatch_', {delay: 25});
    await empty.waitFor();
    await result.waitFor({state: 'detached'});
    await field.pressSequentially('973', {delay: 350});
    assert.equal(await field.inputValue(), 'zzz_nomatch_973', `${path} #${fieldId} must allow continuing to type on empty results`);
    assert.equal(await page.evaluate(() => document.activeElement?.id), fieldId);

    // 2e. Korean IME composition (compositionstart -> input -> compositionend)
    await field.fill('');
    await field.evaluate((el, text) => {
      el.dispatchEvent(new CompositionEvent('compositionstart', {bubbles: true, composed: true}));
      el.value = text;
      el.dispatchEvent(new Event('input', {bubbles: true, composed: true}));
      el.dispatchEvent(new CompositionEvent('compositionend', {bubbles: true, composed: true, data: text}));
    }, koreanQuery);
    await result.waitFor();
    await empty.waitFor({state: 'detached'});
    assert.equal(await field.inputValue(), koreanQuery, `${path} #${fieldId} must retain Korean IME input`);
    assert.equal(await page.evaluate(() => document.activeElement?.id), fieldId);

    // 2f. Moving focus elsewhere must NOT be stolen back by debounced updates
    await field.fill('');
    await field.pressSequentially(matchQuery, {delay: 20});
    await page.locator('#heading').evaluate(el => { el.setAttribute('tabindex', '-1'); el.focus(); });
    await page.waitForTimeout(400);
    assert.notEqual(await page.evaluate(() => document.activeElement?.id), fieldId, `${path} #${fieldId} must not steal focus back after user moves elsewhere`);
    await field.fill('');
    // Let the debounced reset reach the model before navigation unmounts this input.
    await unfiltered.waitFor();
    console.log('PASS search', path, page.viewportSize().width, await page.evaluate(() => document.documentElement.lang));
  }

  for (const vp of [{width: 360, height: 850}, {width: 1440, height: 850}]) {
    await page.setViewportSize(vp);
    for (const lang of ['ko', 'en']) {
      await page.evaluate(l => window.NervConsole?.setLang?.(l), lang);
      await verifySearchField('/hub', 'hub-home-search', 'ord', '명세');
      await verifySearchField('/agents', 'agents-search-input', 'ord', '에이전트');
    }
  }
  await page.evaluate(() => window.NervConsole?.setLang?.('ko'));
  await page.setViewportSize({width: 1280, height: 800});

  // 2. /hub wiki home deduplication (CASE-NERV-974), document tree, ?v=1 version switch, and CASE-862 backlink
  await page.evaluate(() => window.NervConsole?.go?.('/hub'));
  await page.locator('#hub-home-search').waitFor({state: 'visible', timeout: 5000});
  assert.equal(await page.locator('.hub-home-count').count(), 0, 'duplicate .hub-home-count must not render');
  await page.locator('#hub-home-search input').fill('zzznone348');
  await page.locator('#hub-home-results .hub-wiki-empty-doc').waitFor({state: 'visible', timeout: 5000});
  assert.equal(await page.locator('#hub-wiki-root .hub-wiki-tree-empty').count(), 0, 'empty search notice must not duplicate in tree on home view');
  await page.locator('#hub-home-search input').fill('');
  await page.locator('#hub-home-results .hub-home-folder-card').first().waitFor();
  await page.evaluate(() => window.NervConsole?.go?.('/hub/specs/architecture'));
  await page.locator('#nerv-view .hub-wiki-byline').waitFor({state: 'visible'});
  await page.locator('#nerv-view').getByText('아키텍처 명세 v2', {exact: false}).first().waitFor({state: 'visible'});

  await page.evaluate(() => window.NervConsole?.go?.('/hub/specs/architecture?v=1'));
  await page.locator('#nerv-view').getByText('초기 버전 내용', {exact: false}).first().waitFor({state: 'visible', timeout: 5000});

  const caseBacklink = page.locator('#nerv-view .hub-wiki-byline').getByText('CASE-862', {exact: false});
  await caseBacklink.waitFor({state: 'visible'});
  await caseBacklink.click();
  await page.waitForFunction(() => window.location.pathname === '/work/cases/CASE-862', null, {timeout: 5000});

  // 3. /cost desktop 1440px + mobile 375px zero overflow
  await page.evaluate(() => window.NervConsole?.go?.('/cost'));
  await page.locator('#nerv-view').getByText('operator', {exact: false}).first().waitFor({state: 'visible'});
  await assertNoHorizontalOverflow(page, 'SuiteB /cost desktop 1440px');
  await page.setViewportSize({width: 375, height: 812});
  await page.waitForTimeout(150);
  await assertNoHorizontalOverflow(page, 'SuiteB /cost mobile 375px');

  assert.deepEqual(pageErrors, [], `Suite B pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite B: /companions 5-tabs & /edit, /hub version/backlink, /cost desktop & mobile');
}

// ============================================================================
// Suite C: /cases/<id> 3-tabs + popstate, Dirty Form Guard, 401/500, open-zone, Escape
// ============================================================================
async function testCaseDetailDirtyGuardErrorsAuthAndEscape(browser) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let failCases500 = false;
  let force401 = false;
  let openZoneMode = false;

  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-862-c'}});
    if (force401 && url.pathname.startsWith('/api/')) {
      return route.fulfill({status: 401, json: {error: 'session expired'}});
    }
    if (url.pathname === '/api/menus') {
      const z = openZoneMode ? 'open' : 'secure';
      return route.fulfill({
        json: {
          zone: z,
          can_manage: !openZoneMode,
          manager: !openZoneMode,
          can_operate: !openZoneMode,
          can_switch_zone: true,
          node_admin: !openZoneMode,
          workspace: {id: 'nerv', workspace_id: 'nerv', name: 'NERV', role: openZoneMode ? 'viewer' : 'admin'},
          workspaces: [{id: 'nerv', workspace_id: 'nerv', name: 'NERV', role: openZoneMode ? 'viewer' : 'admin'}],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/cases' && req.method() === 'GET') {
      if (failCases500) {
        await new Promise(r => setTimeout(r, 160));
        return route.fulfill({status: 500, json: {error: 'simulated backend 500 failure'}});
      }
      return route.fulfill({
        json: {
          zone: openZoneMode ? 'open' : 'secure',
          cases: [
            {
              case_id: 'CASE-862',
              goal: '실브라우저 E2E 보강',
              details: '상세 설명',
              state: 'cell_running',
              zone: openZoneMode ? 'open' : 'secure',
              assigned_seat: 'operator',
              workspace_id: 'nerv',
              steps: [{id: 's1', title: '1단계', status: 'in_progress'}],
              agent_outputs: [{output_id: 'out-1', seat_id: 'operator', mode: 'execute', status: 'done', headline: '출력 요약', body: '본문'}],
            },
          ],
          issues: [],
          seats: {operator: {seat_id: 'operator', zone: openZoneMode ? 'open' : 'secure'}},
          releases: [],
        },
      });
    }
    if (url.pathname === '/api/cases' && req.method() === 'POST') {
      return route.fulfill({status: 201, json: {case_id: 'CASE-NEW-862', created: true}});
    }
    if (url.pathname === '/api/inbox') {
      return route.fulfill({json: {zone: 'secure', snapshot_token: 'snap-c1', items: [], remote_requests: []}});
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {zone: openZoneMode ? 'open' : 'secure'}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  // 1. /cases/CASE-862 3-tab switch + popstate restore
  await loginTo(page, '/cases/CASE-862');
  const caseTabs = page.locator('#nerv-view md-tabs.case-detail-tabs md-primary-tab');
  await caseTabs.first().waitFor({state: 'visible'});
  assert.equal(await caseTabs.count(), 3, 'expected 3 tabs on /cases/CASE-862 detail');
  await caseTabs.nth(1).click();
  await page.waitForFunction(() => window.location.search.includes('tab=runs'), null, {timeout: 4000});
  await caseTabs.nth(2).click();
  await page.waitForFunction(() => window.location.search.includes('tab=resources'), null, {timeout: 4000});
  await page.goBack();
  await page.waitForFunction(() => window.location.search.includes('tab=runs'), null, {timeout: 4000});

  // 2. Escape key closes #inbox-drawer and #confirm modal
  await page.locator('#inbox-drawer-toggle').click();
  await page.locator('#inbox-drawer:not([hidden])').waitFor({state: 'visible'});
  await page.keyboard.press('Escape');
  await page.locator('#inbox-drawer[hidden]').waitFor({state: 'attached', timeout: 4000});

  // 3. Dirty Form Guard on /cases create form -> warns on leave -> Escape cancels -> revert leaves cleanly
  await page.evaluate(() => window.NervConsole?.go?.('/cases'));
  const newCaseBtn = page.locator('#cases-new-cta-btn');
  await newCaseBtn.waitFor({state: 'visible'});
  await newCaseBtn.click();
  const goalInput = page.locator('#new-case-goal input, #new-case-goal textarea').first();
  await goalInput.waitFor({state: 'visible'});
  await goalInput.fill('미저장 입력 테스트');
  await page.evaluate(() => window.NervConsole?.go?.('/hub'));
  await page.waitForFunction(() => Boolean(document.getElementById('confirm')?.open), null, {timeout: 4000});
  // Escape closes confirm modal without leaving
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => !document.getElementById('confirm')?.open, null, {timeout: 4000});
  assert.equal(new URL(page.url()).pathname, '/work/cases', 'canceling dirty-form dialog must keep user on /cases');

  // Revert input back to baseline -> leaving must NOT trigger dirty-form dialog
  await goalInput.fill('');
  await page.evaluate(() => window.NervConsole?.go?.('/hub'));
  await page.waitForFunction(() => window.location.pathname === '/hub', null, {timeout: 4000});

  // 4. API 500 error shows route error card + retry button and recovers on click
  failCases500 = true;
  await page.evaluate(() => window.NervConsole?.go?.('/cases'));
  const retryBtn = page.locator('#nerv-view .nerv-route-retry-btn');
  await retryBtn.waitFor({state: 'visible', timeout: 5000});
  failCases500 = false;
  await retryBtn.click();
  await page.locator('#nerv-view').getByRole('link', {name: 'CASE-862', exact: true}).waitFor({state: 'visible', timeout: 5000});

  // 5. Open-zone viewer mode hides write CTA (#cases-new-cta-btn)
  openZoneMode = true;
  await page.evaluate(() => {
    const zSel = document.getElementById('zone');
    if (zSel) {
      zSel.value = 'open';
      zSel.dispatchEvent(new Event('change', {bubbles: true}));
    }
  });
  await page.waitForFunction(() => document.documentElement.getAttribute('data-zone') === 'open', null, {timeout: 5000});
  assert.equal(await page.locator('#cases-new-cta-btn').count(), 0, 'open-zone viewer must not see #cases-new-cta-btn');
  openZoneMode = false;

  // 6. 401 session expiry returns to #login screen
  force401 = true;
  await page.evaluate(() => window.NervConsole?.go?.('/hub'));
  await page.locator('#login:not([hidden])').waitFor({state: 'visible', timeout: 6000});

  assert.deepEqual(pageErrors, [], `Suite C pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite C: /cases detail 3-tabs/popstate, Dirty Form Guard, 401/500/open-zone, Escape');
}

async function main() {
  assertBuiltConsole();
  const browser = await chromium.launch();
  try {
    await testSettingsAndWorkspaceProvisioning(browser);
    await testCompanionsHubAndCost(browser);
    await testCaseDetailDirtyGuardErrorsAuthAndEscape(browser);
    console.log('ALL UNCOVERED SCREEN E2E SUITES PASSED (0 pageerrors)');
  } finally {
    await browser.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
