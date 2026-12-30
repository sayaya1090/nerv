'use strict';

// Comprehensive Chromium Playwright E2E regression suite for NERV Web Console (CASE-NERV-783).
// Covers:
//   1. /inbox & #inbox-drawer lazy-load, filter chips, multi-item batch resolve (409 snapshot guard), dock mutual exclusion
//   2. /releases multi-active releases, deep-link, and /releases/new back-merge warning
//   3. Mobile viewports (360px, 375px, 430px): /agents swimboard visibility, /inbox single-column stack, zero horizontal overflow, #mobile-context-chip
//   4. #agent-dock live stream activity groups (running -> done), StageStrip/Facts/Turnbar, WS disconnect backoff reconnect
//   5. Keyboard shortcut conflict guard (Ctrl+C/Ctrl+A/Alt+1 in editable inputs) & Escape dismissal
//
// Run after `./gradlew assembleConsole`:
//   node clients/web/ui/test/e2e-console-regressions.cjs

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');

const consoleRoot = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:19283';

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
  if (targetPath) await page.goto(origin + targetPath);
  else await page.reload();
  const tokenInput = page.locator('#token input');
  if (await tokenInput.isVisible({timeout: 1500}).catch(() => false)) {
    await tokenInput.fill('nerv_sec_e2e_test_token');
    await tokenInput.press('Enter');
  }
  await page.locator('#workspace:not([hidden])').waitFor({timeout: 8000});
}

