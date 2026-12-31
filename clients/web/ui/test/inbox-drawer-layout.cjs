#!/usr/bin/env node
'use strict';

// CASE-NERV-784: Real Chromium Playwright E2E verifying:
// 1. Topbar #inbox-drawer-toggle button height matches adjacent md-outlined-select (#zone) on desktop & mobile.
// 2. Opening #inbox-drawer on desktop renders .inbox-option-detail .field ("예상 결과" / "검토 위험")
//    with full readable width (>= 180px) instead of crushing to 1 character per line.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');

const uiRoot = path.resolve(__dirname, '..');
const buildRoot = path.join(uiRoot, 'build', 'console');
const ORIGIN = 'http://127.0.0.1:18084';

function resolveStaticAsset(pathname) {
  let rel = pathname === '/' ? '/index.html' : pathname;
  let candidate = path.join(buildRoot, rel);
  if (fs.existsSync(candidate) && fs.statSync(candidate).isFile()) return candidate;
  return path.join(buildRoot, 'index.html');
}

async function main() {
  if (!fs.existsSync(path.join(buildRoot, 'index.html'))) {
    throw new Error(`Console build not found at ${buildRoot}. Run ./gradlew assembleConsole first.`);
  }

  const browser = await chromium.launch({headless: true});
  try {
    const page = await browser.newPage({locale:'ko-KR',viewport: {width: 1440, height: 900}});
    page.setDefaultTimeout(10000);
    const pageErrors = [];
    const repairRequests = [];
    let repairConflicts = 0;
    let repairFixture = false;
    page.on('pageerror', err => pageErrors.push(err.message));

    await page.routeWebSocket('**/api/stream?*', ws => {
      ws.onMessage(() => ws.send(JSON.stringify({type: 'stream.ready', zone: 'secure', cursors: {}})));
    });

    await page.route('**/*', async route => {
      const req = route.request();
      const url = new URL(req.url());
      if (url.origin !== ORIGIN) return route.abort();

      if (url.pathname === '/auth/options') return route.fulfill({json: {}});
      if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'test-784'}});
      if (url.pathname === '/api/health') {
        return route.fulfill({json: {ok: true, node_id: 'nerv-local', role: 'primary', setup_required: false}});
      }
      if (url.pathname === '/api/menus') {
        return route.fulfill({
          json: {
            workspace: {workspace_id: 'nerv', name: 'nerv', role: 'admin'},
            workspaces: [
              {workspace_id: 'nerv', name: 'nerv', role: 'admin'},
              {workspace_id: 'demo', name: 'demo', role: 'admin'},
            ],
            can_operate: true,
            manager: true,
            zone: 'secure',
            zones: ['secure', 'open'],
            menus: [
              {id: 'inbox', title: '결정 수신함', path: '/inbox', script: '/inbox/inbox.nocache.js', badge: 1},
              {id: 'cases', title: '케이스', path: '/cases', script: '/cases/cases.nocache.js', badge: 0},
            ],
          },
        });
      }
      if (repairFixture && url.pathname === '/api/decisions/resolve') {
        const body = route.request().postDataJSON();
        if (!repairConflicts) {
          repairConflicts++;
          return route.fulfill({status:409, json:{error:'case changed'}});
        }
        repairRequests.push(body);
        return route.fulfill({json:{resolved:true, decision_id:body.decision_id, repair_accepted:true, assigned_seat:'UI/UX'}});
      }
      if (repairFixture && url.pathname === '/api/inbox') {
        const base = {kind:'agent_clarify',risk_tier:'low',case_id:'CASE-426',headline:'수정 요청',tried_and_evidence:['console-build']};
        const items = repairRequests.length ? [] : [
          {...base,decision_id:'dec_answer',options:[{option_id:'answer_1',label:'UI/UX에 수정 배정',expected_outcome:'현재 에이전트 호출에 답변'}]},
          {...base,decision_id:'dec_repair',repair:{target_seat:'UI/UX',execution_type:'execute'},approve_options:['assign_repair'],
            options:[{option_id:'assign_repair',label:'UI/UX에 수정 배정',expected_outcome:'Release QA 독립 검증'}]}
        ];
        return route.fulfill({json:{zone:'secure',snapshot_token:'snap-426',items,decision_contexts:{},remote_requests:[],org_proposals:[]}});
      }
      if (url.pathname === '/api/inbox') {
        return route.fulfill({
          json: {
            zone: 'secure',
            snapshot_token: 'snap-784-1',
            items: [
              {
                decision_id: 'dec-784-1',
                case_id: 'CASE-784',
                kind: 'case_proposal',
                risk_tier: 'low',
                headline: '결재 드로어 레이아웃 검증 카드',
                summary: '좁은 드로어 폭에서도 예상 결과가 한 줄에 한 글자씩 깨지지 않아야 합니다.',
                options: [
                  {
                    option_id: 'admit_case',
                    label: '(권장) 제안된 케이스 생성 확인',
                    expected_outcome: 'CASE-784 케이스를 개설하고 연결 이슈 1건 조사를 시작합니다',
                    risk: '실제 코드 변경 전 별도 실행 계획 승인 단계를 거칩니다',
                  },
                ],
              },
            ],
            decision_contexts: {},
            remote_requests: [],
            org_proposals: [],
          },
        });
      }
      if (url.pathname === '/api/cases') {
        return route.fulfill({json: {zone: 'secure', cases: [], issues: []}});
      }
      if (url.pathname === '/api/seats') {
        return route.fulfill({
          json: {
            seats: {operator: {seat_id: 'operator', display_name: 'Operator'}},
            private_session: 'priv-nerv',
            preferred_sessions: {operator: 'ws-nerv'},
            active_runs: [],
            inquiries: {operator: []},
          },
        });
      }
      if (url.pathname.startsWith('/api/')) {
        return route.fulfill({json: {}});
      }
      return route.fulfill({path: resolveStaticAsset(url.pathname)});
    });

    await page.goto(`${ORIGIN}/cases`, {waitUntil: 'domcontentloaded'});
    await page.locator('#token input').fill('test-token-784');
    await page.locator('#token input').press('Enter');
    const toggle = page.locator('#inbox-drawer-toggle');
    await toggle.waitFor({state: 'visible', timeout: 10000});
    const toolbarSelect = page.locator('header.toolbar md-outlined-select:not([hidden])').first();
    await toolbarSelect.waitFor({state: 'visible', timeout: 10000});

    // 1. Desktop button height aligns with adjacent md-outlined-select and #bg-ops-toggle (CASE-NERV-831, standardized to 44px --nerv-ctrl-touch in CASE-NERV-1395)
    const desktopMetrics = await page.evaluate(() => {
      const btn = document.getElementById('inbox-drawer-toggle');
      const bgBtn = document.getElementById('bg-ops-toggle');
      const sel = document.querySelector('header.toolbar md-outlined-select:not([hidden])');
      const wasBgHidden = bgBtn ? bgBtn.hidden : true;
      if (bgBtn) bgBtn.hidden = false;
      const bgOpsHeight = bgBtn ? Math.round(bgBtn.getBoundingClientRect().height) : 0;
      if (bgBtn) bgBtn.hidden = wasBgHidden;
      return {
        btnHeight: Math.round(btn.getBoundingClientRect().height),
        bgOpsHeight,
        selHeight: Math.round(sel.getBoundingClientRect().height),
        selId: sel.id,
      };
    });
    assert.ok(
      desktopMetrics.btnHeight >= 44,
      `#inbox-drawer-toggle desktop height must be >= 44px, got ${desktopMetrics.btnHeight}px`
    );
    assert.ok(
      Math.abs(desktopMetrics.btnHeight - desktopMetrics.selHeight) <= 6,
      `#inbox-drawer-toggle (${desktopMetrics.btnHeight}px) must align with #${desktopMetrics.selId} (${desktopMetrics.selHeight}px)`
    );
    assert.ok(
      Math.abs(desktopMetrics.bgOpsHeight - desktopMetrics.btnHeight) <= 2,
      `#bg-ops-toggle (${desktopMetrics.bgOpsHeight}px) must match #inbox-drawer-toggle (${desktopMetrics.btnHeight}px) on desktop`
    );

    // 2. Open #inbox-drawer and verify standardized data-* attributes + readable field width
    await toggle.click();
    await page.locator('#inbox-drawer:not([hidden])').waitFor({state: 'visible'});
    const drawerCard = page.locator('#inbox-drawer-body .inbox-card[data-inbox-surface="drawer"]').first();
    await drawerCard.waitFor({state: 'visible', timeout: 8000});
    assert.equal(await drawerCard.getAttribute('data-decision-kind'), 'case_proposal');
    assert.equal(await drawerCard.getAttribute('data-risk-tier'), 'low');
    await page.locator('#inbox-drawer-body').getByText('결재 드로어 레이아웃 검증 카드', {exact: false}).waitFor({timeout: 8000});

    const detailsToggle = page.locator('#inbox-drawer-body details.inbox-drawer-details > summary').first();
    if (await detailsToggle.isVisible({timeout: 1500}).catch(() => false)) {
      await detailsToggle.click();
    }
    const outcomeText = page.locator('#inbox-drawer-body .inbox-option-detail .field').first();
    await outcomeText.waitFor({state: 'visible', timeout: 6000});

    const fieldMetrics = await page.evaluate(() => {
      const fields = Array.from(document.querySelectorAll('#inbox-drawer .inbox-option-detail .field'));
      return fields.map(f => {
        const val = f.lastElementChild;
        const rect = val ? val.getBoundingClientRect() : {width: 0, height: 0};
        return {
          text: val ? val.textContent.trim() : '',
          width: Math.round(rect.width),
          height: Math.round(rect.height),
        };
      });
    });
    assert.ok(fieldMetrics.length > 0, 'Expected at least one .inbox-option-detail .field inside #inbox-drawer');
    for (const m of fieldMetrics) {
      assert.ok(
        m.width >= 180,
        `Drawer option field value ("${m.text}") must have readable width >= 180px (not 1-char column), got ${m.width}px`
      );
      assert.ok(
        m.height <= 120,
        `Drawer option field value ("${m.text}") must not wrap into 1-char vertical tower, got height ${m.height}px`
      );
    }

    // 3. Mobile viewport check: toggle height >= 40px, #bg-ops-toggle parity (<= 2px), and no horizontal overflow
    await page.setViewportSize({width: 390, height: 844});
    await page.waitForTimeout(150);
    const mobileMetrics = await page.evaluate(() => {
      const btn = document.getElementById('inbox-drawer-toggle');
      const bgBtn = document.getElementById('bg-ops-toggle');
      const wasBgHidden = bgBtn ? bgBtn.hidden : true;
      if (bgBtn) bgBtn.hidden = false;
      const bgOpsHeight = bgBtn ? Math.round(bgBtn.getBoundingClientRect().height) : 0;
      if (bgBtn) bgBtn.hidden = wasBgHidden;
      return {
        btnHeight: Math.round(btn.getBoundingClientRect().height),
        bgOpsHeight,
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
      };
    });
    assert.ok(
      mobileMetrics.btnHeight >= 40,
      `#inbox-drawer-toggle mobile height must be >= 40px, got ${mobileMetrics.btnHeight}px`
    );
    assert.ok(
      Math.abs(mobileMetrics.bgOpsHeight - mobileMetrics.btnHeight) <= 2,
      `#bg-ops-toggle (${mobileMetrics.bgOpsHeight}px) must match #inbox-drawer-toggle (${mobileMetrics.btnHeight}px) on mobile`
    );
    assert.ok(
      mobileMetrics.scrollWidth <= mobileMetrics.innerWidth + 2,
      `Mobile viewport must have no horizontal overflow (${mobileMetrics.scrollWidth} > ${mobileMetrics.innerWidth})`
    );

    // 4. CASE-NERV-809: Full /inbox page at narrow desktop (1024px with dock open), tablet (720px), and mobile (375px)
    //    must keep .inbox-option-detail .field strong wide & readable (never 1-char vertical tower).
    await page.setViewportSize({width: 1024, height: 840});
    await page.locator('#inbox-drawer-open-full').click();
    const pageCard = page.locator('#nerv-view .inbox-card[data-inbox-surface="page"]').first();
    await pageCard.waitFor({state: 'visible', timeout: 8000});
    assert.equal(await pageCard.getAttribute('data-decision-kind'), 'case_proposal');
    const pageOpt = pageCard.locator('.inbox-option-row[data-option-key="admit_case"]').first();
    await pageOpt.waitFor({state: 'visible', timeout: 6000});
    assert.ok(await pageOpt.getAttribute('data-option-variant'), 'page option row must declare data-option-variant');
    await page.locator('#nerv-view .inbox-option-detail .field strong').first().waitFor({state: 'visible', timeout: 8000});

    const dockToggle = page.locator('#dock-toggle');
    if (await dockToggle.isVisible({timeout: 1500}).catch(() => false)) {
      await dockToggle.click();
      await page.waitForTimeout(200);
    }

    const inboxViewports = [
      {label: 'desktop-1024-dock-open', width: 1024, height: 840},
      {label: 'tablet-720', width: 720, height: 840},
      {label: 'mobile-375', width: 375, height: 812},
    ];
    for (const vp of inboxViewports) {
      await page.setViewportSize({width: vp.width, height: vp.height});
      await page.waitForTimeout(150);
      const pageFields = await page.evaluate(() => {
        const nodes = Array.from(document.querySelectorAll('#nerv-view .inbox-option-detail .field strong'));
        return nodes.map(el => {
          const r = el.getBoundingClientRect();
          const cs = getComputedStyle(el);
          return {
            text: el.textContent.trim(),
            width: Math.round(r.width),
            height: Math.round(r.height),
            wordBreak: cs.wordBreak,
          };
        });
      });
      assert.ok(pageFields.length > 0, `Expected .inbox-option-detail .field strong on /inbox (${vp.label})`);
      for (const f of pageFields) {
        assert.ok(
          f.width >= 160,
          `/inbox (${vp.label}) field "${f.text}" must have readable width >= 160px, got ${f.width}px`
        );
        assert.ok(
          f.height <= 120,
          `/inbox (${vp.label}) field "${f.text}" must not wrap into 1-char vertical column, got height ${f.height}px`
        );
        assert.equal(f.wordBreak, 'keep-all', `/inbox (${vp.label}) field must use word-break: keep-all`);
      }
    }

    assert.deepEqual(pageErrors, [], `Unexpected pageerrors: ${pageErrors.join('; ')}`);

    // CASE-NERV-970: Keyboard focus trap on mobile 360px modal & non-modal entry on desktop 1440px
    await page.setViewportSize({width: 360, height: 850});
    await page.waitForTimeout(150);
    await toggle.focus();
    await page.keyboard.press('Enter');
    await page.locator('#inbox-drawer.is-open').waitFor({state: 'visible', timeout: 5000});
    assert.equal(await page.locator('#inbox-drawer').getAttribute('role'), 'dialog');
    assert.equal(await page.locator('#inbox-drawer').getAttribute('aria-modal'), 'true');
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab');
      const inside = await page.evaluate(() => {
        const d = document.getElementById('inbox-drawer');
        return Boolean(d && d.contains(document.activeElement));
      });
      assert.equal(inside, true, `mobile modal Tab #${i + 1} must stay inside #inbox-drawer`);
    }
    await page.keyboard.press('Escape');
    await page.locator('#inbox-drawer').waitFor({state: 'hidden', timeout: 5000});
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'inbox-drawer-toggle');

    await page.setViewportSize({width: 1440, height: 850});
    await page.waitForTimeout(150);
    await toggle.focus();
    await page.keyboard.press('Enter');
    await page.locator('#inbox-drawer.is-open').waitFor({state: 'visible', timeout: 5000});
    assert.equal(await page.locator('#inbox-drawer').getAttribute('role'), 'complementary');
    const desktopEntered = await page.evaluate(() => {
      const d = document.getElementById('inbox-drawer');
      return Boolean(d && d.contains(document.activeElement));
    });
    assert.equal(desktopEntered, true, 'desktop non-modal drawer should allow immediate keyboard entry');
    await page.keyboard.press('Escape');
    await page.locator('#inbox-drawer').waitFor({state: 'hidden', timeout: 5000});
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'inbox-drawer-toggle');

    repairFixture = true;
    await page.locator('#railNav .dest[href="/inbox"]').click();
    const answer = page.locator('#nerv-view [data-option-key="answer_1"]');
    await answer.getByText('답변만 전달하며 담당자는 변경되지 않습니다.').waitFor();
    const repair = page.locator('#nerv-view [data-option-key="assign_repair"]');
    await repair.getByText('Release QA 독립 검증').waitFor();
    await repair.getByText('UI/UX에 수정 배정', {exact:true}).click();
    await page.locator('#apply').click();
    await page.getByText(/현재 담당자와 상태를 확인한 뒤 배정 요청을 다시 검토하세요/).first().waitFor({timeout:5000});
    assert.equal(repairConflicts, 1);
    assert.equal(repairRequests.length, 0);
    await repair.getByText('UI/UX에 수정 배정', {exact:true}).click();
    await page.locator('#apply').evaluate(btn => {btn.click(); btn.click();});
    await page.getByText(/UI\/UX에 수정 작업을 배정하고 실행 요청을 접수했습니다/).first().waitFor();
    await page.reload();
    await page.locator('#token input').fill('test-token-784');
    await page.locator('#token input').press('Enter');
    await page.locator('#inbox-drawer-toggle').waitFor();
    assert.equal(await repair.count(), 0);
    assert.deepEqual(repairRequests.map(x => [x.case_id,x.decision_id,x.option,x.snapshot_token,x.seat_id]),
      [['CASE-426','dec_repair','assign_repair','snap-426',undefined]]);
    console.log('PASS CASE-NERV-1146: reply only, conflict guidance, explicit assignment, double click and reload');
    console.log('PASS CASE-NERV-784 / CASE-NERV-809 / CASE-NERV-970: inbox toggle height =', desktopMetrics, 'drawer fields =', fieldMetrics, 'mobile =', mobileMetrics);
  } finally {
    await browser.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
