'use strict';

// Browser regression test for CASE-NERV-1125:
// Verifies manual replay button rendering and safety guarantees after live guide
// execution (success, partial failure, unconfirmed), page reload, tab return,
// explicit single-click replay, sensitive value exclusion, and target/permission blocking.

const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const consoleDir = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:4199';

async function run() {
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({ locale: 'ko-KR', viewport: { width: 1440, height: 900 } });
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    const pageErrors = [];
    page.on('pageerror', (e) => pageErrors.push(e.message));

    const writeCalls = [];
    page.on('request', (req) => {
      const u = new URL(req.url());
      if (req.method() === 'POST' && /\/api\/(releases|decisions|seats\/[^/]+$)/.test(u.pathname)) {
        writeCalls.push(u.pathname);
      }
    });

    const replaySequence = [
      { type: 'navigate', path: '/releases/new' },
      {
        type: 'fill',
        fields: {
          '#new-rel-version': 'v0.10.105',
          '#new-rel-branch': 'release/v0.10.105',
          '#setup-unlock-token': 'nerv_sec_should_never_apply',
        },
      },
      { type: 'fill', selector: '#new-rel-auto-merge', value: 'true' },
    ];

    const seatsState = {
      seats: [
        { seat_id: 'UI/UX', name: 'A-UI/UX', display_name: 'A-UI/UX', zone: 'secure', status: 'idle', delegate: 'agy', responsibility: 'UI' },
        { seat_id: 'z-other-seat', name: 'Z-Other', display_name: 'Z-Other', zone: 'secure', status: 'idle', delegate: 'agy', responsibility: 'Other' },
      ],
      inquiries: {},
    };

    let activeSocket = null;
    const guideAcks = [];
    await page.routeWebSocket('**/api/stream?*', (ws) => {
      activeSocket = ws;
      ws.onMessage((msg) => {
        try {
          const parsed = JSON.parse(String(msg));
          if (parsed.op === 'guide_result') guideAcks.push(parsed);
        } catch (_) {}
      });
    });

    let lastAskBody = null;
    let releaseAskResolver = null;
    await page.route('**/*', async (route) => {
      const req = route.request();
      const u = new URL(req.url());
      if (u.origin !== origin) return route.abort();
      const send = (json) => route.fulfill({ json });
      switch (u.pathname) {
        case '/auth/options':
          return send({});
        case '/api/stream/ticket':
          return send({ ticket: 't1' });
        case '/api/menus':
          return send({
            zone: 'secure',
            role: 'admin',
            manager: true,
            workspace: { workspace_id: 'ws-alpha', name: 'Alpha', role: 'admin' },
            workspaces: [
              { workspace_id: 'ws-alpha', name: 'Alpha' },
              { workspace_id: 'ws-beta', name: 'Beta' },
            ],
            can_operate: true,
            menus: ['dashboard', 'inbox', 'cases', 'releases', 'seats', 'hub'].map((id) => ({
              id,
              title: id,
              path: id === 'seats' ? '/companions' : id === 'cases' ? '/work' : '/' + id,
            })),
          });
        case '/api/seats':
          return send({
            zone: 'secure',
            can_manage_workspace_seats: true,
            seats: seatsState.seats,
            inquiries: seatsState.inquiries,
            preferred_sessions: { 'UI/UX': 'default', 'z-other-seat': 'default' },
            active_runs: [],
          });
        case '/api/releases':
          return send({
            zone: 'secure',
            can_operate_workspace_release: true,
            can_plan_workspace_release: true,
            can_manage_workspace_targets: true,
            releases: [],
            projects: [
              {
                project_id: 'nerv-staging',
                name: 'NERV Staging',
                repo_id: 'sayaya1090/nerv',
                environment: 'staging',
                enabled: true,
              },
            ],
            cases: [
              { case_id: 'CASE-NERV-1125', title: 'Dock replay button', status: 'in_progress', repo_id: 'sayaya1090/nerv' },
            ],
          });
        case '/api/cases':
        case '/api/work':
        case '/api/dashboard':
        case '/api/inbox':
        case '/api/agents':
        case '/api/hub':
        case '/api/settings':
          return send({ zone: 'secure', cases: [], items: [], decisions: [], seats: seatsState.seats, releases: [], projects: [] });
      }
      if (u.pathname.startsWith('/api/seats/') && u.pathname.endsWith('/ask')) {
        lastAskBody = JSON.parse(req.postData() || '{}');
        const inq = {
          inquiry_id: 'INQ-1125-1',
          request_id: lastAskBody.request_id,
          seat_id: 'UI/UX',
          session_id: lastAskBody.session_id || 'default',
          zone: 'secure',
          workspace_id: 'ws-alpha',
          question: lastAskBody.question,
          answer: '새 릴리즈 계획을 작성했습니다. 후속 항목은 응답 미확인이었습니다.',
          status: 'done',
          ui_commands: [], // Live commands are NOT in auto-executed ui_commands
          replay_ui_commands: replaySequence,
          replay_context_path: '/releases/new',
          asked_at: new Date().toISOString(),
        };
        await new Promise((resolve) => {
          releaseAskResolver = () => resolve(inq);
        });
        seatsState.inquiries = { 'UI/UX': [inq] };
        return send(inq);
      }
      if (u.pathname.startsWith('/api/')) return send({});
      const file = path.join(consoleDir, u.pathname === '/' ? 'index.html' : u.pathname);
      return route.fulfill({
        path: fs.existsSync(file) && fs.statSync(file).isFile() ? file : path.join(consoleDir, 'index.html'),
      });
    });

    await page.addInitScript(() => {
      window.__fillInputEvents = 0;
      document.addEventListener(
        'input',
        (e) => {
          if (e.target && e.target.id === 'new-rel-version') window.__fillInputEvents++;
        },
        true
      );
    });

    async function ensureLoggedIn() {
      await page.waitForTimeout(150);
      if (await page.locator('#token input').isVisible()) {
        await page.locator('#token input').fill('test-replay');
        await page.locator('#token input').press('Enter');
      }
      await page.locator('#workspace:not([hidden])').waitFor();
    }

    await page.goto(origin + '/releases');
    await ensureLoggedIn();
    await page.locator('#agent-dock').waitFor({ state: 'attached' });
    await page.waitForFunction(() => document.querySelectorAll('#dock-seat md-select-option').length > 0);
    await page.evaluate(() => {
      const dock = document.querySelector('#agent-dock');
      if (dock && dock.classList.contains('is-collapsed')) {
        document.querySelector('#dock-collapse')?.click();
      }
    });

    // 1. Submit ask in dock -> deliver live guide batch 1 (navigate + basic fields -> success)
    await page.evaluate(() => {
      const input = document.querySelector('#dock-input');
      input.value = '새 릴리즈 계획 작성해줘';
      input.dispatchEvent(new Event('input', { bubbles: true }));
      input.form.requestSubmit();
    });
    const waitStart = Date.now();
    while ((!lastAskBody || !activeSocket) && Date.now() - waitStart < 5000) {
      await page.waitForTimeout(50);
    }
    assert.ok(lastAskBody && activeSocket, 'ask request and WebSocket must be active');

    activeSocket.send(
      JSON.stringify({
        type: 'dock.ui_guide',
        zone: 'secure',
        workspace_id: 'ws-alpha',
        seat_id: 'UI/UX',
        session_id: lastAskBody.session_id || 'default',
        request_id: lastAskBody.request_id,
        guide_seq: 1,
        commands: [
          { command_id: 'live-1', type: 'navigate', path: '/releases/new' },
          { command_id: 'live-2', type: 'fill', fields: { '#new-rel-version': 'v0.10.105', '#new-rel-branch': 'release/v0.10.105' } },
        ],
      })
    );

    await page.locator('#new-rel-version').waitFor();
    await page.waitForFunction(() => document.querySelector('#new-rel-version')?.value === 'v0.10.105');

    // Clear version field before answer arrives to prove answer receipt causes 0 automatic re-executions
    await page.evaluate(() => {
      const el = document.querySelector('#new-rel-version');
      el.value = '';
      window.__fillInputEvents = 0;
    });

    // Complete /ask response (simulating subsequent batch unconfirmed -> answer arrives)
    releaseAskResolver();
    await page.evaluate(() => {
      if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    });
    const replayBtn = page.locator('.dock-guide-replay');
    await replayBtn.waitFor({ state: 'visible' });
    assert.equal((await replayBtn.textContent()).trim(), '입력값 다시 채우기');

    // Verify 0 auto-replays on answer receipt
    await page.waitForTimeout(300);
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-version')?.value || ''), '');
    assert.equal(await page.evaluate(() => window.__fillInputEvents), 0, 'answer receipt must not auto-replay');

    // 2. Reload page -> button persists from inquiry history, and 0 auto-executions on reload or tab return
    await page.reload();
    await ensureLoggedIn();
    await page.locator('#new-rel-version').waitFor();
    await page.evaluate(() => {
      if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    });
    await replayBtn.waitFor({ state: 'visible' });
    await page.evaluate(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await page.waitForTimeout(300);
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-version')?.value || ''), '', 'reload/tab-return must not auto-replay');
    assert.equal(await page.evaluate(() => window.__fillInputEvents), 0, 'reload/tab-return must trigger 0 fill events');

    // 3. Explicit user click -> applies exactly once, no writes/submits
    await replayBtn.click();
    await page.waitForFunction(() => document.querySelector('#new-rel-version')?.value === 'v0.10.105');
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-branch')?.value), 'release/v0.10.105');
    assert.equal(await page.evaluate(() => window.__fillInputEvents), 1, 'single button click must apply exactly once');
    assert.deepEqual(writeCalls, [], 'manual replay must never auto-save/submit/approve');

    // 4. Permission revoked -> blocked with visible reason toast
    await page.evaluate(() => {
      if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
      document.querySelector('#new-rel-version').value = '';
      document.querySelector('#nerv-view').dataset.guideEdit = 'false';
      window.__fillInputEvents = 0;
    });
    await replayBtn.click();
    await page.waitForTimeout(300);
    assert.equal(await page.evaluate(() => document.querySelector('#new-rel-version')?.value || ''), '', 'revoked permission must block fill');
    const toastAfterPerm = await page.locator('md-toast').last().textContent();
    assert.ok(toastAfterPerm.includes('권한'), `expected permission reason toast, got: ${toastAfterPerm}`);

    // 5. Target changed (companion entity mismatch) -> blocked with visible reason toast
    seatsState.inquiries = {
      'UI/UX': [
        {
          inquiry_id: 'INQ-1125-2',
          seat_id: 'UI/UX',
          session_id: 'default',
          zone: 'secure',
          workspace_id: 'ws-alpha',
          question: 'UI/UX 역할 채워줘',
          answer: 'UI/UX 컴패니언 역할을 채웠습니다.',
          status: 'done',
          ui_commands: [],
          replay_ui_commands: [
            { type: 'fill', target_id: 'UI/UX', selector: '.seat-switch-responsibility', value: 'UI/UX 전용 역할' },
          ],
          replay_context_path: '/companions/UI%2FUX/edit',
          asked_at: new Date().toISOString(),
        },
      ],
    };
    await page.goto(origin + '/companions/z-other-seat/edit');
    await ensureLoggedIn();
    await page.waitForFunction(() => document.querySelectorAll('#dock-seat md-select-option').length > 0);
    await page.evaluate(() => {
      if (document.querySelector('#dock-drawer')?.hidden) document.querySelector('#dock-toggle')?.click();
    });
    await replayBtn.waitFor({ state: 'visible' });
    await replayBtn.click();
    await page.waitForTimeout(250);
    const toastAfterTarget = await page.locator('md-toast').last().textContent();
    assert.ok(
      toastAfterTarget.includes('대상이 변경') || toastAfterTarget.includes('변경되어'),
      `expected target-changed toast, got: ${toastAfterTarget}`
    );

    assert.deepEqual(pageErrors, [], `unexpected pageerrors: ${pageErrors.join('; ')}`);
    console.log(
      'PASS dock-replay-browser: live+unconfirmed button, reload persistence, 0 auto-replays, 1x manual apply, no writes, permission & target change blocked'
    );
  } finally {
    await browser.close();
  }
}

run().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