// ============================================================================
// Suite 1: /inbox & #inbox-drawer lazy-load, batch resolve (409 guard), mutual exclusion
// ============================================================================
async function testInboxDrawerAndBatchResolve(browser) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let snapshotSeq = 1;
  let items = [
    {
      decision_id: 'dec-low-1',
      case_id: 'CASE-801',
      zone: 'secure',
      kind: 'case_propose',
      risk_tier: 'low',
      headline: '저위험 케이스 제안 1',
      blocking_impact: '낮음',
      options: [
        {option_id: 'admit_case', label: '케이스 승인', expected_outcome: '케이스 생성', risk: '낮음'},
        {option_id: 'defer', label: '보류', expected_outcome: '대기 유지', risk: '없음'},
      ],
      approve_options: ['admit_case'],
      recommendation: 'admit_case',
      snapshot_token: 'snap-1',
    },
    {
      decision_id: 'dec-low-2',
      case_id: 'CASE-802',
      zone: 'secure',
      kind: 'case_proposal',
      risk_tier: 'low',
      headline: '저위험 케이스 제안 2',
      blocking_impact: '낮음',
      options: [
        {option_id: 'approve_case', label: '케이스 승인', expected_outcome: '케이스 생성', risk: '낮음'},
        {option_id: 'defer', label: '보류', expected_outcome: '대기 유지', risk: '없음'},
      ],
      approve_options: ['approve_case'],
      recommendation: 'approve_case',
      snapshot_token: 'snap-1',
    },
    {
      decision_id: 'dec-low-3',
      case_id: 'CASE-804',
      zone: 'secure',
      kind: 'case_proposal',
      risk_tier: 'low',
      headline: '저위험 케이스 제안 3',
      blocking_impact: '낮음',
      options: [
        {option_id: 'approve_case', label: '케이스 승인', expected_outcome: '케이스 생성', risk: '낮음'},
        {option_id: 'defer', label: '보류', expected_outcome: '대기 유지', risk: '없음'},
      ],
      approve_options: ['approve_case'],
      recommendation: 'approve_case',
      snapshot_token: 'snap-1',
    },
    {
      decision_id: 'dec-high-1',
      case_id: 'CASE-803',
      zone: 'secure',
      kind: 'deploy_approve',
      risk_tier: 'high',
      headline: '고위험 운영 배포 승인',
      blocking_impact: '운영 트래픽 반영',
      options: [
        {option_id: 'approve_deploy', label: '운영 배포 승인', expected_outcome: '운영 배포 잠금 해제', risk: '운영 영향'},
      ],
      approve_options: ['approve_deploy'],
      recommendation: 'approve_deploy',
      snapshot_token: 'snap-1',
    },
  ];
  const resolvedCalls = [];
  let conflictCount = 0;

  await page.routeWebSocket('**/api/stream?*', ws => {
    ws.onMessage(() => ws.send(JSON.stringify({type: 'stream.ready', zone: 'secure', cursors: {}})));
  });

  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-ticket'}});
    if (url.pathname === '/api/menus') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {workspace_id: 'nerv', name: 'NERV', role: 'admin'},
          workspaces: [{workspace_id: 'nerv', name: 'NERV'}],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/inbox') {
      const tok = `snap-${snapshotSeq}`;
      return route.fulfill({
        json: {
          zone: 'secure',
          snapshot_token: tok,
          items: items.map(it => ({...it, snapshot_token: tok})),
          remote_requests: [
            {
              id: 'ho-e2e-1',
              node: 'node-b',
              parent: 'CASE-800',
              seat: 'operator',
              project: 'nerv',
              prompt: '원격 보안 점검 요청',
              status: 'pending',
              zone: 'secure',
            },
          ],
          org_proposals: [],
        },
      });
    }
    if (url.pathname === '/api/decisions/resolve' || (url.pathname.startsWith('/api/decisions/') && url.pathname.endsWith('/resolve'))) {
      const body = req.postDataJSON() || {};
      const decId = body.decision_id || decodeURIComponent(url.pathname.split('/')[3] || '');
      const expectedTok = `snap-${snapshotSeq}`;
      if (!body.snapshot_token || body.snapshot_token !== expectedTok) {
        conflictCount++;
        return route.fulfill({status: 409, json: {error: 'inbox queue shifted since snapshot', snapshot_token: expectedTok}});
      }
      resolvedCalls.push({decId, token: body.snapshot_token, option: body.option || body.action});
      items = items.filter(it => it.decision_id !== decId);
      snapshotSeq++;
      const nextTok = `snap-${snapshotSeq}`;
      if (decId.startsWith('dec-retry-')) {
        const action = decId === 'dec-retry-ok'
          ? {rerun_dispatched:true, verification_case_id:'CASE-425'}
          : {action_error:'QA unavailable, retry after provisioning'};
        return route.fulfill({json:{resolved:true, decision_id:decId, next_snapshot_token:nextTok, ...action}});
      }
      return route.fulfill({json: {ok: true, resolved: true, decision_id: decId, snapshot_token: nextTok, next_snapshot_token: nextTok}});
    }
    if (url.pathname === '/api/cases') return route.fulfill({json: {zone: 'secure', cases: [], issues: []}});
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
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  // 1. Direct entry to /cases without visiting /inbox -> open #inbox-drawer (lazy load test, #708/#765)
  await loginTo(page, '/cases');
  const drawerToggle = page.locator('#inbox-drawer-toggle');
  await drawerToggle.waitFor({state: 'visible'});
  await drawerToggle.click();
  await page.locator('#inbox-drawer:not([hidden])').waitFor({state: 'visible'});
  await page.locator('#inbox-drawer-body').getByText('저위험 케이스 제안 1', {exact: false}).waitFor({timeout: 8000});
  await page.locator('#inbox-drawer-body .handoff-card[data-handoff="node-b/ho-e2e-1"]').waitFor({state: 'visible', timeout: 6000});
  await assertNoHorizontalOverflow(page, 'Suite1 desktop inbox-drawer open');

  // 2. Narrow viewport mutual exclusion (#707): opening #inbox-drawer collapses #agent-dock
  await page.setViewportSize({width: 900, height: 800});
  await page.locator('#inbox-drawer-close').click();
  await page.locator('#inbox-drawer[hidden]').waitFor({state: 'attached'});
  await page.locator('#dock-toggle').click();
  await page.locator('#dock-drawer:not([hidden])').waitFor({state: 'visible'});
  await drawerToggle.click();
  await page.locator('#inbox-drawer:not([hidden])').waitFor({state: 'visible'});
  await page.waitForFunction(() => document.querySelector('#dock-drawer')?.hidden === true);

  // 3. Dedicated /inbox page: filter chips + case_propose inline edit form + multi-item low-risk batch approve (0 x 409, #709/#734/#820)
  await page.setViewportSize({width: 1440, height: 900});
  await page.locator('#inbox-drawer-open-full').click();
  await page.locator('#nerv-view').getByText('저위험 케이스 제안 1', {exact: false}).waitFor({timeout: 8000});
  await page.locator('#nerv-view').getByText('고위험 운영 배포 승인', {exact: false}).waitFor({timeout: 6000});

  // #820 real-browser layout check for .case-proposal-edit-details & .case-proposal-edit-row
  if (await page.locator('#dock-drawer:not([hidden])').isVisible().catch(() => false)) {
    await page.locator('#dock-close, #dock-toggle').first().click();
    await page.waitForTimeout(250);
  }
  const propDetails = page.locator('#nerv-view .case-proposal-edit-details').first();
  await propDetails.waitFor({state: 'visible', timeout: 6000});
  await propDetails.locator('summary').evaluate(el => el.scrollIntoView({block: 'center'}));
  await propDetails.locator('summary').click();
  const editRowBox = await propDetails.locator('.case-proposal-edit-row').first().boundingBox();
  assert.ok(editRowBox && editRowBox.width > 120 && editRowBox.height > 24, `case-proposal-edit-row must render with valid geometry: ${JSON.stringify(editRowBox)}`);
  await assertNoHorizontalOverflow(page, 'Suite1 /inbox case-proposal-edit open');

  const selectAllBtn = page.locator('#inbox-batch-select-all');
  await selectAllBtn.waitFor({state: 'visible', timeout: 6000});
  await selectAllBtn.click();
  const approveBatchBtn = page.locator('#inbox-batch-approve-btn');
  await approveBatchBtn.waitFor({state: 'visible', timeout: 6000});
  await approveBatchBtn.click();
  const applyConfirm = page.locator('#confirm #apply');
  if (await applyConfirm.isVisible({timeout: 1000}).catch(() => false)) {
    await applyConfirm.click();
  }
  await page.waitForFunction(() => !(document.getElementById('nerv-view')?.textContent || '').includes('저위험 케이스 제안 3'), null, {timeout: 8000});
  assert.equal(conflictCount, 0, 'Batch resolve must not hit 409 Conflict across 3 sequential items');
  assert.equal(resolvedCalls.length, 3, 'All 3 low-risk items must be resolved (high-risk excluded)');
  assert.deepEqual(resolvedCalls.map(c => c.token), ['snap-1', 'snap-2', 'snap-3'], 'resolveBatch must chain next_snapshot_token across all 3 resolves');
  assert.ok(resolvedCalls.every(c => c.decId.startsWith('dec-low-')), 'Only low-risk items should be batch-resolved');

  for (const [suffix, message] of [['ok', /CASE-425/], ['error', /QA unavailable/]]) {
    const id = 'dec-retry-' + suffix;
    items.push({decision_id:id, zone:'secure', kind:'release_failure_triage', risk_tier:'medium',
      ref_id:'REL-425:post-release-retro', headline:'Retry verification',
      options:[{option_id:'rerun_milestone', label:'Retry', expected_outcome:'Verify again', risk:'medium'}],
      approve_options:['rerun_milestone']});
    await loginTo(page, '/inbox');
    await page.locator('#nerv-view [data-option-key="rerun_milestone"] .inbox-option-action > *').click();
    await applyConfirm.click();
    await page.locator('md-toast[open]').filter({hasText:message}).last().waitFor({state:'attached', timeout:6000});
    await loginTo(page, '/inbox');
    await page.locator('#nerv-view [data-option-key="approve_deploy"]').first().waitFor({state:'attached', timeout:6000});
    assert.equal(await page.locator('#nerv-view [data-option-key="rerun_milestone"]').count(), 0);
    assert.deepEqual(resolvedCalls.filter(c => c.decId === id).map(c => c.option), ['rerun_milestone']);
  }

  assert.deepEqual(pageErrors, [], `Suite 1 pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite 1: /inbox & #inbox-drawer lazy-load, mutual exclusion, and batch resolve');
}

// ============================================================================
// Suite 2: /releases multi-active releases & /releases/new back-merge warning
// ============================================================================
async function testReleasesMultiActiveAndPlanForm(browser) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  const projects = [
    {
      project_id: 'nerv-staging',
      name: 'nerv-staging', workspace_id: 'nerv', description: 'Staging environment',
      repo_id: 'nerv',
      default_branch: 'main',
      default_environment: 'staging',
      ci_connector: 'github-nerv',
      milestones: [
        {milestone_id: 'stg-ci', title: 'Staging CI', mode: 'manual', workflow: 'ci.yml', checklist: ['기존 점검 1']},
        {milestone_id: 'qa', title: 'QA', mode: 'agent_auto', owner_seat: 'qa-b', checklist: ['verify']},
        {milestone_id: 'old', title: 'Old', mode: 'agent_auto', owner_seat: 'retired', checklist: ['verify']},
      ],
    },
    {project_id: 'nerv-prod', name: 'nerv-prod', repo_id: 'nerv', default_branch: 'main', default_environment: 'production', upstream_targets: ['nerv-staging'], ci_connector: 'github-nerv'},
  ];
  const releases = [
    {
      release: {
        release_id: 'REL-2026.12.25-v0.10.90',
        version: 'v0.10.90',
        title: 'NERV v0.10.90',
        state: 'planning',
        project_id: 'nerv-staging',
        target_ids: ['nerv-staging', 'nerv-prod'],
        target_repo_id: 'nerv',
        release_branch: 'release/v0.10.90',
        base_branch: 'main',
        stage_states: {},
        stage_upstreams: {'nerv-prod': ['nerv-staging']},
        deployment: {environment: 'staging', candidate_sha: '2222222222222222222222222222222222222222', rollback_ref: 'v0.10.89'},
        test_schedule: [
          {milestone_id:'out-of-band-deploy', stage_id:'nerv-staging', title:'Independent deployment', status:'blocked', mode:'agent_auto', verification_case_id:'CASE-393', verification_hold:{missing:['chk-1','chk-3'], reason:'runner access', needed:'Actions job',owner:'Release QA',resume:'resume CASE-393'}},
          {milestone_id: 'stg-ci', stage_id: 'nerv-staging', title: 'Staging CI', status: 'failed', mode: 'agent_auto', verification_case_id: 'CASE-359', verification_recovery: '재시도 소진 · 09:04 UTC · /cases/CASE-359'},
          {milestone_id: 'prod-smoke', stage_id: 'nerv-prod', title: 'Prod Smoke', status: 'pending'},
          {milestone_id:'post-release-retro', stage_id:'nerv-staging', title:'Retro', mode:'agent_auto', status:'running', verification_case_id:'CASE-425'},
        ],
      },
      readiness: {ready: false, milestones_passed: 0, milestones_total: 2, blockers: ['Staging CI running']},
      stage_readiness: {
        'nerv-staging': {ready: false, milestones_passed: 0, milestones_total: 1, blockers: ['Staging CI running']},
        'nerv-prod': {ready: false, milestones_passed: 0, milestones_total: 1, blockers: ['Prod Smoke pending']},
      },
    },
    {
      release: {
        release_id: 'REL-2026.12.25-v0.10.89',
        version: 'v0.10.89',
        title: 'NERV v0.10.89',
        state: 'testing',
        project_id: 'nerv-staging',
        target_ids: ['nerv-staging', 'nerv-prod'],
        target_repo_id: 'nerv',
        release_branch: 'release/v0.10.89',
        base_branch: 'main',
        stage_states: {'nerv-staging': 'released'},
        stage_upstreams: {'nerv-prod': ['nerv-staging']},
        deployment: {environment: 'staging', candidate_sha: '1111111111111111111111111111111111111111', rollback_ref: 'v0.10.88'},
        test_schedule: [
          {milestone_id: 'stg-ci', stage_id: 'nerv-staging', title: 'Staging CI', status: 'passed'},
          {milestone_id: 'prod-smoke', stage_id: 'nerv-prod', title: 'Prod Smoke', mode: 'agent_auto', status: 'passed', completion_kind: 'manual', completion_actor: 'qa-operator', completion_reason: 'maintenance window', remaining_todos: 3, remaining_checks: 4},
        ],
      },
      deploy_approval_requested: true,
      deploy_approval_approved: true,
      predecessor_gap: {
        predecessor_release_id: 'REL-2026.12.25-v0.10.88',
        predecessor_version: 'v0.10.88',
        predecessor_branch: 'release/v0.10.88',
        target_branch: 'release/v0.10.89',
        missing_commits: 3,
      },
      readiness: {ready: true, milestones_passed: 2, milestones_total: 2, blockers: []},
      stage_readiness: {
        'nerv-staging': {ready: true, milestones_passed: 1, milestones_total: 1, blockers: []},
        'nerv-prod': {ready: true, milestones_passed: 1, milestones_total: 1, blockers: []},
      },
    },
  ];

  let releaseRows = releases;
  let plannedBody = null;
  let mergePredecessorReq = null;
  let waiverMode = 'reject', savedWaivers = 0;
  const waiverPosts = [];
  // A background GET issued before the POST commits can arrive afterwards.
  // Correlate by request identity and the completed POST, never by expected status.
  const readbackGeneration = new WeakMap();
  let completedWaiverPost = 0;
  let decision;
  const waiverStages = [];
  let releaseWaiverPost;
  const pendingWaiver = new Promise(resolve => {releaseWaiverPost = resolve;});
  let releaseReadback;
  const pendingReadback = new Promise(resolve => {releaseReadback = resolve;});

  await page.routeWebSocket('**/api/stream?*', ws => {
    ws.onMessage(() => ws.send(JSON.stringify({type: 'stream.ready', zone: 'secure', cursors: {}})));
  });

  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-ticket'}});
    if (url.pathname === '/api/menus') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {workspace_id: 'nerv', name: 'NERV', role: 'admin'},
          workspaces: [{workspace_id: 'nerv', name: 'NERV'}],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/releases/' + firstId + '/request-waive') {
      assert.equal(req.method(), 'POST');
      assert.equal(req.postDataJSON().decision_id, undefined);
      const {milestone_id, reason} = req.postDataJSON();
      assert.equal(reason, 'isolated drill');
      assert.equal(milestone_id, 'out-of-band-deploy');
      decision = {decision_id:'dec_waive_' + firstId + '_' + milestone_id, case_id:'', kind:'milestone_waive', zone:'secure',
        risk_tier:'high', ref_id:firstId + ':' + milestone_id, headline:'Independent deployment waiver',
        tried_and_evidence:[reason], approve_options:['approve_waive'],
        options:[{option_id:'approve_waive',label:'Approve once'}]};
      waiverStages.push('request');
      return route.fulfill({json:{requested:true,release_id:firstId,milestone_id,decision_id:decision.decision_id}});
    }
    if (url.pathname === '/api/inbox') {
      return route.fulfill({json:{zone:'secure',snapshot_token:'snap-waiver',items:decision ? [decision] : []}});
    }
    if (url.pathname === '/api/decisions/evidence') {
      assert.equal(req.postDataJSON().decision_id, decision.decision_id);
      waiverStages.push('evidence');
      return route.fulfill({json:{evidence_token:'test-receipt'}});
    }
    if (url.pathname === '/api/decisions/resolve') {
      const body = req.postDataJSON();
      assert.equal(body.option, 'approve_waive');
      assert.equal(body.snapshot_token, 'snap-waiver');
      assert.equal(body.decision_id, decision.decision_id);
      assert.ok(body.evidence_token === 'test-receipt');
      waiverStages.push('resolve');
      releases[0].approved_waive_decisions = {'out-of-band-deploy':decision.decision_id};
      decision = null;
      return route.fulfill({json:{resolved:true,decision_id:body.decision_id}});
    }
    if (url.pathname === '/api/releases/' + releases[0].release.release_id + '/milestones/out-of-band-deploy' && req.method() === 'POST') {
      const body = req.postDataJSON();
      waiverPosts.push(body);
      if (savedWaivers) return route.fulfill({status:409, json:{error:'already consumed'}});
      assert.equal(body.waive_decision_id, releases[0].approved_waive_decisions['out-of-band-deploy']);
      if (waiverMode === 'reject') return route.fulfill({status: 403, json: {error:'sensitive-test-marker'}});
      if (waiverMode === 'offline') return route.abort('failed');
      if (waiverMode === 'save') {
        await pendingWaiver;
        savedWaivers++;
        Object.assign(releases[0].release.test_schedule[0], {status:'waived', completion_kind:'waived',
          completion_reason:body.add_comment, waive_decision_id:body.waive_decision_id});
        delete releases[0].approved_waive_decisions;
      }
      completedWaiverPost = waiverPosts.length;
      return route.fulfill({json:{updated:true,release:releases[0].release}});
    }
    const rows = releaseRows.filter(row => url.pathname === '/api/releases/' + row.release.release_id);
    if ((url.pathname === '/api/releases' || rows.length) && req.method() === 'GET') {
      readbackGeneration.set(req, completedWaiverPost);
      if (savedWaivers) await pendingReadback;
      return route.fulfill({
        json: {
          zone: 'secure',
          projects,
          verification_seats: [
            {seat_id: 'qa-a', zone: 'secure', workspace_ids: ['nerv']},
            {seat_id: 'qa-b', zone: 'secure', workspace_ids: ['nerv']},
            {seat_id: 'outside', zone: 'secure', workspace_ids: ['other']},
            {seat_id: 'public', zone: 'open', workspace_ids: ['nerv']},
          ],
          releases: rows.length ? rows : releaseRows,
          connector_ci: releaseRows.map(({release}) => ({
            connector: release.release_id, repo: 'nerv', branch: release.release_branch,
            candidate_sha: release.deployment.candidate_sha, overall_status: 'passed',
          })),
          cases: [],
          issues: [],
          feedbacks: [],
          today: '2026-12-25',
          next_release_id: 'REL-2026.12.25-v0.10.91',
          next_version: 'v0.10.91',
          can_operate_workspace_release: true,
          can_plan_workspace_release: true,
          unmerged_backmerge_warnings: [
            {
              release_id: 'REL-2026.12.25-v0.10.89',
              version: 'v0.10.89',
              repo_id: 'nerv',
              release_branch: 'release/v0.10.89',
              base_branch: 'main',
              suggested_base_branch: 'release/v0.10.89',
              message: '직전 릴리즈 v0.10.89 (release/v0.10.89)이(가) main에 아직 백머지되지 않았습니다.',
            },
          ],
        },
      });
    }
    if (url.pathname === '/api/releases' && req.method() === 'POST') {
      plannedBody = req.postDataJSON();
      return route.fulfill({status: 201, json: {planned: true, release: plannedBody}});
    }
    if (url.pathname.endsWith('/releases/REL-2026.12.25-v0.10.89/merge-predecessor') && req.method() === 'POST') {
      mergePredecessorReq = req.postDataJSON();
      return route.fulfill({status: 200, json: {merged: true, predecessor_release_id: 'REL-2026.12.25-v0.10.88'}});
    }
    if (url.pathname === '/api/seats') {
      return route.fulfill({
        json: {
          seats: {operator: {seat_id: 'operator', display_name: 'Operator Long Display Name'}},
          private_session: 'priv-nerv-very-long-session-identifier-for-overflow-check',
          preferred_sessions: {operator: 'ws-nerv-very-long-session-identifier-for-overflow-check'},
          active_runs: [],
          inquiries: {operator: []},
        },
      });
    }
    if (url.pathname === '/api/cases') {
      return route.fulfill({
        json: {
          zone: 'secure',
          cases: [
            {case_id: 'CASE-M1', goal: '모바일 캐러셀 높이 동기화 테스트', state: 'cell_running', assigned_seat: 'operator'},
            {case_id: 'CASE-M2', goal: '완료된 케이스 샘플', state: 'verified', assigned_seat: 'operator'},
          ],
          issues: [],
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  // #959: even the ninth active version must be reachable without a stage picker.
  const firstId = releases[0].release.release_id;
  const chip = id => page.locator('#release-scope-bar [data-release-scope="' + id + '"]');
  async function checkScope(id) {
    await page.waitForURL(url => url.pathname === '/releases/' + id);
    await page.locator('.rel-pipe-detail-card-host', {hasText: id}).waitFor();
    await page.locator('[data-gate-release]:not([data-gate-release="' + id + '"])').first().waitFor({state:'detached'});
    assert.equal(await page.locator('.rel-pipe-cand-strip, .rel-pipe-cand-pill, .rel-pipe-history-select').count(), 0);
    assert.equal(await page.locator('[data-gate-release]:not([data-gate-release="' + id + '"])').count(), 0);
    await page.locator('[data-milestone-key^="' + id + ':"]').first().waitFor({state: 'attached'});
    assert.equal(await page.locator('[data-milestone-key]:not([data-milestone-key^="' + id + ':"])').count(), 0);
    await page.locator('.trace-graph [data-node-id="rel:' + id + '"]').first().waitFor({state: 'attached'});
    assert.equal(await page.locator('.trace-graph [data-node-id^="rel:"]').count(), 1);
    await page.locator('.is-release-scope-match').waitFor({state:'attached'});
    assert.equal(await page.locator('.is-release-scope-match').count(), 1);
    assert.ok((await page.locator('.is-release-scope-match').textContent()).includes(id));
  }
  for (const width of [1440, 375]) {
    await page.setViewportSize({width, height: 900});
    for (const count of [1, 2, 9]) {
      releaseRows = releases.slice(0, count);
      while (releaseRows.length < count) {
        const row = structuredClone(releases[0]);
        const version = 'v0.10.' + (90 - releaseRows.length);
        Object.assign(row.release, {release_id: 'REL-' + version, version, release_branch: 'release/' + version,
          target_ids: ['nerv-staging']});
        row.release.deployment.candidate_sha = String(releaseRows.length + 1).repeat(40);
        releaseRows.push(row);
      }
      const lastId = releaseRows.at(-1).release.release_id;
      if (count === 9) {
        const archive = structuredClone(releases[0]);
        archive.archived = true;
        archive.release.release_id = 'REL-archive';
        archive.release.deployment.candidate_sha = 'a'.repeat(40);
        releaseRows.push(archive);
      }
      await loginTo(page, '/releases/' + firstId);
      await checkScope(firstId);
      await chip('all').click();
      await page.locator('md-filter-chip[data-release-scope="all"][selected]').waitFor();
      assert.equal(await page.locator('#release-scope-bar [data-release-scope]').count(), count + 1);
      assert.equal(await page.locator('.trace-graph [data-node-id^="rel:"]').count(), count);
      assert.equal(await page.locator('.is-release-scope-match').count(), 0);
      await chip(lastId).click();
      await checkScope(lastId);
      assert.equal(new URL(page.url()).pathname, '/releases/' + lastId);
      await assertNoHorizontalOverflow(page, 'release scope ' + width + '/' + count);
      if (count !== 9) continue;
      await page.locator('[data-node-id="st:nerv-prod"]').click();
      await page.locator('.rel-pipe-detail-empty').waitFor();
      assert.equal(await page.locator('.rel-pipe-detail-card-host').count(), 0);
      await loginTo(page);
      await checkScope(lastId);
      await page.goBack();
      await page.locator('md-filter-chip[data-release-scope="all"][selected]').waitFor();
      await loginTo(page);
      await page.locator('md-filter-chip[data-release-scope="all"][selected]').waitFor();
      await page.locator('#release-scope-archive-search input').fill('REL-archive');
      await page.locator('[data-archive-quick-id="REL-archive"]').click();
      await page.locator('#release-scope-archived-banner').waitFor();
      await checkScope('REL-archive');
      await chip('all').click();
      await chip(firstId).click();
      await checkScope(firstId);
      assert.equal(await page.locator('#release-scope-archived-banner').count(), 0);
    }
  }
  releaseRows = releases;
  await page.setViewportSize({width: 1440, height: 900});

  const milestone = 'out-of-band-deploy';
  // A manager can pin the evidence type before staging finishes. Neither
  // opening the card nor following its URL should unlock ordinary edits.
  const lockedGate = releases[0].release.test_schedule[0];
  const oldPolicy = releases[0].release.release_policy;
  releases[0].release.release_policy = {publication:{method:'git_push', workflow:'ship-orders.yml', target:'example/orders', evidence_host:'git.example.org', branch:'live'}};
  const originalStage = lockedGate.stage_id;
  const originalHold = lockedGate.verification_hold;
  lockedGate.stage_id = 'nerv-prod';
  for (const deepLink of [false, true]) {
    await loginTo(page, '/releases/' + firstId + (deepLink ? '?milestone=' + milestone : ''));
    if (!deepLink) {
      await page.locator('[data-milestone-key="' + firstId + ':' + milestone + '"] .ms-detail-open-btn').click();
    }
    const modal = page.locator('#ms-detail-modal[data-milestone-id="' + milestone + '"]');
    await modal.locator('.ms-modal-owner[disabled]').waitFor({state:'attached', timeout:8000});
    const form = modal.locator('details').filter({has:page.locator('[label="Publish run SHA-256"]')});
    await form.locator('summary').click({timeout:8000});
    await form.locator('md-outlined-text-field[label="ship-orders.yml SHA-256"]').waitFor({state:'visible'});
    assert.equal(await form.locator('md-outlined-button').count(), 1);
    assert.match(await modal.textContent(), /git\.example\.org\/example\/orders/);
    assert.doesNotMatch(await modal.textContent(), /console-demo-pages/);
    console.log('PASS locked stage: publication scope available, owner locked', deepLink ? 'URL' : 'card');
  }
  for (const count of [8, 0]) {
    releases[0].soak = {external:true, advisory:true, source:'script:metrics', stage_id:'nerv-staging',
      soak_milestone_id:'stg-ci', samples:count, ...(count ? {errors:0} : {gaps:['no_samples']})};
    await loginTo(page, '/releases/' + firstId + '?milestone=stg-ci');
    const section = page.locator('#ms-detail-modal [data-soak]');
    await section.waitFor({state:'visible'});
    const text = await section.textContent();
    assert.match(text, /script:metrics/);
    assert.match(text, count ? /8 \/ 0/ : /no_samples/);
    assert.doesNotMatch(text, /RSS|WebSocket|SSE|TLS/);
  }
  delete releases[0].soak;
  console.log('PASS external observation distinguishes no samples from zero errors');
  releases[0].release.release_policy = oldPolicy;
  lockedGate.stage_id = originalStage;
  // New plans show the recovery requirement without a publication toggle.
  lockedGate.recovery_only = true;
  lockedGate.checklist = [{id:'chk-1',label:'Restore drill'}, {id:'chk-2',label:'Backup access'}];
  delete lockedGate.verification_hold;
  await loginTo(page, '/releases/' + firstId);
  const recoveryCard = page.locator('[data-milestone-key="' + firstId + ':' + milestone + '"]');
  await recoveryCard.locator('[data-publication-kind="recovery_only"]').waitFor({state:'visible'});
  await recoveryCard.locator('.ms-detail-open-btn').click();
  const recoveryModal = page.locator('#ms-detail-modal');
  await recoveryModal.locator('[data-publication-kind="recovery_only"]').waitFor({state:'visible'});
  assert.equal(await recoveryModal.locator('[label="Publish run SHA-256"]').count(), 0);
  assert.match(await recoveryModal.textContent(), /Restore drill/);
  assert.match(await recoveryModal.textContent(), /Backup access/);
  console.log('PASS recovery_only card and detail without publication approval');
  delete lockedGate.recovery_only;
  delete lockedGate.checklist;
  lockedGate.verification_hold = originalHold;

  await loginTo(page, '/releases/REL-2026.12.25-v0.10.89');
  await page.locator('.rel-pipe-wrap .rel-pipe-stage').first().waitFor({state: 'visible'});
  // Inspect the browser's wire response independently of the mock's state.
  // Never log headers, receipts, snapshot tokens or raw response bodies.
  const releasesGET = () => page.waitForResponse(r =>
    r.request().method() === 'GET' && ['/api/releases', '/api/releases/' + firstId].includes(new URL(r.url()).pathname));
  async function verifyRead(response, status, approval, savedReason, savedDecision) {
    assert.equal(response.status(), 200);
    const row = (await response.json()).releases.find(row => row.release.release_id === firstId);
    const ms = row.release.test_schedule.find(item => item.milestone_id === milestone);
    assert.equal(ms.mode, 'agent_auto');
    assert.equal(ms.status, status);
    assert.equal(row.approved_waive_decisions?.[milestone], approval);
    if (savedReason) {
      assert.equal(ms.completion_kind, 'waived');
      assert.equal(ms.completion_reason, savedReason);
      assert.equal(ms.waive_decision_id, savedDecision);
    }
    console.log('1090 GET /api/releases 200 status=' + status + ' approved_waive_decisions[target]=' + Boolean(approval));
  }
  releases[0].verification_runs = {'post-release-retro':'accepted'};
  const initialRead = releasesGET();
  await loginTo(page, '/releases/' + firstId);
  await verifyRead(await initialRead, 'blocked');
  const held = page.locator('[data-verification-hold]').first();
  await held.waitFor({state:'visible'});
  for (const value of ['chk-1','chk-3','runner access','Actions job','Release QA','resume CASE-393']) assert.ok((await held.textContent()).includes(value));
  assert.equal(await page.locator('[data-milestone-key$=":out-of-band-deploy"] .ms-pass-btn').count(),0);
  const recovery = page.locator('[data-verification-recovery]').first();
  assert.match(await recovery.textContent({timeout: 8000}), /재시도 소진.*09:04.*CASE-359/);
  await page.locator('[data-verification-case-id="CASE-359"]').first().waitFor({state: 'attached'});

  await page.locator('[data-verification-phase="accepted"]').first().waitFor({state:'attached', timeout:6000});
  releases[0].verification_runs['post-release-retro'] = 'started';
  await loginTo(page, '/releases/' + firstId);
  await page.locator('[data-verification-phase="started"]').first().waitFor({state:'attached', timeout:6000});

  // Keep the held gate blocked through inbox approval. Only apply can close it.
  const gate = releases[0].release.test_schedule[0];
  const card = page.locator('[data-milestone-key="' + firstId + ':' + milestone + '"]');
  assert.equal(await card.locator('.ms-waiver-pending').count(), 0);
  const box = card.locator('.waive-request-box');
  await box.locator('summary').click();
  await box.locator('input').fill('isolated drill');
  const requested = page.waitForResponse(r => r.url().endsWith('/request-waive'));
  await box.locator('.ms-drawer-actions > *').first().click();
  const receipt = await requested;
  assert.equal(receipt.status(), 200);
  const {decision_id: approvalId, requested: accepted} = await receipt.json();
  assert.ok(accepted && approvalId);
  console.log('1090 POST request-waive 200 decision issued');
  // Keep the same document so a full reload cannot mask stale release data.
  await page.locator('#railNav .dest[href="/inbox"]').click();
  await page.locator('#nerv-view [data-option-key="approve_waive"] .inbox-option-action > *').click();
  const resolved = page.waitForResponse(r => r.request().method() === 'POST' &&
    new URL(r.url()).pathname === '/api/decisions/resolve');
  await page.locator('#apply').click();
  const resolution = await resolved;
  assert.equal(resolution.status(), 200);
  const result = await resolution.json();
  assert.equal(result.resolved, true);
  assert.equal(result.decision_id, approvalId);
  const notice = pattern => page.locator('md-toast[open]').filter({hasText:pattern}).last().waitFor({state:'attached'});
  await notice(/적용 대기|pending application/);
  assert.deepEqual(waiverStages, ['request','evidence','resolve']);
  assert.equal(gate.status, 'blocked');
  assert.equal(waiverPosts.length, 0);
  console.log('1090 POST /api/decisions/resolve 200 resolved=true gate=blocked applies=0');
  const applyWaiver = card.locator('.ms-card-footer button, .ms-card-footer md-text-button')
    .filter({hasText:/면제 적용|Apply.*waiver/i}).first();
  const reason = 'reviewed original records';
  for (const mode of ['reject','offline','stale','save']) {
    waiverMode = mode;
    const pendingRead = releasesGET();
    if (mode === 'reject') {
      await page.locator('#railNav .dest[href="/releases"]').click();
    } else {
      await loginTo(page, '/releases/' + firstId);
    }
    await verifyRead(await pendingRead, 'blocked', approvalId);
    await card.locator('.ms-waiver-pending').filter({hasText:/적용 대기|Waiver approved\. Apply it/i}).waitFor({state:'visible'});
    assert.equal(await box.count(), 0);
    await applyWaiver.waitFor({state:'visible'});
    console.log('1090 card=pending action=apply scenario=' + mode);
    const posts = waiverPosts.length;
    const readback = mode === 'save' || mode === 'stale'
      ? page.waitForResponse(r => readbackGeneration.get(r.request()) === posts + 1 && r.request().method() === 'GET' &&
          ['/api/releases', '/api/releases/' + firstId].includes(new URL(r.url()).pathname))
      : null;
    page.once('dialog', dialog => dialog.accept('  ' + reason + '  '));
    const sent = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/milestones/out-of-band-deploy'));
    await applyWaiver.click();
    const req = await sent;
    assert.deepEqual(req.postDataJSON(), {status:'waived', artifact_uri:'', waive_decision_id:approvalId, add_comment:reason});
    if (mode === 'save') {
      await applyWaiver.dispatchEvent('click');
      assert.equal(await card.locator('[data-completion-kind]').count(), 0);
      releaseWaiverPost();
    }
    const response = await req.response();
    assert.equal(response?.status(), mode === 'reject' ? 403 : mode === 'offline' ? undefined : 200);
    console.log('1090 POST /milestones/' + milestone + ' reason=matched response=' + (response?.status() ?? 'offline'));
    if (readback) {
      assert.equal((await response.json()).updated, true);
      if (mode === 'save') {
        await notice(/재조회가 지연|If readback is delayed/);
        assert.equal(await card.locator('[data-completion-kind]').count(), 0);
        releaseReadback();
        await verifyRead(await readback, 'waived', undefined, reason, approvalId);
      } else {
        await verifyRead(await readback, 'blocked', approvalId);
      }
    }
    if (mode === 'save') {
      const summary = card.locator('[data-completion-kind="waived"]');
      await summary.waitFor({state:'visible'});
      assert.ok((await summary.textContent()).includes(reason));
      assert.ok((await summary.textContent()).includes(approvalId));
      await notice(/면제 적용을 확인|Waiver confirmed/);
    } else {
      await notice(mode === 'reject' ? /HTTP 403/
        : mode === 'offline' ? /통신 오류|No waiver response/ : /저장 결과를 확인하지|Could not verify/);
      assert.equal(await card.locator('[data-completion-kind]').count(), 0);
      assert.ok(await applyWaiver.isVisible());
      assert.equal(await page.locator('md-toast').filter({hasText:'sensitive-test-marker'}).count(), 0);
    }
    assert.equal(waiverPosts.length, posts + 1);
    assert.equal(savedWaivers, mode === 'save' ? 1 : 0);
  }
  const reloadRead = releasesGET();
  await loginTo(page);
  await verifyRead(await reloadRead, 'waived', undefined, reason, approvalId);
  await card.locator('[data-completion-kind="waived"]').filter({hasText:reason}).filter({hasText:approvalId}).waitFor({state:'visible'});
  assert.equal(await applyWaiver.count(),0);
  assert.equal(await card.locator('.ms-waiver-pending').count(),0);
  assert.equal(waiverPosts.length, 4, 'duplicate click and reload must not replay the POST');
  console.log('1090 reload card=waived reason=matched decision=matched saves=1 applyButtons=0');
  console.log('PASS blocked waiver: request → inbox evidence → resolve → approval pending → apply → reload');
  await loginTo(page, '/releases/REL-2026.12.25-v0.10.89');
  await page.locator('.rel-pipe-wrap .rel-pipe-stage').first().waitFor({state: 'visible'});
  const closure = page.locator('[data-completion-kind="manual"]').first();
  await closure.waitFor({state: 'attached', timeout: 5000});
  assert.match(await closure.textContent(), /qa-operator.*maintenance window.*3 \/ 4/);
  const stageAttrs = await page.evaluate(() => {
    const stages = Array.from(document.querySelectorAll('.rel-pipe-wrap .rel-pipe-stage')).map(el => ({
      nodeId: el.getAttribute('data-node-id'),
      tone: el.getAttribute('data-stage-tone'),
      selected: el.getAttribute('data-selected'),
    }));
    const gates = Array.from(document.querySelectorAll('.rel-pipe-gate-cta')).map(el => el.getAttribute('data-gate-state'));
    return {stages, gates};
  });
  assert.ok(stageAttrs.stages.length > 0, 'Expected at least one .rel-pipe-stage');
  for (const st of stageAttrs.stages) {
    assert.ok(st.tone && st.tone.length > 0, `stage ${st.nodeId} must declare data-stage-tone`);
    assert.ok(st.selected === 'true' || st.selected === 'false', `stage ${st.nodeId} must declare data-selected boolean`);
  }
  for (const gs of stageAttrs.gates) {
    assert.ok(
      ['ready', 'approved_blocked', 'pending', 'request_required', 'predecessor_gap'].includes(gs),
      `unexpected data-gate-state: ${gs}`
    );
  }
  await assertNoHorizontalOverflow(page, 'Suite2 /releases desktop');

  // #820 real-browser FlowGraph responsive check (horizontal on 1440px desktop -> vertical on 375px mobile)
  const flowDesktop = await page.evaluate(() => {
    const svg = document.querySelector('#nerv-view .flow-svg');
    const scroller = svg?.closest('.flow-scroll');
    return svg ? {
      isHorizontal: svg.classList.contains('flow-horizontal'),
      maxWidth: getComputedStyle(svg).maxWidth,
      overflowX: scroller ? getComputedStyle(scroller).overflowX : '',
    } : null;
  });
  if (flowDesktop) {
    assert.equal(flowDesktop.isHorizontal, true, `FlowGraph should render horizontal on 1440px desktop: ${JSON.stringify(flowDesktop)}`);
    assert.ok(['auto', 'scroll'].includes(flowDesktop.overflowX), `.flow-scroll must allow horizontal scrolling, got ${flowDesktop.overflowX}`);
    await page.setViewportSize({width: 375, height: 812});
    await page.waitForFunction(
      () => document.querySelector('#nerv-view .flow-svg')?.classList.contains('flow-vertical'),
      null,
      {timeout: 3000}
    ).catch(() => {});
    const flowMobile = await page.evaluate(() => {
      const svg = document.querySelector('#nerv-view .flow-svg');
      return svg ? { isVertical: svg.classList.contains('flow-vertical') } : null;
    });
    assert.equal(flowMobile?.isVertical, true, `FlowGraph should switch to flow-vertical on 375px mobile: ${JSON.stringify(flowMobile)}`);
    await assertNoHorizontalOverflow(page, 'Suite2 /releases FlowGraph mobile 375px');
    await page.setViewportSize({width: 1440, height: 900});
    await page.waitForTimeout(150);
  }

  // #793 regression guard: predecessor_gap warning banner & one-click merge-predecessor button
  const gapBanner = page.locator('#release-predecessor-gap-banner');
  await gapBanner.waitFor({state: 'visible'});
  const mergePredBtn = page.locator('#merge-predecessor-release-btn');
  await mergePredBtn.waitFor({state: 'visible'});
  await mergePredBtn.click();
  await page.waitForFunction(() => true);
  await page.waitForTimeout(250);
  assert.ok(mergePredecessorReq, '#merge-predecessor-release-btn must trigger POST .../merge-predecessor');
  assert.equal(mergePredecessorReq.predecessor_release_id, 'REL-2026.12.25-v0.10.88');

  // Visit /releases/new and check form & optional back-merge warning banner (#771)
  await loginTo(page, '/releases/new');
  await page.locator('#submit-new-release').waitFor({state: 'visible'});
  const bmWarn = page.locator('#new-rel-backmerge-warning');
  if (await bmWarn.isVisible({timeout: 1500}).catch(() => false)) {
    const useBranchBtn = bmWarn.locator('md-outlined-button, button', {hasText: 'release/v0.10.89'}).first();
    if (await useBranchBtn.count()) {
      await useBranchBtn.click();
    }
    await page.locator('#new-rel-title input').fill('NERV v0.10.91');
    await page.locator('#submit-new-release').click();
    await page.waitForFunction(() => window.location.pathname === '/releases', null, {timeout: 5000}).catch(() => {});
    if (plannedBody) {
      assert.equal(plannedBody.base_branch, 'release/v0.10.89');
    }
  }

  // CASE-NERV-846: legacy /projects/<id>/edit redirects to /releases/stages/<id> without 404,
  // and nerv_ui_guide fill updates #proj-* and [data-milestone-id] [data-ms-field] without bouncing to /releases/stages/new.
  await page.evaluate(() => window.NervConsole.go('/projects/nerv-staging/edit', {force: true}));
  await page.locator('#proj-form').waitFor({state: 'visible', timeout: 8000});
  assert.equal(new URL(page.url()).pathname, '/releases/stages/nerv-staging', 'legacy /projects/<id>/edit must redirect to /releases/stages/<id>');
  const msCard = page.locator('[data-milestone-id="stg-ci"]');
  const verifier = msCard.locator('[data-ms-field="owner_seat"]');
  await verifier.waitFor({state: 'attached'});
  assert.equal(await verifier.isVisible(), false);
  const saved = page.locator('[data-milestone-id="qa"] [data-ms-field="owner_seat"]');
  await saved.waitFor({state: 'visible'});
  assert.equal(await saved.evaluate(el => el.value), 'qa-b');
  const stale = page.locator('[data-milestone-id="old"] [role="alert"]');
  assert.match(await stale.textContent(), /retired/);
  await stale.getByRole('button').click();
  await msCard.waitFor({state: 'visible', timeout: 6000});
  await page.evaluate(() => {
    window.__nervGuideRx.dispatch([
      {
        type: 'fill',
        fields: {
          '#proj-name': 'nerv-staging-v2',
          '[data-milestone-id="stg-ci"] [data-ms-field="title"]': 'Go + UI + E2E CI',
          '[data-milestone-id="stg-ci"] [data-ms-field="mode"]': 'agent_auto',
          '[data-milestone-id="stg-ci"] [data-ms-field="checklist"]': JSON.stringify(['자동 점검 A', '자동 점검 B']),
        },
      },
    ]);
  });
  await page.waitForFunction(() => {
    const modeEl = document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="mode"]');
    const titleEl = document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="title"]');
    const chks = document.querySelectorAll('[data-milestone-id="stg-ci"] [data-ms-field="checklist"] .proj-chk-edit');
    return modeEl?.value === 'agent_auto' && titleEl?.value === 'Go + UI + E2E CI' && chks.length === 2;
  }, null, {timeout: 8000});
  assert.equal(new URL(page.url()).pathname, '/releases/stages/nerv-staging', 'guide fill on existing stage edit must not bounce to /releases/stages/new');
  const filledState = await page.evaluate(() => {
    const nameVal = document.getElementById('proj-name')?.value || '';
    const titleVal = document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="title"]')?.value || '';
    const modeVal = document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="mode"]')?.value || '';
    const chkInputs = Array.from(document.querySelectorAll('[data-milestone-id="stg-ci"] [data-ms-field="checklist"] .proj-chk-edit')).map(el => el.value);
    const hasRemove = Boolean(document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="remove"]'));
    return {nameVal, titleVal, modeVal, chkInputs, hasRemove};
  });
  assert.equal(filledState.nameVal, 'nerv-staging-v2');
  assert.equal(filledState.titleVal, 'Go + UI + E2E CI');
  assert.equal(filledState.modeVal, 'agent_auto');
  assert.deepEqual(filledState.chkInputs, ['자동 점검 A', '자동 점검 B']);
  assert.equal(filledState.hasRemove, true);
  await verifier.waitFor({state: 'visible'});
  assert.deepEqual(await verifier.locator('md-select-option').evaluateAll(opts => opts.map(o => o.value)), ['', 'qa-a', 'qa-b']);
  await page.evaluate(() => window.__nervGuideRx.dispatch([
    {type: 'fill', selector: '[data-milestone-id="stg-ci"] [data-ms-field="owner_seat"]', value: 'qa-a'},
  ]));
  await page.waitForFunction(() => document.querySelector('[data-milestone-id="stg-ci"] [data-ms-field="owner_seat"]')?.value === 'qa-a');
  await page.route('**/api/projects/nerv-staging', route => route.fulfill({json: {}}));
  const request = page.waitForRequest(req => req.url().endsWith('/api/projects/nerv-staging'));
  await page.locator('#proj-submit-btn').click();
  const body = (await request).postDataJSON();
  assert.deepEqual(body.milestones.map(m => m.owner_seat), ['qa-a', 'qa-b', undefined]);

  assert.deepEqual(pageErrors, [], `Suite 2 pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite 2: /releases pipeline, deep-link, and /releases/new');
}

// ============================================================================
// Suite 3: Mobile viewports (360px, 375px, 430px) — swimboard, inbox stack, context chip
// ============================================================================
async function testMobileResponsiveAndSwimboard(browser) {
  const page = await browser.newPage({viewport: {width: 375, height: 812}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let currentZone = 'secure';
  await page.routeWebSocket('**/api/stream?*', ws => {
    ws.onMessage(() => ws.send(JSON.stringify({type: 'stream.ready', zone: currentZone, cursors: {}})));
  });

  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-ticket'}});
    if (url.pathname === '/api/menus') {
      currentZone = url.searchParams.get('zone') || currentZone;
      return route.fulfill({
        json: {
          zone: currentZone,
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {workspace_id: 'nerv', name: 'NERV-Long-Workspace-Name', role: 'admin'},
          workspaces: [
            {workspace_id: 'nerv', name: 'NERV-Long-Workspace-Name'},
            {workspace_id: 'ops', name: 'Ops'},
          ],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/agents') {
      return route.fulfill({
        json: {
          zone: currentZone,
          agents: [{seat_id: 'operator', delegate: 'agy', state: 'running', model: 'Gemini Neon'}],
          companion_workloads: [
            {
              seat_id: 'operator',
              delegate: 'agy',
              model: 'Gemini Neon',
              status: 'running',
              current_work: [
                {
                  kind: 'case',
                  id: 'CASE-901',
                  title: '모바일 스윔보드 점검',
                  status: 'running',
                  todo_total: 4,
                  todo_completed: 1,
                  todo_current_index: 2,
                  todo_current_title: '실브라우저 E2E 검증 보강',
                },
              ],
              recent_work: [
                {
                  kind: 'case',
                  id: 'CASE-DUP-792',
                  title: '중복 노출 방지 케이스',
                  status: 'ok',
                },
              ],
              recent_total: 1,
              upcoming_work: [
                {
                  kind: 'case',
                  id: 'CASE-DUP-792',
                  title: '중복 노출 방지 케이스',
                  status: 'coordinating',
                },
                {
                  kind: 'case',
                  id: 'CASE-QUEUE-790',
                  title: '대기 중인 todo 케이스',
                  status: 'coordinating',
                  todo_total: 3,
                  todo_completed: 1,
                  todo_current_index: 2,
                  todo_current_title: '다음 단계 작업',
                },
              ],
              upcoming_total: 2,
              cases_count_24h: 3,
              routines_count_24h: 1,
            },
          ],
        },
      });
    }
    if (url.pathname === '/api/inbox') {
      return route.fulfill({
        json: {
          zone: currentZone,
          snapshot_token: 'snap-m1',
          items: [
            {
              decision_id: 'dec-m-1',
              case_id: 'CASE-902',
              zone: currentZone,
              kind: 'case_proposal',
              risk_tier: 'low',
              headline: '모바일 1열 스택 검증 안건',
              options: [
                {option_id: 'approve_case', label: '케이스 승인 (긴 라벨 테스트)', expected_outcome: '모바일에서 1열 스택으로 정상 표시되어야 함', risk: '낮음'},
              ],
              approve_options: ['approve_case'],
              snapshot_token: 'snap-m1',
            },
          ],
        },
      });
    }
    if (url.pathname === '/api/seats') {
      return route.fulfill({
        json: {
          seats: {operator: {seat_id: 'operator', delegate: 'codex', display_name: 'Operator Long Display Name'}},
          private_session: 'priv-nerv-very-long-session-identifier-for-overflow-check',
          preferred_sessions: {operator: 'ws-nerv-very-long-session-identifier-for-overflow-check'},
          active_runs: [],
          inquiries: {operator: []},
        },
      });
    }
    if (url.pathname === '/api/cases' || url.pathname === '/api/cases/CASE-M2') {
      return route.fulfill({
        json: {
          zone: currentZone,
          cases: [
            {case_id: 'CASE-M1', goal: '모바일 캐러셀 높이 동기화 테스트', state: 'cell_running', assigned_seat: 'operator'},
            {case_id: 'CASE-M2', goal: '완료된 케이스 샘플', state: 'verified', assigned_seat: 'operator',
              recent_outputs: [
                {run_id: 'old', delegate: 'agy', status: 'completed'},
                {run_id: 'legacy', status: 'interrupted'},
                {run_id: 'new', delegate: 'codex', status: 'failed'},
              ].map(run => ({...run, seat_id: 'operator', output_id: run.run_id, excerpt: run.run_id}))},
          ].filter(c => url.pathname === '/api/cases' || c.case_id === 'CASE-M2'),
          issues: [],
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  await loginTo(page, '/agents');
  for (const width of [360, 375, 430]) {
    await page.setViewportSize({width, height: 812});
    await page.waitForTimeout(150);
    // #732 / #832 regression guard: companion workloads swimboard table, cells, and cards MUST actually render on mobile <= 760px
    const swimboard = page.locator('#companion-workloads-panel');
    await swimboard.waitFor({state: 'visible'});
    assert.equal(await swimboard.isVisible(), true, `#companion-workloads-panel must be visible at ${width}px`);
    const swimRender = await page.evaluate(() => {
      const grid = document.getElementById('companion-workloads-grid');
      const table = document.querySelector('#companion-workloads-panel table.workload-matrix-table');
      const thead = document.querySelector('#companion-workloads-panel table.workload-matrix-table thead');
      const row = document.querySelector('#companion-workloads-panel tr.workload-matrix-row');
      const filters = document.querySelector('#companion-workloads-panel .workload-mobile-filters');
      const cell = document.querySelector('#companion-workloads-panel td[data-workload-col="running"]');
      const card = document.querySelector('#companion-workloads-panel .workload-kcard');
      const info = (el) => {
        if (!el) return null;
        const cs = getComputedStyle(el);
        const r = el.getBoundingClientRect();
        return {
          display: cs.display,
          flexDirection: cs.flexDirection,
          visibility: cs.visibility,
          width: r.width,
          height: r.height,
          scrollWidth: el.scrollWidth,
          clientWidth: el.clientWidth,
        };
      };
      return {
        grid: info(grid),
        table: info(table),
        thead: info(thead),
        row: info(row),
        filters: info(filters),
        cell: info(cell),
        card: info(card),
      };
    });
    assert.ok(swimRender.grid && swimRender.grid.display !== 'none' && swimRender.grid.visibility !== 'hidden', `#companion-workloads-grid must not be display:none at ${width}px: ${JSON.stringify(swimRender.grid)}`);
    assert.ok(swimRender.grid.width >= 200 && swimRender.grid.height >= 80, `#companion-workloads-grid must have rendered geometry at ${width}px: ${JSON.stringify(swimRender.grid)}`);
    assert.ok(swimRender.grid.scrollWidth <= swimRender.grid.clientWidth + 2, `#companion-workloads-grid must not require horizontal scroll on mobile at ${width}px: ${JSON.stringify(swimRender.grid)}`);
    assert.equal(swimRender.thead?.display, 'none', `table thead must be hidden in mobile card stack at ${width}px`);
    assert.equal(swimRender.row?.display, 'flex', `workload row must stack as flex card at ${width}px`);
    assert.equal(swimRender.row?.flexDirection, 'column', `workload row must use flex-direction:column at ${width}px`);
    assert.ok(swimRender.filters && swimRender.filters.display === 'flex', `.workload-mobile-filters must be visible on mobile at ${width}px`);
    assert.ok(swimRender.cell && swimRender.cell.display !== 'none' && swimRender.cell.height >= 40, `td[data-workload-col="running"] must render at ${width}px: ${JSON.stringify(swimRender.cell)}`);
    assert.ok(swimRender.card && swimRender.card.display !== 'none' && swimRender.card.visibility !== 'hidden', `.workload-kcard must be visible at ${width}px: ${JSON.stringify(swimRender.card)}`);
    assert.ok(swimRender.card.height >= 40 && swimRender.card.width >= width - 100, `.workload-kcard must fill mobile card width (height>=40, width>=${width - 100}) at ${width}px: ${JSON.stringify(swimRender.card)}`);
    await assertNoHorizontalOverflow(page, `Suite3 /agents at ${width}px`);

    // #848 / #856 mobile status filter & period toggle MD3 md-filter-chip verification
    const md3ChipTags = await page.evaluate(() => ({
      rangeTag: document.querySelector('#companion-workloads-panel [data-workload-range="24h"]')?.tagName,
      mobileTag: document.querySelector('#companion-workloads-panel [data-workload-mobile-filter="running"]')?.tagName,
    }));
    assert.equal(md3ChipTags.rangeTag, 'MD-FILTER-CHIP', `workload range toggle must be md-filter-chip at ${width}px`);
    assert.equal(md3ChipTags.mobileTag, 'MD-FILTER-CHIP', `workload mobile filter must be md-filter-chip at ${width}px`);
    const statusChips = page.locator('#companion-workloads-panel [data-workload-mobile-filter]');
    const selectedStatuses = () => statusChips.evaluateAll(chips =>
      chips.filter(c => c.selected).map(c => c.dataset.workloadMobileFilter));
    const running = page.locator('#companion-workloads-panel [data-workload-mobile-filter="running"]');
    const all = page.locator('#companion-workloads-panel [data-workload-mobile-filter="all"]');
    await running.click();
    assert.deepEqual(await selectedStatuses(), ['running']);
    const filteredState = await page.evaluate(() => ({
      panelStatus: document.getElementById('companion-workloads-panel')?.getAttribute('data-mobile-status'),
      runningDisplay: getComputedStyle(document.querySelector('#companion-workloads-panel td[data-workload-col="running"]')).display,
      queuedDisplay: getComputedStyle(document.querySelector('#companion-workloads-panel td[data-workload-col="queued"]')).display,
      doneDisplay: getComputedStyle(document.querySelector('#companion-workloads-panel td[data-workload-col="done"]')).display,
    }));
    assert.equal(filteredState.panelStatus, 'running');
    assert.notEqual(filteredState.runningDisplay, 'none');
    assert.equal(filteredState.queuedDisplay, 'none');
    assert.equal(filteredState.doneDisplay, 'none');
    await all.click();
    assert.deepEqual(await selectedStatuses(), ['all']);
    await all.press('ArrowRight');
    assert.ok(await running.evaluate(chip => chip.matches(':focus-within')));
    await page.keyboard.press('Enter');
    assert.deepEqual(await selectedStatuses(), ['running']);
    await page.keyboard.press('Space');
    assert.deepEqual(await selectedStatuses(), ['running']);
    assert.equal(await page.locator('.workload-mobile-filters[role="group"]').getByRole('button', {pressed: true}).count(), 1);
    await all.press('Space');
    assert.deepEqual(await selectedStatuses(), ['all']);

    // #790 regression guard: companion workload cards render 1-line todo progress (N/M · current step title)
    const todoStepText = await page.locator('#companion-workloads-panel .workload-kcard-todo-step').first().textContent();
    const todoTitleText = await page.locator('#companion-workloads-panel .workload-kcard-todo-title').first().textContent();
    assert.ok(String(todoStepText || '').includes('/'), `expected todo ratio badge (N/M), got "${todoStepText}"`);
    assert.ok(String(todoTitleText || '').trim().length > 0, `expected non-empty todo current step title, got "${todoTitleText}"`);

    // #792 regression guard: duplicate case_id across recent_work and upcoming_work renders ONLY once (done wins over queued)
    const dupCheck = await page.evaluate(() => {
      const row = document.querySelector('#companion-workloads-panel tr[data-seat-workload="operator"]');
      if (!row) return null;
      const queuedCell = row.querySelector('td[data-workload-col="queued"]');
      const doneCell = row.querySelector('td[data-workload-col="done"]');
      const queuedMatches = queuedCell ? (queuedCell.textContent || '').split('CASE-DUP-792').length - 1 : -1;
      const doneMatches = doneCell ? (doneCell.textContent || '').split('CASE-DUP-792').length - 1 : -1;
      const toolbar = document.querySelector('header.toolbar');
      return {
        queuedMatches,
        doneMatches,
        toolbarOverflow: toolbar ? toolbar.scrollWidth - toolbar.clientWidth : 0,
      };
    });
    assert.ok(dupCheck, 'operator row must exist in #companion-workloads-panel');
    assert.equal(dupCheck.doneMatches, 1, `CASE-DUP-792 must appear once in done column, got ${dupCheck.doneMatches}`);
    assert.equal(dupCheck.queuedMatches, 0, `CASE-DUP-792 must not duplicate in queued column, got ${dupCheck.queuedMatches}`);
    assert.ok(dupCheck.toolbarOverflow <= 2, `mobile .toolbar must not horizontally overflow at ${width}px (delta=${dupCheck.toolbarOverflow}px)`);

    // #780 / #804 regression guard: #mobile-context-chip MUST be visible with non-zero boundingBox at <=720px
    const chip = page.locator('#mobile-context-chip');
    assert.equal(await chip.count(), 1, `#mobile-context-chip must exist at ${width}px`);
    assert.equal(await chip.isVisible(), true, `#mobile-context-chip must be visible at ${width}px`);
    const chipMetrics = await page.evaluate(() => {
      const chipEl = document.getElementById('mobile-context-chip');
      const anchor = chipEl?.closest('.mobile-context-anchor');
      const wsSel = document.getElementById('active-workspace');
      const zoneSel = document.getElementById('zone');
      const rect = chipEl?.getBoundingClientRect();
      return {
        anchorDisplay: anchor ? getComputedStyle(anchor).display : 'missing',
        wsDisplay: wsSel ? getComputedStyle(wsSel).display : 'missing',
        zoneDisplay: zoneSel ? getComputedStyle(zoneSel).display : 'missing',
        width: rect ? rect.width : 0,
        height: rect ? rect.height : 0,
      };
    });
    assert.notEqual(chipMetrics.anchorDisplay, 'none', `.mobile-context-anchor must not be display:none at ${width}px`);
    assert.equal(chipMetrics.wsDisplay, 'none', `#active-workspace must be hidden at ${width}px`);
    assert.equal(chipMetrics.zoneDisplay, 'none', `#zone must be hidden at ${width}px`);
    assert.ok(chipMetrics.width > 40 && chipMetrics.height >= 32, `unexpected #mobile-context-chip size at ${width}px: ${JSON.stringify(chipMetrics)}`);
    assert.equal(await chip.getAttribute('data-zone'), 'secure', `#mobile-context-chip data-zone at ${width}px`);
    assert.equal(await chip.getAttribute('data-popover-state'), 'closed', `#mobile-context-chip initial data-popover-state at ${width}px`);
    await chip.click();
    await page.locator('#mobile-context-popover[data-popover-state="open"]:not([hidden])').waitFor({state: 'visible'});
    assert.equal(await chip.getAttribute('data-popover-state'), 'open', `#mobile-context-chip open data-popover-state at ${width}px`);
    await page.keyboard.press('Escape');
    await page.locator('#mobile-context-popover[data-popover-state="closed"][hidden]').waitFor({state: 'attached'});
    assert.equal(await chip.getAttribute('data-popover-state'), 'closed', `#mobile-context-chip closed data-popover-state at ${width}px`);
  }

  // Verify standardized data-* attributes on /agents workload matrix columns/cards
  const workloadCols = await page.locator('#companion-workloads-panel td[data-workload-col]').count();
  assert.ok(workloadCols >= 3, `Expected workload columns with data-workload-col, got ${workloadCols}`);

  // Check /inbox mobile 1-column stack, standardized data-* attributes, and zero horizontal overflow
  await page.setViewportSize({width: 375, height: 812});
  await loginTo(page, '/inbox');
  const firstInboxCard = page.locator('#nerv-view .inbox-card[data-inbox-surface="page"]').first();
  await firstInboxCard.waitFor({state: 'visible'});
  assert.ok(await firstInboxCard.getAttribute('data-decision-kind'), 'inbox card must declare data-decision-kind');
  assert.ok(await firstInboxCard.getAttribute('data-risk-tier'), 'inbox card must declare data-risk-tier');
  const firstOption = firstInboxCard.locator('.inbox-option-row[data-option-key]').first();
  await firstOption.waitFor({state: 'visible'});
  assert.ok(await firstOption.getAttribute('data-option-variant'), 'inbox option row must declare data-option-variant');
  assert.ok(['true', 'false'].includes(await firstOption.getAttribute('data-recommended')), 'inbox option row must declare data-recommended');

  // #829 regression guard: mobile .inbox-batch-select must stay compact inline (< 50% of card header width) with >= 32px touch height
  const batchSelectMetrics = await page.evaluate(() => {
    const sel = document.querySelector('#nerv-view .inbox-card[data-inbox-surface="page"] .inbox-batch-select');
    if (!sel) return null;
    const hdr = sel.closest('header') || sel.parentElement;
    const selRect = sel.getBoundingClientRect();
    const hdrRect = hdr ? hdr.getBoundingClientRect() : null;
    return {
      selWidth: selRect.width,
      selHeight: sel.offsetHeight,
      hdrWidth: hdrRect ? hdrRect.width : 0,
    };
  });
  assert.ok(batchSelectMetrics && batchSelectMetrics.hdrWidth > 0, 'mobile /inbox low-risk card must render .inbox-batch-select');
  assert.ok(
    batchSelectMetrics.selWidth < batchSelectMetrics.hdrWidth * 0.5,
    `mobile .inbox-batch-select must not monopolize full header row (selWidth=${batchSelectMetrics.selWidth}, hdrWidth=${batchSelectMetrics.hdrWidth})`
  );
  assert.ok(
    batchSelectMetrics.selHeight >= 32,
    `mobile .inbox-batch-select must preserve >= 32px touch height (got ${batchSelectMetrics.selHeight})`
  );
  await assertNoHorizontalOverflow(page, 'Suite3 /inbox at 375px');

  // #820 real-browser mobile dock fullscreen (100dvh) + fixed menu-positioning + collapsed FAB check
  await page.locator('#dock-toggle').click();
  await page.locator('#dock-drawer[data-dock-state="open"]:not([hidden])').waitFor({state: 'visible'});
  await page.waitForTimeout(200);
  const mobileDockMetrics = await page.evaluate(() => {
    const dock = document.getElementById('agent-dock');
    const expand = document.getElementById('dock-expand');
    const pos = document.getElementById('dock-position');
    const seat = document.getElementById('dock-seat');
    const dest = document.getElementById('dock-destination');
    const r = dock?.getBoundingClientRect();
    const sr = seat?.getBoundingClientRect();
    return {
      width: r ? r.width : 0,
      height: r ? r.height : 0,
      top: r ? r.top : -1,
      left: r ? r.left : -1,
      expandDisplay: expand ? getComputedStyle(expand).display : 'missing',
      posDisplay: pos ? getComputedStyle(pos).display : 'missing',
      seatMenuPos: seat?.getAttribute('menu-positioning') || '',
      destMenuPos: dest?.getAttribute('menu-positioning') || '',
      seatHeight: sr ? sr.height : 0,
    };
  });
  assert.ok(mobileDockMetrics.width >= 370 && mobileDockMetrics.height >= 780, `mobile open dock must fill viewport: ${JSON.stringify(mobileDockMetrics)}`);
  assert.equal(mobileDockMetrics.expandDisplay, 'none', '#dock-expand must be hidden on mobile');
  assert.equal(mobileDockMetrics.posDisplay, 'none', '#dock-position must be hidden on mobile');
  assert.equal(mobileDockMetrics.seatMenuPos, 'fixed', '#dock-seat must switch menu-positioning to fixed on mobile');
  assert.equal(mobileDockMetrics.destMenuPos, 'fixed', '#dock-destination must switch menu-positioning to fixed on mobile');
  assert.ok(mobileDockMetrics.seatHeight >= 30 && mobileDockMetrics.seatHeight <= 44, `#dock-seat height must be ~36px: ${mobileDockMetrics.seatHeight}`);
  await page.locator('#dock-close, #dock-toggle').first().click();
  await page.waitForTimeout(320);

  // #820 real-browser mobile /cases carousel active slide height sync check
  await loginTo(page, '/cases');
  await page.locator('#nerv-view .kanban-board.case-board > .lanes').first().waitFor({state: 'attached'});
  const carouselMetrics = await page.evaluate(() => {
    const lanes = document.querySelector('#nerv-view .kanban-board.case-board > .lanes');
    const activeSlide = lanes?.querySelector('[data-carousel-active="true"]');
    return {
      hasLanes: Boolean(lanes),
      hasActiveSlide: Boolean(activeSlide),
      lanesHeight: lanes ? lanes.getBoundingClientRect().height : 0,
      activeHeight: activeSlide ? activeSlide.getBoundingClientRect().height : 0,
    };
  });
  assert.equal(carouselMetrics.hasLanes, true, 'mobile /cases must render .kanban-board.case-board > .lanes');
  if (carouselMetrics.hasActiveSlide) {
    assert.ok(carouselMetrics.lanesHeight > 0 && carouselMetrics.activeHeight > 0, `mobile carousel must have positive height: ${JSON.stringify(carouselMetrics)}`);
  }
  await assertNoHorizontalOverflow(page, 'Suite3 /cases mobile carousel at 375px');

  // The current seat uses Codex. Old and unknown runs must survive a fresh load.
  await loginTo(page, '/cases/CASE-M2');
  for (let pass = 0; pass < 2; pass++) {
    if (pass) await loginTo(page);
    await page.locator('.case-tab-btn[data-case-tab="runs"]').click();
    const actors = page.locator('#case-agent-output-feed .agent-output-meta strong');
    await actors.nth(2).waitFor();
    const names = await actors.allTextContents();
    assert.equal(names.length, 3);
    assert.equal(names[0], 'operator / Codex');
    assert.match(names[1], /^operator \/ (미상|Unknown)$/);
    assert.equal(names[2], 'operator / Antigravity (agy)');
  }

  assert.deepEqual(pageErrors, [], `Suite 3 pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite 3: Mobile (360/375/430px) swimboard visibility, inbox stack, and zero overflow');
}

// ============================================================================
// Suite 4 & 5: #agent-dock activity groups, WS reconnect, keyboard shortcut guard
// ============================================================================
async function testDockStreamActivityReconnectAndShortcuts(browser, width) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  page.setDefaultTimeout(8000);
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  let wsCount = 0;
  let activeWs = null;
  await page.routeWebSocket('**/api/stream?*', ws => {
    wsCount++;
    activeWs = ws;
    ws.onMessage(() => ws.send(JSON.stringify({type: 'stream.ready', zone: 'secure', cursors: {}})));
  });

  const controls = [];
  let interrupted = false;
  page.on('dialog', dialog => dialog.accept());
  const baseRun = {case_id: 'CASE-999', run_id: 'run-e2e-1', session_id: 'sess-e2e', seat_id: 'operator'};
  await page.route(origin + '/**', async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname.endsWith('/controls')) return route.fulfill({json: {supported:true, council_readable:true, council_enabled:false, context_percent:65}});
    if (url.pathname.endsWith('/compact') || url.pathname.endsWith('/council-mode') || url.pathname.startsWith('/api/runs/')) {
      assert.equal(req.method(), 'POST');
      controls.push({path:url.pathname, body:req.postDataJSON()});
      if (url.pathname.endsWith('/interrupt')) interrupted = true;
      return route.fulfill({json: {ok:true, council_enabled:true, interrupted, interrupted_count:interrupted ? 1 : 0}});
    }
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-ticket'}});
    if (url.pathname === '/api/menus') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {workspace_id: 'nerv', name: 'NERV', role: 'admin'},
          workspaces: [{workspace_id: 'nerv', name: 'NERV'}],
          menus: makeBaseMenus(),
        },
      });
    }
    if (url.pathname === '/api/seats') {
      return route.fulfill({
        json: {
          seats: {operator: {seat_id: 'operator', display_name: 'Operator', model: 'Gemini Neon'}},
          private_session: 'priv-nerv',
          preferred_sessions: {operator: 'ws-nerv'},
          active_runs: interrupted ? [] : [{...baseRun, latest_output: '[thinking] 계획 점검 중\n[tool] read_file | {"path":"README.md"}'}],
          inquiries: {
            operator: [
              {...baseRun, inquiry_id: 'case_run-e2e-1', status: interrupted ? 'cancelled' : 'running', question: 'E2E 점검', answer: ''},
            ],
          },
        },
      });
    }
    if (url.pathname === '/api/inbox') {
      return route.fulfill({json: {zone: 'secure', snapshot_token: 'snap-d1', items: []}});
    }
    if (url.pathname === '/api/cases') return route.fulfill({json: {zone: 'secure', cases: [], issues: []}});
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  await loginTo(page, '/cases');
  await page.locator('#dock-toggle').click();
  await page.locator('#dock-drawer[data-dock-state="open"]:not([hidden])').waitFor({state: 'visible'});
  const dockSeatAttr = await page.locator('#dock-drawer').getAttribute('data-dock-seat');
  assert.ok(dockSeatAttr !== null, '#dock-drawer must declare data-dock-seat');
  assert.ok((await page.locator('#dock-drawer').getAttribute('data-dock-destination')) !== null, '#dock-drawer must declare data-dock-destination');

  // #820 real-browser desktop workspace picker width, dock select 36px height, and NervConsole.ENUMS check
  const desktopShellMetrics = await page.evaluate(() => {
    const ws = document.getElementById('active-workspace');
    const seat = document.getElementById('dock-seat');
    const dest = document.getElementById('dock-destination');
    const wsRect = ws?.getBoundingClientRect();
    const seatRect = seat?.getBoundingClientRect();
    const destRect = dest?.getBoundingClientRect();
    return {
      wsWidth: wsRect ? wsRect.width : 0,
      seatHeight: seatRect ? seatRect.height : 0,
      destHeight: destRect ? destRect.height : 0,
      seatOverflow: seat ? seat.scrollWidth - seat.clientWidth : 0,
      destOverflow: dest ? dest.scrollWidth - dest.clientWidth : 0,
      enumsFrozen: Boolean(window.NervConsole?.ENUMS && Object.isFrozen(window.NervConsole.ENUMS)),
      dockOpenEnum: window.NervConsole?.ENUMS?.DOCK_STATE?.OPEN || '',
    };
  });
  assert.ok(desktopShellMetrics.wsWidth >= 140 && desktopShellMetrics.wsWidth <= 395, `desktop #active-workspace width out of bounds: ${JSON.stringify(desktopShellMetrics)}`);
  assert.ok(desktopShellMetrics.seatHeight >= 30 && desktopShellMetrics.seatHeight <= 44, `desktop #dock-seat height must be ~36px: ${desktopShellMetrics.seatHeight}`);
  assert.ok(desktopShellMetrics.destHeight >= 30 && desktopShellMetrics.destHeight <= 44, `desktop #dock-destination height must be ~36px: ${desktopShellMetrics.destHeight}`);
  assert.ok(desktopShellMetrics.seatOverflow <= 2, `desktop #dock-seat must not overflow: ${desktopShellMetrics.seatOverflow}`);
  assert.ok(desktopShellMetrics.destOverflow <= 2, `desktop #dock-destination must not overflow: ${desktopShellMetrics.destOverflow}`);
  assert.equal(desktopShellMetrics.enumsFrozen, true, 'window.NervConsole.ENUMS must be Object.freeze');
  assert.equal(desktopShellMetrics.dockOpenEnum, 'open', 'NervConsole.ENUMS.DOCK_STATE.OPEN must be "open"');

  // #824 regression guard: #dock-destination trailing padding, ellipsis, title tooltip, and mobile 375px layout
  const checkDockDestLayout = async (label) => {
    const m = await page.evaluate(() => {
      const dest = document.getElementById('dock-destination');
      if (!dest) return null;
      const destRect = dest.getBoundingClientRect();
      const sr = dest.shadowRoot;
      const labelEl = sr ? sr.getElementById('label') : null;
      const labelStyle = labelEl ? getComputedStyle(labelEl) : null;
      const labelRect = labelEl ? labelEl.getBoundingClientRect() : null;
      return {
        hidden: dest.hidden,
        title: dest.title || '',
        width: destRect.width,
        overflowDelta: dest.scrollWidth - dest.clientWidth,
        labelPadEnd: labelStyle ? parseFloat(labelStyle.paddingInlineEnd || labelStyle.paddingRight || '0') : -1,
        labelOverflow: labelStyle ? labelStyle.textOverflow : '',
        trailingGap: (destRect && labelRect && labelRect.width > 0) ? (destRect.right - labelRect.right) : -1,
      };
    });
    assert.ok(m && !m.hidden, `${label}: #dock-destination must be visible`);
    assert.ok(m.title.length > 0, `${label}: #dock-destination must sync title tooltip`);
    assert.ok(m.overflowDelta <= 2, `${label}: #dock-destination must not overflow (delta=${m.overflowDelta})`);
    assert.ok(m.labelPadEnd >= 8, `${label}: #dock-destination #label paddingInlineEnd must be >= 8px (got ${m.labelPadEnd})`);
    assert.equal(m.labelOverflow, 'ellipsis', `${label}: #dock-destination #label must use text-overflow: ellipsis`);
    if (m.trailingGap >= 0) {
      assert.ok(m.trailingGap >= 16, `${label}: #dock-destination text right edge must keep breathing room before arrow/edge (got ${m.trailingGap}px)`);
    }
    return m;
  };
  await checkDockDestLayout('Suite4 desktop 1440px');
  await page.setViewportSize({width: 375, height: 812});
  await page.waitForTimeout(200);
  const mobileDest = await checkDockDestLayout('Suite4 mobile 375px');
  assert.ok(mobileDest.width > 136, `Suite4 mobile 375px: #dock-destination must expand beyond cramped 136px cap (got ${mobileDest.width}px)`);
  await assertNoHorizontalOverflow(page, 'Suite4 mobile 375px dock open');
  await page.setViewportSize({width: 1440, height: 900});
  await page.waitForTimeout(150);

  {
    await page.setViewportSize({width, height: 812});
    const offset = controls.length;
    await page.locator('#dock-compact-btn').click();
    await page.mouse.move(1, 1);
    await page.locator('md-toast[open]').first().waitFor({state:'hidden',timeout:15000});
    await page.locator('#dock-council-btn').click();
    await page.mouse.move(1, 1);
    await page.locator('md-toast[open]').first().waitFor({state:'hidden',timeout:15000});
    assert.ok(controls[offset].path.endsWith('/sessions/' + controls[offset].body.session_id + '/compact'));
    assert.ok(controls[offset+1].path.endsWith('/council-mode'));
    await page.locator('#dock-input').fill('Check run scope');
    await page.locator('#dock-send').click();
    await page.mouse.move(1, 1);
    await page.locator('md-toast[open]').first().waitFor({state:'hidden',timeout:15000});
    assert.equal(controls[offset+2].path, '/api/runs/run-e2e-1/steer');
    assert.equal(controls[offset+2].body.directive, 'Check run scope');
    // Output belongs to a live run. A confirmed stop makes it ineligible for tails.
    assert.ok(activeWs, 'expected an active stream before interrupt');
    activeWs.send(JSON.stringify({
      type: 'stream.output', zone: 'secure',
      tails: [{...baseRun, latest_output: '[thinking] 상태 분석\n[tool] read_file | {"path":"go.mod"}\n최종 응답 텍스트가 정상 출력됩니다.'}],
    }));
    await page.locator('#dock-messages').getByText('최종 응답 텍스트가 정상 출력됩니다.', {exact: false}).waitFor({timeout: 6000});
    await page.locator('#dock-stop').click();
    await page.locator('#stop-turn-cancel').click();
    assert.equal(controls.length, offset+3);
    await page.locator('#stop-turn-dialog').waitFor({state:'hidden'});
    await page.locator('#dock-stop').click();
    await page.locator('#stop-turn-confirm').click();
    await page.locator('#stop-turn-dialog').waitFor({state:'hidden'});
    await page.locator('#dock-messages .dock-msg.assistant.cancelled').first().waitFor();
    assert.equal(controls[offset+3].path, '/api/runs/run-e2e-1/interrupt');
    await assertNoHorizontalOverflow(page, 'session controls');
  }
  await page.setViewportSize({width:1440, height:900});
  activeWs.send(JSON.stringify({type:'stream.output', zone:'secure', tails:[{...baseRun, latest_output:'Late output after interrupt'}]}));

  // #712 regression guard: Ctrl+C / Ctrl+A / Alt+1 inside #dock-input MUST NOT navigate away from /cases
  const dockInput = page.locator('#dock-input');
  await dockInput.focus();
  await dockInput.fill('keep me on cases');
  await page.keyboard.press('Control+a');
  await page.keyboard.press('Control+c');
  await page.keyboard.press('Alt+1');
  await page.waitForTimeout(200);
  assert.ok(page.url().includes('/cases'), `Shortcuts inside #dock-input must not hijack navigation (url=${page.url()})`);
  assert.equal(await page.locator('#dock-messages').getByText('Late output after interrupt').count(), 0);

  // #740 regression guard: closing WebSocket triggers reconnect recovery and reconnects
  const beforeCloseCount = wsCount;
  if (activeWs) {
    activeWs.close({code: 1006, reason: 'simulated-disconnect'});
  }
  const retryBtn = page.locator('#stream-retry').first();
  if (await retryBtn.isVisible({timeout: 2500}).catch(() => false)) {
    await retryBtn.click();
  }
  await page.waitForFunction(() => true);
  // Wait briefly for backoff or manual retry reconnection
  const deadline = Date.now() + 6000;
  while (wsCount <= beforeCloseCount && Date.now() < deadline) {
    await page.waitForTimeout(150);
  }
  assert.ok(wsCount > beforeCloseCount, `WebSocket must reconnect after disconnect (before=${beforeCloseCount}, after=${wsCount})`);

  assert.deepEqual(pageErrors, [], `Suite 4/5 pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite 4 & 5: #agent-dock live stream, shortcut conflict guard, and WS reconnect');
}

// Suite 6: CASE-NERV-861 /routines subtab, RRUN search/detail, /hub bidirectional backlinks, and Cmd+K jump
async function testRoutinesHistoryAndHubBacklinks(browser) {
  const page = await browser.newPage({viewport: {width: 1440, height: 900}});
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message));

  const sampleRun = {
    run_id: 'RRUN-20261226-ABCD1234',
    routine_id: 'daily-audit',
    routine_title: '일일 보안 감사',
    seat_id: 'operator',
    workspace_id: 'nerv',
    zone: 'secure',
    trigger: 'scheduled',
    started_at: '2026-12-26T09:00:00Z',
    finished_at: '2026-12-26T09:00:18Z',
    duration_ms: 18000,
    status: 'ok',
    summary: '보안 감사 완료 및 보고서 발행',
    tokens_used: 1200,
    cost_usd: 0.03,
    artifacts: [{uri: 'reports/daily-audit', version: 1, title: '일일 보안 감사 리포트'}],
  };

  await page.route(origin + '/**', async route => {
    const url = new URL(route.request().url());
    if (url.pathname === '/auth/options') return route.fulfill({json: {}});
    if (url.pathname === '/api/stream/ticket') return route.fulfill({json: {ticket: 'e2e-ticket'}});
    if (url.pathname === '/api/menus') {
      return route.fulfill({
        json: {
          zone: 'secure',
          can_manage: true,
          manager: true,
          can_operate: true,
          can_switch_zone: true,
          node_admin: true,
          workspace: {workspace_id: 'nerv', name: 'NERV', role: 'admin'},
          workspaces: [{workspace_id: 'nerv', name: 'NERV'}],
          menus: makeBaseMenus(),
        },
      });
    }
    // Model a legacy server explicitly. A generic 200 here masks the
    // /api/routines/runs fallback used by the bookmarked RRUN links below.
    if (url.pathname === '/api/work') return route.fulfill({status: 404, json: {error: 'not found'}});
    if (url.pathname === '/api/routines/runs') {
      return route.fulfill({
        json: {
          zone: 'secure',
          runs: [sampleRun],
          total: 1,
          next_cursor: '',
          routines: [{id: 'daily-audit', title: '일일 보안 감사', seat_id: 'operator', last_run_id: sampleRun.run_id}],
          seats: [{seat_id: 'operator', zone: 'secure', archetype_id: 'operator', delegate: 'codex'}],
        },
      });
    }
    if (url.pathname === '/api/routines/runs/RRUN-20261226-ABCD1234') {
      return route.fulfill({json: {zone: 'secure', run: sampleRun}});
    }
    if (url.pathname === '/api/secure/hub') {
      return route.fulfill({
        json: {
          zone: 'secure',
          artifacts: [
            {
              artifact_uri: 'reports/daily-audit',
              version: 1,
              title: '일일 보안 감사 리포트',
              kind: 'markdown_deliverable',
              origin_zone: 'secure',
              producer_seat: 'operator',
              source_routine_id: 'daily-audit',
              source_routine_run_id: sampleRun.run_id,
              sha256: 'abc123',
              content: '# 감사 리포트\n이상 없음',
            },
          ],
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({json: {zone: 'secure'}});
    return route.fulfill({path: resolveStaticAsset(url.pathname)});
  });

  await loginTo(page, '/routines');
  await page.locator('.work-view').waitFor({state: 'visible'});
  assert.equal(new URL(page.url()).pathname, '/work/runs');
  // Verify RRUN row & artifact link render
  const runRow = page.locator('.work-list [data-routine-run-id="RRUN-20261226-ABCD1234"]');
  await runRow.waitFor({state: 'visible'});
  await assertNoHorizontalOverflow(page, 'Suite6 /routines desktop');

  // Click artifact link -> /hub/reports/daily-audit?v=1 and verify bidirectional "출처 루틴" backlink
  await runRow.locator('.routine-artifact-link').click();
  await page.waitForFunction(() => window.location.pathname.includes('/hub/reports/daily-audit'), null, {timeout: 5000});
  const backlink = page.locator('#nerv-view .hub-wiki-byline').getByText('RRUN-20261226-ABCD1234', {exact: false});
  await backlink.waitFor({state: 'visible', timeout: 5000});

  // Click backlink -> navigates back to /routines/daily-audit?run=RRUN-20261226-ABCD1234 and opens detail
  await backlink.click();
  await page.waitForFunction(() => window.location.pathname.endsWith('/work/runs/RRUN-20261226-ABCD1234'), null, {timeout: 5000});
  await page.locator('.work-card h2').waitFor({state: 'visible'});

  // Mobile 375px zero horizontal overflow on /routines
  await page.setViewportSize({width: 375, height: 812});
  await page.waitForTimeout(150);
  await assertNoHorizontalOverflow(page, 'Suite6 /routines mobile 375px');

  assert.deepEqual(pageErrors, [], `Suite 6 pageerrors: ${pageErrors.join('; ')}`);
  await page.close();
  console.log('PASS Suite 6: /routines history, RRUN deep-link, /hub bidirectional backlinks, and mobile layout');
}

async function main() {
  assertBuiltConsole();
  const browser = await chromium.launch();
  try {
    await testInboxDrawerAndBatchResolve(browser);
    await testReleasesMultiActiveAndPlanForm(browser);
    await testMobileResponsiveAndSwimboard(browser);
    for (const width of [1440, 375]) await testDockStreamActivityReconnectAndShortcuts(browser, width);
    await testRoutinesHistoryAndHubBacklinks(browser);
    console.log('ALL E2E REGRESSION SUITES PASSED (0 pageerrors)');
  } finally {
    await browser.close();
  }
}

module.exports = {loginTo, makeBaseMenus, origin, resolveStaticAsset};
if (require.main === module) main().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
