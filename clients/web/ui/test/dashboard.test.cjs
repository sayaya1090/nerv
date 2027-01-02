'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const vm = require('node:vm');

const context = vm.createContext({register() {}, menus:[], t: (_,fallback) => fallback});
vm.runInContext(fs.readFileSync(path.join(__dirname,'../shell-ui/src/main/webapp/js/15b-companion-workload-model.js'),'utf8'), context);
vm.runInContext(fs.readFileSync(path.join(__dirname,'../shell-ui/src/main/webapp/js/15c-dashboard-model.js'),'utf8'), context);
vm.runInContext(fs.readFileSync(path.join(__dirname,'../shell-ui/src/main/webapp/js/16-dashboard.js'),'utf8'), context);
const at = Date.parse('2026-12-26T12:00:00Z');
function model(data,filters={}) {
  return context.dashboardModel({at,...data},'secure','nerv',filters);
}

test('Dashboard groups distinct attempts, orders by impact then wait and preserves the source', () => {
  const item = {case_id:'C',kind:'review',headline:'approve',zone:'secure'};
  const data = {inbox:[
    {...item, decision_id:'1',requested_at:'2026-12-20'},
    {...item, decision_id:'1',requested_at:'2026-12-20'},
    {...item, decision_id:'2',requested_at:'2026-12-22'},
    {...item, decision_id:'3',headline:'newer',requested_at:'2026-12-21'},
    {...item, decision_id:'4',risk_tier:'high',headline:'high',requested_at:'2026-12-23'},
    {...item, decision_id:'5',resolved:true},
    {...item, decision_id:'6',zone:'open'},
    {...item, decision_id:'7',workspace_id:'other'}
  ]};
  const actions = model(data).actions;
  assert.equal(actions.length,3);
  assert.equal(actions[0].reason,'high');
  assert.equal(actions[1].count,2);
  assert.equal(actions[1].last, Date.parse('2026-12-22'));
  assert.equal(data.inbox.length,8);
});

test('CASE-337 remains a single actionable hold with a structured prerequisite and execution link', () => {
  const row = {case_id:'CASE-337', dashboard:{held:true,attempts:2,checked:3},
    verification_target:{release_id:'v',stage_id:'prod'}};
  const actions = model({cases:[row,row],releases:[{release:{release_id:'v',state:'testing'},
    blocking_upstreams:{prod:'staging'}}]}).actions;
  assert.equal(actions.length,1);
  assert.equal(actions[0].count,2);
  assert.match(actions[0].reason,/prod.*3.*staging.*held/);
  assert.equal(actions[0].path,'/cases/CASE-337?tab=runs');
  assert.equal(actions[0].stage,'/releases/stages/staging');
});

test('Dashboard flow uses one current state per item and filters before counting', () => {
  const data = {cases:[{case_id:'C',active_runs:[{case_id:'C',seat_id:'qa',updated_at:'2026-12-26T11:40:00Z'}]},
    {case_id:'X',zone:'open',state:'cell_running'}],
    routines:[{id:'R',seat_id:'qa',last_status:'backoff',last_run_at:'2026-12-26T10:00:00Z',enabled:true,next_run_at:'2026-12-27'},
      {id:'S',seat_id:'ops',enabled:true,next_run_at:'2026-12-28'}]};
  assert.equal(model(data).work.map(row=>row.status).join(','),'delayed,failed,scheduled');
  assert.equal(model(data,{type:'routine',seat_id:'qa'}).work.length,1);
  assert.equal(model(data,{seat_id:'missing'}).work.length,0);
});

test('Dashboard links a failed execution to its run and falls back to case detail without an ID', () => {
  const output = {case_id:'C',status:'failed',created_at:'2026-12-26T11:59:00Z',headline:'Build failed'};
  const data = {cases:[{case_id:'C',recent_outputs:[output]}]};
  assert.equal(model(data).actions[0].path,'/cases/C');
  output.run_id = 'run/1';
  assert.equal(model(data).actions[0].path,'/cases/C?tab=runs&run=run%2F1');
  context.menus.push({path:'/work'});
  try {
    const action = model(data).actions[0];
    assert.equal(action.path,'/work/runs/run%2F1');
    assert.equal(action.reason,'Build failed');
  } finally {
    context.menus.pop();
  }
});

test('Latest receipt wins across releases, rollback and back-merge remain independent', () => {
  const receipt = (version, deployed_at) => ({stage_id:'prod',version,deployed_at});
  const data = {releases:[
    {release:{release_id:'v3',state:'testing',version:'v3'}},
    {release:{release_id:'v2',state:'released',deployment_receipts:[receipt('v2','2026-12-25')]}, back_merge:{status:'blocked',reason:'CI'}},
    {release:{release_id:'v1',state:'released',deployment_receipts:[receipt('v1','2026-12-21')]}}
  ]};
  const first = model(data);
  assert.equal(first.deployed.length,1);
  assert.equal(first.deployed[0].version,'v2');
  assert.equal(first.actions[0].reason,'CI');
  data.releases[1].back_merge.status='merged';
  assert.equal(model(data).actions.length,0);
  data.releases[1].release.state='rolled_back';
  data.releases[1].release.deployment={rollback_sha:'abc'};
  assert.equal(model(data).deployed[0].version,'abc');
});

test('CASE-NERV-967: action metadata omits single count and missing timestamp, labels meaningful times, and supports ko/en', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  const makeCtx = (locale, pack) => {
    const ctx = vm.createContext({register() {}, menus:[], lang: locale, t: (k, fb) => pack[k] || fb});
    vm.runInContext(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/15b-companion-workload-model.js'), 'utf8'), ctx);
    vm.runInContext(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/15c-dashboard-model.js'), 'utf8'), ctx);
    vm.runInContext(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8'), ctx);
    return ctx;
  };
  const koCtx = makeCtx('ko', ko);
  const enCtx = makeCtx('en', en);
  const ts = Date.parse('2026-12-26T12:00:00Z');

  // 1건 + 시각 누락 -> 완전 생략 (×1, —, · 모두 미표시)
  assert.equal(koCtx.formatDashActionMeta({count: 1, last: 0, timeKind: 'requested'}), '');
  assert.equal(enCtx.formatDashActionMeta({count: 1, last: 0, timeKind: 'occurred'}), '');

  // 1건 + 시각 있음 -> ×1 없이 의미 라벨 + 시각만 표시
  const singleReqKo = koCtx.formatDashActionMeta({count: 1, last: ts, timeKind: 'requested'});
  assert.match(singleReqKo, /^요청 /);
  assert.doesNotMatch(singleReqKo, /×1|—|·/);
  const singleOccEn = enCtx.formatDashActionMeta({count: 1, last: ts, timeKind: 'occurred'});
  assert.match(singleOccEn, /^Last occurred /);
  assert.doesNotMatch(singleOccEn, /×1|—|·/);

  // 중복(2건 이상) + 시각 누락 -> 중복 건수만 표시, 구분자/— 생략
  assert.equal(koCtx.formatDashActionMeta({count: 2, last: 0, timeKind: 'requested'}), '중복 ×2');
  assert.equal(enCtx.formatDashActionMeta({count: 3, last: 0, timeKind: 'occurred'}), 'Repeated ×3');

  // 중복(2건 이상) + 시각 있음 -> 중복 건수 · 의미 라벨 + 시각
  const dupKo = koCtx.formatDashActionMeta({count: 2, last: ts, timeKind: 'occurred'});
  assert.match(dupKo, /^중복 ×2 · 최근 발생 /);
  const dupEn = enCtx.formatDashActionMeta({count: 2, last: ts, timeKind: 'requested'});
  assert.match(dupEn, /^Repeated ×2 · Requested /);

  // 긴 케이스 ID 포함 시에도 집계/정렬/링크 유지
  const longId = 'CASE-VERY-LONG-IDENTIFIER-2026-REGRESSION-CHECK';
  const actions = koCtx.dashboardModel({at: ts, inbox: [{case_id: longId, decision_id: 'D1', kind: 'review', headline: 'Single approval', zone: 'secure'}]}, 'secure', 'nerv', {}).actions;
  assert.equal(actions.length, 1);
  assert.equal(actions[0].target, longId);
  assert.equal(actions[0].timeKind, 'requested');
  assert.equal(koCtx.formatDashActionMeta(actions[0]), '');
});

test('CASE-NERV-977: dashboard renders 1x4/2x2 KPI strip, prioritized actions before releases on mobile, separated live/candidate releases, and active work summary', () => {
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));

  // KPI strip: desktop 4-col, mobile 2x2
  assert.match(dashCss, /\.dash-metrics\s*\{[^}]*grid-template-columns:\s*repeat\(4,\s*minmax\(0,\s*1fr\)\)/);
  assert.match(dashCss, /@media\s*\(max-width:\s*880px\)[\s\S]*\.dash-metrics\s*\{[^}]*grid-template-columns:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/);

  // Actions rendered before releases in DOM order (mobile actions-first) and active-release status group (CASE-NERV-1499)
  const idxActions = dashJs.indexOf('dash-box dash-actions');
  const idxReleases = dashJs.indexOf('dash-box dash-releases');
  const idxActiveWork = dashJs.indexOf('dash-box dash-activeWork');
  assert.ok(idxActions > 0 && idxReleases > idxActions && idxActiveWork > idxReleases, 'DOM order must be actions -> releases -> activeWork');
  assert.match(dashJs, /dataset\.releaseGroup\s*=\s*"active"/);
  assert.match(dashJs, /dataset\.releaseGroup\s*=\s*"recent-live"/);
  assert.match(dashJs, /label\("gatesUnknown"\)/);
  assert.match(dashJs, /dash-view-all-work/);

  for (const key of ['dashboard.activeWork', 'dashboard.viewAllWork', 'dashboard.noActiveWork', 'dashboard.gatesPassed', 'dashboard.gatesUnknown', 'dashboard.unassigned']) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
});

test('CASE-NERV-1008 / CASE-NERV-1068: dashboard model produces companion rails, 7-day trend, release stage lineage, symmetric ko/en keys, and omits hill chart', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  const data = {
    cases: [
      {
        case_id: 'CASE-RUN', goal: 'Active run', state: 'cell_running', zone: 'secure', workspace_id: 'nerv', assigned_seat: 'dev-a',
        active_runs: [{run_id: 'R-1', seat_id: 'dev-a', updated_at: '2026-12-26T11:55:00Z'}],
        recent_outputs: [{case_id: 'CASE-RUN', run_id: 'R-0', seat_id: 'dev-a', status: 'succeeded', created_at: '2026-12-25T10:00:00Z'}]
      },
      {
        case_id: 'CASE-HOLD', goal: 'Held case', state: 'coordinating', zone: 'secure', workspace_id: 'nerv', assigned_seat: 'dev-b',
        dashboard: {held: true, checked: 2, attempts: 1, last_at: '2026-12-26T11:00:00Z'},
        recent_outputs: [{case_id: 'CASE-HOLD', run_id: 'R-FAIL', seat_id: 'dev-b', status: 'failed', created_at: '2026-12-26T10:30:00Z'}]
      },
      {case_id: 'CASE-IDLE', goal: 'Open idle', state: 'open', zone: 'secure', workspace_id: 'nerv', assigned_seat: 'idle-seat'}
    ],
    routines: [
      {id: 'RT-1', title: 'Hourly check', enabled: true, seat_id: 'dev-a', next_run_at: '2026-12-26T14:00:00Z'},
      {id: 'RT-IDLE', title: 'Paused', enabled: false, seat_id: 'idle-bot'}
    ],
    runs: [
      {run_id: 'RR-1', routine_id: 'RT-1', seat_id: 'dev-a', status: 'succeeded', started_at: '2026-12-26T08:00:00Z', finished_at: '2026-12-26T08:05:00Z'},
      {run_id: 'RR-2', routine_id: 'RT-1', seat_id: 'dev-a', status: 'failed', started_at: '2026-12-24T08:00:00Z', finished_at: '2026-12-24T08:05:00Z'}
    ],
    releases: [
      {
        release: {
          release_id: 'REL-1008', version: 'v0.10.101', state: 'testing',
          stage_upstreams: {prod: ['staging'], 'post-prod': ['prod']},
          stage_states: {staging: 'released', prod: 'testing', 'post-prod': 'pending'}
        },
        blocking_upstreams: {'post-prod': 'prod'},
        readiness: {milestones_total: 4, milestones_passed: 3, blockers: ['prod']}
      }
    ]
  };

  const m = model(data);

  // 1. Duplicate companion activity rails removed (CASE-NERV-1097)
  assert.equal(m.rails, undefined);
  for (const key of ['dashboard.rails', 'dashboard.railsWindow', 'dashboard.railsNow', 'dashboard.railsEmpty', 'dashboard.railsIdle']) {
    assert.equal(ko[key], undefined, `removed ko key ${key} must not linger`);
    assert.equal(en[key], undefined, `removed en key ${key} must not linger`);
  }
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');
  assert.doesNotMatch(dashJs, /dashboardCompanionRails|dash-rails|dash-rail-/);
  assert.doesNotMatch(dashCss, /\.dash-rail-|\.dash-rails/);

  // 2. Hill chart removed (CASE-NERV-1068)
  assert.equal(m.hill, undefined);
  assert.equal(ko['dashboard.hill'], undefined);
  assert.equal(en['dashboard.hill'], undefined);

  // 3. Unused 7-day trend computation & i18n keys removed (CASE-NERV-1145)
  assert.equal(m.trend, undefined);
  assert.doesNotMatch(dashJs, /function dashboardDailyTrend\(/);
  for (const key of ['dashboard.flowRatio', 'dashboard.trend7d', 'dashboard.trendEmpty', 'dashboard.trendOk', 'dashboard.trendFail']) {
    assert.equal(ko[key], undefined, `removed ko key ${key} must not linger`);
    assert.equal(en[key], undefined, `removed en key ${key} must not linger`);
  }

  // 4. Release stage lineage
  const rel = m.pipeline.find(p => p.version === 'v0.10.101');
  assert.ok(rel && Array.isArray(rel.stages));
  assert.deepEqual(Array.from(rel.stages, s => s.stage), ['staging', 'prod', 'post-prod']);
  assert.equal(rel.stages[0].tone, 'done');
  assert.equal(rel.stages[1].tone, 'active');
  assert.equal(rel.stages[2].tone, 'blocked');

  // 5. Symmetric KO/EN key for remaining dashboard stageBar label
  assert.ok(ko['dashboard.stageBar'] && ko['dashboard.stageBar'].trim(), 'missing ko key dashboard.stageBar');
  assert.ok(en['dashboard.stageBar'] && en['dashboard.stageBar'].trim(), 'missing en key dashboard.stageBar');
});

test('CASE-NERV-1061: dashboard fetches companion_workloads, shares nerv.companion_order storage with /agents, deduplicates buckets, and reconciles workloads in-place', () => {
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const agentsJava = fs.readFileSync(path.join(__dirname, '../agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), 'utf8');
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));

  // 1. Storage key prefix matches AgentsWorkloadMatrix.java exactly
  assert.match(dashJs, /DASH_WORKLOAD_ORDER_PREFIX\s*=\s*"nerv\.companion_order\."/);
  assert.match(agentsJava, /ORDER_STORAGE_PREFIX\s*=\s*"nerv\.companion_order\."/);
  assert.match(agentsJava, /customSeatOrder\s*=\s*(?:loadCustomOrder\(scopeKey\)|loadOrderFromHost\()/);

  // 2. Stable panel shell ("dashboard-shell", "v1") and workloads mount ("dashboard-workloads", "v1") with in-place reconciliation
  assert.match(dashJs, /renderPanel\(\$\("nerv-view"\),\s*"dashboard-shell",\s*"v1"/);
  assert.match(dashJs, /renderPanel\(workloadsSlot,\s*"dashboard-workloads",\s*"v1"/);
  assert.match(dashJs, /reconcileDashWorkloadMatrix\(/);
  assert.match(dashJs, /reads\.agents\s*=\s*"agents"\s*\+\s*scope/);
  assert.ok(ko['dashboard.agents'] && ko['dashboard.agents'].trim(), 'missing ko dashboard.agents');
  assert.ok(en['dashboard.agents'] && en['dashboard.agents'].trim(), 'missing en dashboard.agents');

  // 3. Shared localStorage ordering & deterministic tie-breaking
  const store = new Map();
  const mockStorage = {
    getItem: k => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
    removeItem: k => store.delete(k)
  };
  const ctx = vm.createContext({register() {}, menus: [], localStorage: mockStorage, t: (_, fb) => fb});
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/15b-companion-workload-model.js'), 'utf8'), ctx);
  vm.runInContext(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/15c-dashboard-model.js'), 'utf8'), ctx);
  vm.runInContext(dashJs, ctx);

  const scopeKey = ctx.dashWorkloadScopeKey('secure', 'nerv');
  assert.equal(scopeKey, 'secure.nerv');
  ctx.saveDashCompanionOrder(scopeKey, ['zeta', 'alpha']);
  assert.equal(store.get('nerv.companion_order.secure.nerv'), '["zeta","alpha"]');
  assert.deepEqual(Array.from(ctx.loadDashCompanionOrder(scopeKey)), ['zeta', 'alpha']);

  const rows = [
    {seat_id: 'beta', status: 'running'},
    {seat_id: 'alpha', status: 'idle'},
    {seat_id: 'zeta', status: 'scheduled'},
    {seat_id: 'gamma', status: 'running'}
  ];
  // Custom order first, then deterministic seat_id ascending regardless of running/idle status
  const sorted = ctx.sortDashWorkloads(rows, ctx.loadDashCompanionOrder(scopeKey));
  assert.deepEqual(Array.from(sorted, r => r.seat_id), ['zeta', 'alpha', 'beta', 'gamma']);

  ctx.clearDashCompanionOrder(scopeKey);
  assert.deepEqual(Array.from(ctx.loadDashCompanionOrder(scopeKey)), []);
  const defaultSorted = ctx.sortDashWorkloads(rows, []);
  assert.deepEqual(Array.from(defaultSorted, r => r.seat_id), ['alpha', 'beta', 'gamma', 'zeta']);

  // 4. Defensive per-row bucket deduplication (priority: running > done > queued)
  const buckets = ctx.deduplicateDashWorkloadBuckets({
    current_work: [{kind: 'case', id: 'CASE-1', title: 'Run'}],
    recent_work: [{kind: 'case', id: 'CASE-1', title: 'Dup'}, {kind: 'case', id: 'CASE-2', title: 'Done'}],
    upcoming_work: [{kind: 'case', id: 'CASE-2', title: 'Dup2'}, {kind: 'routine', id: 'RT-1', title: 'Cron'}],
    recent_total: 2,
    upcoming_total: 2
  });
  assert.deepEqual(Array.from(buckets.currentItems, x => x.id), ['CASE-1']);
  assert.deepEqual(Array.from(buckets.recentItems, x => x.id), ['CASE-2']);
  assert.deepEqual(Array.from(buckets.upcomingItems, x => x.id), ['RT-1']);
  assert.equal(buckets.recentTotal, 1);
  assert.equal(buckets.upcomingTotal, 1);
});

test('CASE-NERV-1095 / CASE-NERV-1132: workloads-first layout, 4-KPI flow semantic tones, duplicate activeWork removal, compact mobile releases, and MD3 semantic colors', () => {
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));

  // 0. Flow KPI 4-status semantic tones (running=info, delayed=warn, failed>0=error, failed=0=neutral, scheduled=neutral)
  assert.equal(context.dashFlowKpiTone('running', 2), 'info');
  assert.equal(context.dashFlowKpiTone('running', 0), 'info');
  assert.equal(context.dashFlowKpiTone('delayed', 1), 'warn');
  assert.equal(context.dashFlowKpiTone('failed', 3), 'error');
  assert.equal(context.dashFlowKpiTone('failed', 0), 'neutral');
  assert.equal(context.dashFlowKpiTone('scheduled', 4), 'neutral');

  // 1. summarizeDashReleaseBlockers caps to 2 visible items and counts overflow
  const s = context.summarizeDashReleaseBlockers({
    back: 'blocked',
    reason: 'conflict',
    blockers: ['b1', 'b2', 'b3', 'b4', 'b5', 'b6']
  }, 'Back-merge');
  assert.equal(s.total, 7);
  assert.deepEqual(Array.from(s.visible), ['Back-merge · blocked · conflict', 'b1']);
  assert.equal(s.hiddenCount, 5);

  const sSmall = context.summarizeDashReleaseBlockers({blockers: ['only-one', 'only-one']}, 'Back-merge');
  assert.equal(sSmall.total, 1);
  assert.deepEqual(Array.from(sSmall.visible), ['only-one']);
  assert.equal(sSmall.hiddenCount, 0);

  // 2. Semantic release state tones & prioritization
  assert.equal(context.dashReleaseStateTone({state: 'deploy_failed'}), 'failed');
  assert.equal(context.dashReleaseStateTone({state: 'testing', blockers: ['staging']}), 'blocked');
  assert.equal(context.dashReleaseStateTone({state: 'released', blockers: []}), 'done');
  assert.equal(context.dashReleaseStateTone({state: 'testing', blockers: []}), 'active');
  const ordered = context.prioritizeDashReleases([
    {id: 'done', state: 'released', blockers: []},
    {id: 'act', state: 'testing', blockers: []},
    {id: 'blk', state: 'testing', blockers: ['x']},
    {id: 'fail', state: 'deploy_failed', blockers: []}
  ]);
  assert.deepEqual(Array.from(ordered, r => r.id), ['fail', 'blk', 'act', 'done']);

  // 3. CASE-NERV-1575: overview (Work Flow) slot sits directly below topbar, followed by workloads -> signals -> details -> extensions; duplicate activeWork suppressed when hasWorkloads
  const idxTopbarSlot = dashJs.indexOf('dataset.dashSlot = "topbar"');
  const idxOverviewSlot = dashJs.indexOf('dataset.dashSlot = "overview"');
  const idxWorkloadsSlot = dashJs.indexOf('dataset.dashSlot = "workloads"');
  const idxSignalsSlot = dashJs.indexOf('dataset.dashSlot = "signals"');
  const idxDetailsSlot = dashJs.indexOf('dataset.dashSlot = "details"');
  const idxExtensionsSlot = dashJs.indexOf('dataset.dashSlot = "extensions"');
  assert.ok(
    idxTopbarSlot > 0 && idxOverviewSlot > idxTopbarSlot && idxWorkloadsSlot > idxOverviewSlot
      && idxSignalsSlot > idxWorkloadsSlot && idxDetailsSlot > idxSignalsSlot && idxExtensionsSlot > idxDetailsSlot,
    'CASE-NERV-1575: dashboard slots must follow topbar -> overview -> workloads -> signals -> details -> extensions'
  );
  assert.match(dashJs, /dash-box dash-flow/);
  assert.match(dashJs, /metric\.dataset\.tone\s*=\s*tone/);
  assert.match(dashJs, /if \((?:list \|\| )?hasWorkloads\)\s*\{\s*if \(detailsSlot\) detailsSlot\.replaceChildren\(\);/);
  assert.match(dashJs, /add\(gateRow,\s*"md-linear-progress",\s*"dash-gate-bar"\)/);
  assert.match(dashJs, /dash-release-state-badge/);
  assert.match(dashJs, /dash-release-focus-blockers/);
  assert.match(dashJs, /dash-release-others-strip/);

  // 4. CSS semantic tones (light + dark) & mobile compact rules
  assert.match(dashCss, /\.dash \.dash-metrics a\.dash-kpi\[data-tone="info"\]/);
  assert.match(dashCss, /\.dash \.dash-metrics a\.dash-kpi\[data-tone="warn"\]/);
  assert.match(dashCss, /\.dash \.dash-metrics a\.dash-kpi\[data-tone="error"\]/);
  assert.match(dashCss, /\.dash \.dash-metrics a\.dash-kpi\[data-tone="neutral"\]/);
  assert.match(dashCss, /:root\[color-theme="dark"\] \.dash/);
  assert.match(dashCss, /\.dash-actions \.dash-row\[data-tone="error"\]/);
  assert.match(dashCss, /\.dash-release-state-badge\[data-tone="done"\]/);
  assert.match(dashCss, /\.dash-gate-progress \.dash-gate-bar\[data-tone="failed"\]/);
  assert.doesNotMatch(dashCss, /max-height:\s*308px/, 'CASE-NERV-1398: desktop Action Required and Releases must not clip inside 308px scroll box');
  assert.doesNotMatch(dashCss, /max-height:\s*420px/, 'CASE-NERV-1398: mobile Releases must not clip inside 420px scroll box');

  // 5. Symmetric KO/EN i18n keys
  for (const key of ['dashboard.moreBlockers', 'dashboard.viewAllReleases', 'dashboard.blockersCount', 'dashboard.moreReleases', 'dashboard.moreStages']) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
});

test('CASE-NERV-1283: dashboard cards adopt NERV HUD sharp shape tokens, corner reticle, section header counts, and color-theme dark selectors', () => {
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');

  // Must use MD3/NERV shape tokens (0px in NERV theme) instead of hardcoded rounded radii
  assert.doesNotMatch(dashCss, /border-radius\s*:\s*(?:7|12|14|16|20|22)px/, '23-dashboard.css must not hardcode rounded px radii');
  assert.doesNotMatch(dashCss, /--md-sys-shape-corner-full|9999px/, '23-dashboard.css must not use pill 9999px radii on NERV HUD badges');
  assert.match(dashCss, /\.dash-box\s*\{[\s\S]*?border-radius:\s*var\(--md-sys-shape-corner-large,\s*0px\)/, '.dash-box must use shape-corner-large token');
  assert.match(dashCss, /\.dash-box::before\s*\{[\s\S]*?border-top:\s*2px solid var\(--nerv-orange/, '.dash-box must render NERV tactical corner bracket');
  assert.match(dashCss, /:root\[color-theme="dark"\] \.dash\s*\{/, 'dark theme must match color-theme="dark"');
  assert.match(dashCss, /:root:not\(\[color-theme="light"\]\) \.dash\s*\{/, 'prefers-color-scheme dark must guard color-theme="light"');
  assert.doesNotMatch(dashCss, /data-theme/, '23-dashboard.css must not use data-theme');
  assert.match(dashJs, /dash-section-count/, '16-dashboard.js must render section count badges in dashboard-actions and dashboard-releases headers');

  // IA & operator workflow improvements: eyebrow HUD headers, mobile priority order, filter reset, inbox shortcut, structured empty/error states
  assert.match(dashJs, /add\(flowHead,\s*"p",\s*"eyebrow",\s*"WORK FLOW"\)/);
  assert.match(dashJs, /add\(titleStack,\s*"p",\s*"eyebrow",\s*"ACTION REQUIRED"\)/);
  assert.match(dashJs, /add\(titleStack,\s*"p",\s*"eyebrow",\s*"RELEASE PIPELINE"\)/);
  assert.match(dashJs, /dash-filter-reset-btn/, 'active filters must expose one-click reset button');
  assert.match(dashJs, /dashboard\.openInbox/, 'Action Required header must expose direct Decision Inbox shortcut');
  assert.match(dashJs, /dash-empty-state/, 'empty sections must render structured tactical empty state');
  assert.match(dashJs, /dash-error-state/, 'error sections must render structured error state with inline retry');
  assert.match(dashCss, /@media\(max-width:880px\)[\s\S]*\.dash-grid\s*>\s*\.dash-flow\s*\{\s*order:\s*-1;\s*\}/, 'CASE-NERV-1575: mobile must keep Work Flow at the top of overview grid');

  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of ['dashboard.openInbox', 'dashboard.resetFilters', 'dashboard.retry', 'dashboard.urgentCount', 'dashboard.blockedSummary']) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
});

test('CASE-NERV-1575: dashboard unifies semantic status colors (--dash-info/success/warn/error) across flow-node, workload-kcard, and dashboard cards', () => {
  const cssDir = path.join(__dirname, '../shell-ui/src/main/webapp/css');
  const tokensCss = fs.readFileSync(path.join(cssDir, '00-tokens.css'), 'utf8');
  const dashCss = fs.readFileSync(path.join(cssDir, '23-dashboard.css'), 'utf8');
  const graphCss = fs.readFileSync(path.join(cssDir, '10-graphs-and-matrix.css'), 'utf8');
  const workloadCss = fs.readFileSync(path.join(cssDir, '26-companions-workloads.css'), 'utf8');

  // CASE-NERV-1578: Single Source of Truth in 00-tokens.css; --dash-* delegates to --nerv-status-*
  assert.match(tokensCss, /--nerv-status-info-accent:\s*#1565c0;/);
  assert.match(tokensCss, /--nerv-status-info-accent:\s*#64b5f6;/);
  assert.match(tokensCss, /--nerv-status-success-accent:\s*#1d7a46;/);
  assert.match(tokensCss, /--nerv-status-success-accent:\s*#52c77b;/);
  assert.match(dashCss, /--dash-info-accent:\s*var\(--nerv-status-info-accent\);/);
  assert.match(dashCss, /--dash-success-accent:\s*var\(--nerv-status-success-accent\);/);

  // Flow graph nodes & edges inherit unified --dash-* semantic tokens inside .dash
  assert.match(graphCss, /\.flow-node\[data-tone="active"\] \.flow-node-box \{ stroke: var\(--dash-info-accent,/);
  assert.match(graphCss, /\.flow-node\[data-tone="done"\] \.flow-node-pill \{ fill: var\(--dash-success-bg,/);
  assert.match(graphCss, /\.flow-node\[data-tone="warn"\] \.flow-node-pill \{ fill: var\(--dash-warn-bg,/);
  assert.match(graphCss, /\.flow-node\[data-tone="error"\] \.flow-node-pill \{ fill: var\(--dash-error-bg,/);

  // Workload cards on /dashboard use unified --dash-* semantic tokens (queued uses neutral, distinct from warn)
  assert.match(workloadCss, /\.workload-kcard\.is-running[\s\S]*?border-left-color:\s*var\(--dash-info-accent,/);
  assert.match(workloadCss, /\.workload-kcard\.is-queued[\s\S]*?border-left-color:\s*var\(--dash-neutral-accent,/);
  assert.match(workloadCss, /\.workload-kcard-state\[data-tone="neutral"\][\s\S]*?color:\s*var\(--dash-neutral-label,/);
  assert.match(workloadCss, /\.workload-kcard\.is-done[\s\S]*?border-left-color:\s*var\(--dash-success-accent,/);
  assert.match(workloadCss, /\.workload-kcard\.is-error[\s\S]*?border-left-color:\s*var\(--dash-error-accent,/);
});

test('CASE-NERV-1279: dashboard and all shell CSS use color-theme attribute selectors with zero data-theme typos', () => {
  const cssDir = path.join(__dirname, '../shell-ui/src/main/webapp/css');
  const dashCss = fs.readFileSync(path.join(cssDir, '23-dashboard.css'), 'utf8');
  const bundledCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(dashCss, /:root\[color-theme="dark"\] \.dash\s*\{/, '23-dashboard.css must match :root[color-theme="dark"] .dash');
  assert.match(dashCss, /@media \(prefers-color-scheme: dark\)\s*\{\s*:root:not\(\[color-theme="light"\]\) \.dash\s*\{/, '23-dashboard.css must guard prefers-color-scheme with :root:not([color-theme="light"]) .dash');
  assert.doesNotMatch(bundledCss, /data-theme/, 'assembled console.css must not contain data-theme selectors');

  for (const file of fs.readdirSync(cssDir).filter(f => f.endsWith('.css'))) {
    const src = fs.readFileSync(path.join(cssDir, file), 'utf8');
    assert.doesNotMatch(src, /data-theme/, `${file} must use color-theme instead of data-theme`);
  }
});

test('CASE-NERV-1150: dashboard uses stable per-section signatures excluding data.at/latest_output, patches topbar in-place, and splits grid sections cleanly', () => {
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');

  assert.match(dashJs, /renderPanel\(topbarSlot,\s*"dashboard-topbar",\s*"v1"/, 'dashboard-topbar must mount once with static key v1');
  assert.match(dashJs, /renderPanel\(overviewSlot,\s*"dashboard-grid-shell",\s*"v1"/, 'dashboard-grid-shell must mount once with static key v1');
  assert.match(dashJs, /renderPanel\(grid,\s*"dashboard-flow",\s*flowSig/);
  assert.match(dashJs, /renderPanel\(grid,\s*"dashboard-actions",\s*actionsSig/);
  assert.match(dashJs, /renderPanel\(grid,\s*"dashboard-releases",\s*releasesSig/);
  assert.match(dashJs, /renderPanel\(detailsSlot,\s*"dashboard-details",\s*detailsSig/);
  assert.doesNotMatch(dashJs, /const overviewKey\s*=\s*JSON\.stringify\(\{\.\.\.data/, 'must not hash raw data with volatile data.at/latest_output');

  const baseData = (overrides = {}) => ({
    at: overrides.at ?? 1700000000000,
    errors: overrides.errors ?? [],
    cases: [{
      case_id: 'CASE-101',
      goal: 'Running work',
      state: 'cell_running',
      zone: 'secure',
      workspace_id: 'nerv',
      assigned_seat: 'ui-ux',
      updated_at: overrides.updatedAt ?? '2026-12-29T00:00:00Z',
      active_runs: [{ run_id: 'RUN-1', latest_output: overrides.latestOutput ?? 'chunk 1', updated_at: overrides.updatedAt ?? '2026-12-29T00:00:00Z' }]
    }],
    runs: [],
    routines: [],
    decisions: [],
    releases: [{
      release: { release_id: 'REL-1', version: 'v0.10.105', state: 'testing', deployment: { candidate_sha: 'abcdef01' } },
      readiness: { milestones_passed: overrides.passed ?? 2, milestones_total: 4, blockers: ['staging'] }
    }],
    seats: { 'ui-ux': { seat_id: 'ui-ux', display_name: 'UI/UX' } }
  });

  const makeSigs = (d, lang = 'ko') => {
    context.lang = lang;
    const model = context.dashboardModel(d, 'secure', 'nerv', { type: '', seat_id: '', status: '' });
    return context.buildDashboardSectionSignatures({
      model,
      data: d,
      list: false,
      filters: { type: '', seat_id: '', status: '' },
      incomplete: false,
      hasWorkloads: false,
      seatName: id => (id === 'ui-ux' ? 'UI/UX' : id),
      hasWorkMenu: true,
      hasReleasesMenu: true,
      label: k => k,
      lang
    });
  };

  const s1 = makeSigs(baseData({ at: 1000, latestOutput: 'line 1', updatedAt: '2026-12-29T00:00:01Z' }));
  const s2 = makeSigs(baseData({ at: 9999, latestOutput: 'line 2 streaming...', updatedAt: '2026-12-29T00:00:59Z' }));
  assert.equal(s1.flowSig, s2.flowSig, 'flowSig must ignore data.at and latest_output');
  assert.equal(s1.actionsSig, s2.actionsSig, 'actionsSig must ignore data.at and latest_output');
  assert.equal(s1.releasesSig, s2.releasesSig, 'releasesSig must ignore data.at and latest_output');
  assert.equal(s1.detailsSig, s2.detailsSig, 'detailsSig must ignore data.at and latest_output');

  const sRel = makeSigs(baseData({ at: 9999, passed: 4 }));
  assert.notEqual(s1.releasesSig, sRel.releasesSig, 'releasesSig must change when release readiness changes');
  assert.equal(s1.flowSig, sRel.flowSig, 'flowSig must remain unchanged on release-only change');
  assert.equal(s1.actionsSig, sRel.actionsSig, 'actionsSig must remain unchanged on release-only change');

  const sEn = makeSigs(baseData({ at: 1000 }), 'en');
  assert.notEqual(s1.flowSig, sEn.flowSig, 'signatures must update when lang changes');
  assert.notEqual(s1.releasesSig, sEn.releasesSig, 'releasesSig must update when lang changes');
});

test('CASE-NERV-1211: dashboard flow KPI palette uses calm MD3 tonal surface tokens and 3px left semantic accent bar with AA contrast', () => {
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');

  // Legacy high-saturation fills must be removed
  for (const glaring of ['#dff3ec', '#fef3c7', '#0e3d30', '#3d2808']) {
    assert.ok(!dashCss.includes(glaring), `glaring legacy KPI color ${glaring} must not remain in 23-dashboard.css`);
  }

  // Calm tonal surface tokens + left semantic accent bar (CASE-NERV-1575 / CASE-NERV-1578: single source in 00-tokens.css)
  const tokensCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/00-tokens.css'), 'utf8');
  assert.match(tokensCss, /--nerv-status-info-bg:\s*#eef5fc;/);
  assert.match(tokensCss, /--nerv-status-warn-bg:\s*#f9f6f0;/);
  assert.match(tokensCss, /--nerv-status-error-bg:\s*#faf2f2;/);
  assert.match(tokensCss, /--nerv-status-info-accent:\s*#1565c0;/);
  assert.match(dashCss, /--dash-info-bg:\s*var\(--nerv-status-info-bg\);/);
  assert.match(dashCss, /--dash-warn-bg:\s*var\(--nerv-status-warn-bg\);/);
  assert.match(dashCss, /--dash-error-bg:\s*var\(--nerv-status-error-bg\);/);
  assert.match(dashCss, /--dash-info-accent:\s*var\(--nerv-status-info-accent\);/);
  assert.match(dashCss, /border-inline-start:\s*3px solid var\(--md-sys-color-outline-variant\);/);
  assert.match(dashCss, /border-inline-start-color:\s*var\(--dash-info-accent\);/);
  assert.match(dashCss, /border-inline-start-color:\s*var\(--dash-warn-accent\);/);
  assert.match(dashCss, /border-inline-start-color:\s*var\(--dash-error-accent\);/);

  // Programmatic WCAG AA (>= 4.5:1) verification on all defined light & dark hex pairs
  const lum = (hex) => {
    const rgb = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255)
      .map(c => (c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4)));
    return 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2];
  };
  const ratio = (a, b) => {
    const la = lum(a), lb = lum(b);
    return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
  };
  const pairs = [
    ['light info fg', '#0b4f8a', '#eef5fc'],
    ['light info label', '#2c4c6b', '#eef5fc'],
    ['light success fg', '#175c35', '#f1f7f3'],
    ['light success label', '#2f5940', '#f1f7f3'],
    ['light warn fg', '#8a4b08', '#f9f6f0'],
    ['light warn label', '#5c4628', '#f9f6f0'],
    ['light error fg', '#9e2424', '#faf2f2'],
    ['light error label', '#633535', '#faf2f2'],
    ['dark info fg', '#90caf9', '#152230'],
    ['dark info label', '#b6cde0', '#152230'],
    ['dark success fg', '#8ee3a8', '#16241c'],
    ['dark success label', '#b4d6be', '#16241c'],
    ['dark warn fg', '#f2c97d', '#231f18'],
    ['dark warn label', '#d6c4a8', '#231f18'],
    ['dark error fg', '#ffb4ab', '#261a1b'],
    ['dark error label', '#dfc0be', '#261a1b']
  ];
  for (const [name, fg, bg] of pairs) {
    const cr = ratio(fg, bg);
    assert.ok(cr >= 4.5, `${name} (${fg} on ${bg}) contrast ${cr.toFixed(2)}:1 must be >= 4.5:1`);
  }
});

test('CASE-NERV-1398: top operational signal strip aligns running count with workloads, Action Required opens inline inbox drawer, and Releases compresses live deployments to header badges', () => {
  const dashJs = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const dashCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/23-dashboard.css'), 'utf8');
  const ko = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/i18n/language.en.json'), 'utf8'));

  // 1. Signal strip aligns running count with companion_workloads current_work even when flow work has 0 running
  const d = {
    at,
    cases: [
      { case_id: 'CASE-BLK', goal: 'Fix staging gate', state: 'blocked', zone: 'secure', assigned_seat: 'orders-api', retry_blocker: 'staging check failed', dashboard: { checked: 1 } }
    ],
    routines: [],
    runs: [],
    inbox: [{ decision_id: 'DEC-1', case_id: 'CASE-18', kind: 'review', headline: 'Approve export', zone: 'secure', risk_tier: 'high' }],
    releases: [{
      release: { release_id: 'REL-1', version: 'v1.8.0', state: 'testing', deployment_receipts: [{ stage_id: 'orders-api', version: 'v1.7.2', deployed_at: '2026-12-25T08:00:00Z' }] },
      readiness: { milestones_passed: 2, milestones_total: 4, blockers: ['staging gate failed'] }
    }],
    companion_workloads: [
      { seat_id: 'orders-api', current_work: [{ kind: 'case', id: 'CASE-09', title: 'Fix token race' }] },
      { seat_id: 'platform-architect', current_work: [{ kind: 'case', id: 'CASE-18', title: 'Pricing API' }] }
    ]
  };
  const m = model(d);
  const approvalAct = m.actions.find(a => a.actionKind === 'approval');
  const blockedAct = m.actions.find(a => a.actionKind === 'blocked');
  assert.equal(approvalAct?.decisionId, 'DEC-1', 'approval action must carry decisionId for inline inbox drawer');
  assert.equal(blockedAct?.caseId, 'CASE-BLK', 'blocked action must carry caseId for inline retry');
  assert.equal(blockedAct?.seatId, 'orders-api', 'blocked action must carry seatId for retry');

  const signals = context.NervDashboardModel.buildSignalStripItems({
    model: m,
    workloads: d.companion_workloads,
    incomplete: false,
    loading: false,
    hasInboxMenu: true,
    hasReleasesMenu: true,
    hasWorkMenu: true
  });
  const byKey = Object.fromEntries(signals.map(s => [s.key, s]));
  assert.equal(byKey.actions.count, 2);
  assert.equal(byKey.actions.path, '/inbox?filter=all');
  assert.equal(byKey.releaseBlocked.count, 1);
  assert.equal(byKey.releaseBlocked.path, '/releases?filter=blocked', 'releaseBlocked signal must navigate to filtered /releases?filter=blocked');
  assert.equal(byKey.delayed.path, '/work/runs?flow=1&status=delayed');
  assert.equal(byKey.running.count, 2, 'signal strip running count must align with companion_workloads current_work');
  assert.equal(byKey.running.path, '/work/runs?flow=1&status=running');
  assert.equal(byKey.running.tone, 'info');
  assert.equal(byKey.failed.count, 0);
  assert.equal(byKey.failed.path, '/work/runs?flow=1&status=failed');
  assert.equal(byKey.failed.zero, true);
  assert.equal(byKey.failed.tone, 'neutral');
  assert.equal(byKey.scheduled.path, '/work/runs?flow=1&status=scheduled');

  // 2. Renderer & CSS contracts (CASE-NERV-1528 + CASE-NERV-1501 + CASE-NERV-1499: pure bottleneck summary with zero per-item rows; single top-priority active release focus board + 1-line others strip)
  assert.doesNotMatch(dashJs, /renderPanel\(signalsSlot,\s*"dashboard-signals"/);
  assert.doesNotMatch(dashJs, /dash-bottleneck-row/);
  assert.doesNotMatch(dashJs, /dash-actions-overflow-link/);
  assert.doesNotMatch(dashJs, /dash-release-more-fold/);
  assert.match(dashJs, /dash-bottleneck-summary/);
  assert.match(dashJs, /dash-bottleneck-kpis/);
  assert.match(dashJs, /dash-bottleneck-bar/);
  assert.match(dashJs, /dash-bottleneck-cats/);
  assert.match(dashJs, /dash-healthy-state/);
  assert.match(dashJs, /dash-flow-ratio/);
  assert.match(dashJs, /dash-flow-trend/);
  assert.match(dashJs, /dash-release-focus/);
  assert.match(dashJs, /dash-release-focus-metrics/);
  assert.match(dashJs, /dash-release-others-strip/);
  assert.match(dashJs, /dash-release-recent-live/);
  assert.match(dashJs, /dash-release-next-action/);
  assert.match(dashCss, /\.dash-bottleneck-summary\s*\{/);
  assert.match(dashCss, /\.dash-bottleneck-kpis\s*\{/);
  assert.match(dashCss, /\.dash-release-focus\s*\{/);
  assert.match(dashCss, /\.dash-release-others-strip\s*\{/);
  assert.match(dashCss, /\.dash-flow-trend\s*\{/);
  assert.match(dashCss, /\.dash-release-recent-live\s*\{/);

  for (const key of [
    'dashboard.noActiveRelease',
    'dashboard.planRelease',
    'dashboard.recentLive',
    'dashboard.currentStage',
    'dashboard.includedCases',
    'dashboard.includedPrs',
    'dashboard.nextAction',
    'dashboard.inspectDetail',
    'dashboard.milestonesRunning',
    'dashboard.milestonesFailed',
    'dashboard.releaseNextFixGate',
    'dashboard.releaseNextWaitGate',
    'dashboard.releaseNextDeploy',
    'dashboard.bottleneckHealthy',
    'dashboard.longestWait',
    'dashboard.affectedScope',
    'dashboard.catRelease',
    'dashboard.catApproval',
    'dashboard.catBlocked',
    'dashboard.metricTotal',
    'dashboard.metricUrgent',
    'dashboard.metricLongestWait',
    'dashboard.metricAffected',
    'dashboard.otherActiveReleases',
    'dashboard.focusGates',
    'dashboard.focusCases',
    'dashboard.focusPrs',
    'dashboard.workStatusMix',
    'dashboard.workTrend7d',
    'dashboard.moreActions'
  ]) {
    assert.ok(ko[key] && ko[key].trim(), `missing ko key ${key}`);
    assert.ok(en[key] && en[key].trim(), `missing en key ${key}`);
  }
});

test('CASE-NERV-1499: dashboard release model computes active stage, milestone breakdown, included cases/PRs, and next action', () => {
  const data = {
    at: Date.parse('2026-12-31T12:00:00Z'),
    cases: [
      { case_id: 'CASE-1', goal: 'Done case', state: 'verified', zone: 'secure', workspace_id: 'nerv' },
      { case_id: 'CASE-2', goal: 'Running case', state: 'cell_running', zone: 'secure', workspace_id: 'nerv' }
    ],
    releases: [
      {
        release: {
          release_id: 'REL-112',
          version: 'v0.10.112',
          release_branch: 'release/v0.10.112',
          state: 'testing',
          zone: 'secure',
          workspace_id: 'nerv',
          included_cases: ['CASE-1', 'CASE-2', 'CASE-3'],
          stage_upstreams: { 'nerv-prod': ['nerv-staging'] },
          stage_states: { 'nerv-staging': 'released', 'nerv-prod': 'testing' },
          deployment: { candidate_sha: '826773426a946a2932fb7610e1d12047b296dfa5' },
          test_schedule: [
            { milestone_id: 'm1', title: 'unit', status: 'passed' },
            { milestone_id: 'm2', title: 'e2e', status: 'running' },
            { milestone_id: 'm3', title: 'smoke', status: 'pending' }
          ]
        },
        readiness: { ready: false, milestones_passed: 1, milestones_total: 3, blockers: [] },
        pr_report: { total: 4, merged: 3, open: 1 }
      }
    ],
    decisions: [],
    routines: [],
    runs: [],
    warnings: [],
    errors: []
  };
  const m = model(data);
  assert.equal(m.pipeline.length, 1);
  const rel = m.pipeline[0];
  assert.equal(rel.branch, 'release/v0.10.112');
  assert.equal(rel.currentStage.stage, 'nerv-prod');
  assert.equal(rel.currentStage.tone, 'active');
  assert.deepEqual({ ...rel.milestoneSummary }, { passed: 1, running: 1, failed: 0, blocked: 0, pending: 1, total: 3 });
  assert.deepEqual({ ...rel.caseSummary }, { total: 3, known: 2, done: 1, running: 1, blocked: 0 });
  assert.deepEqual({ ...rel.prSummary }, { merged: 3, open: 1, total: 4 });
  assert.equal(rel.nextAction, 'releaseNextWaitGate');
});

test('CASE-NERV-1501: summarizeBottlenecks aggregates category counts, urgent count, affected scope, and longest wait', () => {
  const nowMs = Date.parse('2026-12-31T12:00:00Z');
  const summary = context.NervDashboardModel.summarizeBottlenecks([
    { target: 'REL-1', rank: 0, actionKind: 'release', first: Date.parse('2026-12-31T09:50:00Z') },
    { target: 'CASE-1', rank: 1, actionKind: 'decision', decisionId: 'dec-1', first: Date.parse('2026-12-31T11:00:00Z') },
    { target: 'CASE-1', rank: 1, actionKind: 'decision', decisionId: 'dec-2', first: Date.parse('2026-12-31T11:30:00Z') },
    { target: 'CASE-2', rank: 2, actionKind: 'blocked', first: Date.parse('2026-12-31T11:45:00Z') }
  ], nowMs);
  assert.equal(summary.total, 4);
  assert.equal(summary.urgent, 1);
  assert.equal(summary.affectedTargets, 3);
  assert.equal(summary.longestWaitMs, 130 * 60000);
  assert.deepEqual(JSON.parse(JSON.stringify(summary.categories)), { release: 1, approval: 2, blocked: 1 });
  assert.equal(context.NervDashboardModel.formatWaitDuration(summary.longestWaitMs), '2h 10m');
});

test('CASE-NERV-1501: summarizeWorkTrend7d buckets 7-day completed/failed runs cleanly', () => {
  const nowMs = Date.parse('2026-12-31T12:00:00Z');
  const trend = context.NervDashboardModel.summarizeWorkTrend7d([
    { status: 'done', finished_at: '2026-12-31T10:00:00Z' },
    { status: 'failed', at: Date.parse('2026-12-31T08:00:00Z') },
    { status: 'done', started_at: '2026-12-28T09:00:00Z' },
    { status: 'done', created_at: '2026-12-20T09:00:00Z' } // outside 7d window
  ], nowMs);
  assert.equal(trend.days.length, 7);
  assert.equal(trend.total, 3);
  assert.equal(trend.ok, 2);
  assert.equal(trend.failed, 1);
  assert.equal(trend.maxTotal, 2);
  assert.equal(trend.days[6].total, 2);
  assert.equal(trend.days[6].failed, 1);
  assert.equal(trend.days[3].total, 1);
});

test('CASE-NERV-1481: CASE-NERV-1434 keeps assignee queued and peer collaborator done, while CASE-NERV-1449 excludes prior assignee from done and invalidates cellSignature', () => {
  const wlModel = context.NervWorkloadModel;
  // Scenario A: CASE-NERV-1434 (coordinating/review)
  const owner1434 = {
    seat_id: 'seat-kip3liy5pcwvjxomukngkt526k',
    upcoming_work: [{ kind: 'case', id: 'CASE-NERV-1434', status: 'coordinating', progress: { state: 'review', owner: 'operator' } }],
    current_work: [{ kind: 'case', id: 'CASE-NERV-1435', status: 'running' }],
    recent_work: []
  };
  const qa1434 = {
    seat_id: 'release-qa',
    upcoming_work: [],
    current_work: [],
    recent_work: [{ kind: 'case', id: 'CASE-NERV-1434', status: 'ok', at: '2026-12-31T05:41:52Z' }]
  };
  assert.deepEqual(Array.from(wlModel.deduplicateBuckets(owner1434).upcomingItems, i => i.id), ['CASE-NERV-1434']);
  assert.deepEqual(Array.from(wlModel.deduplicateBuckets(owner1434).recentItems, i => i.id), []);
  assert.deepEqual(Array.from(wlModel.deduplicateBuckets(qa1434).recentItems, i => i.id), ['CASE-NERV-1434']);

  // Scenario B: CASE-NERV-1449 (coordinating/review cross-seat)
  const coreWl = {
    seat_id: '코어 시스템',
    upcoming_work: [{ kind: 'case', id: 'CASE-NERV-1449', status: 'coordinating', queue_position: 8, progress: { state: 'review', owner: 'operator' } }],
    current_work: [],
    recent_work: []
  };
  const uiWlStale = {
    seat_id: 'UI/UX',
    upcoming_work: [],
    current_work: [],
    recent_work: [
      { kind: 'case', id: 'CASE-NERV-1449', status: 'ok', at: '2026-12-31T06:27:44Z' },
      { kind: 'case', id: 'CASE-peer-4dcd92e9', status: 'ok', at: '2026-12-31T06:27:44Z' }
    ]
  };
  const uiWlFixed = {
    seat_id: 'UI/UX',
    upcoming_work: [],
    current_work: [],
    recent_work: [
      { kind: 'case', id: 'CASE-peer-4dcd92e9', status: 'ok', at: '2026-12-31T06:27:44Z' }
    ]
  };
  const coreBuckets = wlModel.deduplicateBuckets(coreWl);
  assert.deepEqual(Array.from(coreBuckets.upcomingItems, i => i.id), ['CASE-NERV-1449']);
  assert.deepEqual(Array.from(coreBuckets.recentItems, i => i.id), []);

  const fixedBuckets = wlModel.deduplicateBuckets(uiWlFixed);
  assert.deepEqual(Array.from(fixedBuckets.recentItems, i => i.id), ['CASE-peer-4dcd92e9']);
  const sigStale = wlModel.cellSignature(uiWlStale.recent_work);
  const sigFixed = wlModel.cellSignature(fixedBuckets.recentItems);
  assert.notEqual(sigStale, sigFixed, 'removing stale non-final parent case from recent_work must invalidate done cellSignature');
});

test('CASE-NERV-1537: excludes archived and terminal releases/back-merges (91 skipped + 5 merged) while keeping active releases and actionable back-merges', () => {
  const buildProdDataset = (includeActive) => {
    const releases = [];
    // 91 skipped historical releases (including archived & stale readiness blockers like v0.2.0, v0.10.100)
    for (let i = 0; i < 91; i++) {
      const ver = i === 0 ? 'v0.2.0' : (i === 50 ? 'v0.10.100' : `v0.10.${i}`);
      releases.push({
        archived: i < 80,
        release: {
          release_id: `REL-SKIP-${i}`,
          version: ver,
          state: 'released',
          zone: 'secure',
          workspace_id: 'nerv',
          target_repo_id: 'nerv',
          updated_at: `2026-12-01T00:${String(i % 60).padStart(2, '0')}:00Z`,
          deployment_receipts: [{ stage_id: 'prod', version: ver, deployed_at: `2026-12-01T00:${String(i % 60).padStart(2, '0')}:00Z` }]
        },
        readiness: i < 6 ? { blockers: ['stale-readiness-blocker-' + i] } : { blockers: [] },
        back_merge: { status: 'skipped', reason: 'no release branch' }
      });
    }
    // 5 merged historical releases
    for (let i = 0; i < 5; i++) {
      const ver = `v0.10.${108 + i}`;
      releases.push({
        archived: i < 3,
        release: {
          release_id: `REL-MERGED-${i}`,
          version: ver,
          state: 'released',
          zone: 'secure',
          workspace_id: 'nerv',
          target_repo_id: 'nerv',
          updated_at: `2026-12-30T1${i}:00:00Z`,
          deployment_receipts: [{ stage_id: 'prod', version: ver, deployed_at: `2026-12-30T1${i}:00:00Z` }]
        },
        readiness: { blockers: ['old-blocker-after-release'] },
        back_merge: { status: 'merged' }
      });
    }
    if (includeActive) {
      releases.push({
        archived: false,
        release: {
          release_id: 'REL-2026.12.31-v0.10.113',
          version: 'v0.10.113',
          state: 'testing',
          zone: 'secure',
          workspace_id: 'nerv',
          target_repo_id: 'nerv',
          updated_at: '2026-12-31T10:00:00Z'
        },
        readiness: { blockers: [] }
      });
    }
    return { releases };
  };

  // 1. Production distribution: 96 completed (91 skipped + 5 merged) + 1 active v0.10.113
  const m1 = model(buildProdDataset(true));
  assert.equal(m1.pipeline.length, 1, 'must count only 1 active release, not 97');
  assert.equal(m1.pipeline[0].version, 'v0.10.113');
  assert.equal(m1.pipeline[0].blockers.length, 0);
  assert.equal(m1.actions.length, 0, 'completed releases must not produce release actions');
  assert.equal(m1.deployed.length, 1, 'recent deployed receipt must still be preserved');
  assert.equal(m1.deployed[0].version, 'v0.10.112');

  // 2. Zero active releases -> pipeline empty, deployed summary retained
  const m0 = model(buildProdDataset(false));
  assert.equal(m0.pipeline.length, 0, 'zero active releases must yield empty pipeline');
  assert.equal(m0.actions.length, 0);
  assert.equal(m0.deployed.length, 1);
  assert.equal(m0.deployed[0].version, 'v0.10.112');

  // 3. Multiple active + in-progress/failed/blocked back-merges + archived/rolled_back exclusions + error resilience
  const multi = model({
    releases: [
      // Archived even with failed back_merge must be excluded
      {
        archived: true,
        release: { release_id: 'REL-ARCH-BM', version: 'v0.9.0', state: 'released', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-10T00:00:00Z' },
        back_merge: { status: 'failed', reason: 'archived failure' }
      },
      // Rolled back with skipped back_merge must be excluded
      {
        archived: false,
        release: { release_id: 'REL-RB', version: 'v0.10.109', state: 'rolled_back', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-20T00:00:00Z' },
        back_merge: { status: 'skipped' }
      },
      // Failed back-merge on released -> kept, ranked 0 (failed), stale readiness blockers ignored
      {
        archived: false,
        release: { release_id: 'REL-BM-FAIL', version: 'v0.10.110', state: 'released', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-28T00:00:00Z' },
        readiness: { blockers: ['stale-pre-release-check'] },
        back_merge: { status: 'failed', reason: 'merge conflict on main', attempts: 2 }
      },
      // Blocked back-merge on released -> kept, ranked 1 (blocked)
      {
        archived: false,
        release: { release_id: 'REL-BM-BLOCK', version: 'v0.10.111', state: 'released', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-29T00:00:00Z' },
        back_merge: { status: 'blocked', reason: 'required check pending' }
      },
      // Running back-merge on released -> kept as active (rank 2), stale readiness blockers ignored, no action
      {
        archived: false,
        release: { release_id: 'REL-BM-RUN', version: 'v0.10.112', state: 'released', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-30T00:00:00Z' },
        readiness: { blockers: ['stale-check'] },
        back_merge: { status: 'running' }
      },
      // Active testing release (newest) -> kept as active (rank 2), ordered before older running back-merge
      {
        archived: false,
        release: { release_id: 'REL-ACTIVE', version: 'v0.10.113', state: 'testing', zone: 'secure', workspace_id: 'nerv', updated_at: '2026-12-31T10:00:00Z' },
        readiness: { blockers: [] }
      }
    ]
  });
  const ordered = context.prioritizeDashReleases(multi.pipeline);
  assert.deepEqual(Array.from(ordered, r => r.version), ['v0.10.110', 'v0.10.111', 'v0.10.113', 'v0.10.112']);
  assert.deepEqual(Array.from(ordered[0].blockers), [], 'terminal release kept for back-merge must not inherit stale readiness blockers');
  assert.deepEqual(Array.from(ordered[3].blockers), [], 'running back-merge on released must not inherit stale readiness blockers');
  assert.equal(multi.actions.length, 2, 'only failed and blocked back-merges create release actions');
  assert.deepEqual(Array.from(multi.actions, a => a.target).sort(), ['REL-BM-BLOCK', 'REL-BM-FAIL']);

  // 4. Error / empty payload resilience
  const errModel = model({ releases: [], warnings: [], errors: ['releases'] });
  assert.equal(errModel.pipeline.length, 0);
  assert.equal(errModel.deployed.length, 0);
  assert.equal(errModel.actions.length, 0);
});

test('Dashboard holds take precedence over stale run and queue snapshots', () => {
  const c = {case_id:'C', state:'cell_running', queued:true, active_runs:[{case_id:'C',seat_id:'qa'}],
    progress:{state:'assigned',stage:'cell_running',execution_state:'blocked',reason:'paused'}};
  const view = model({cases:[c]});
  assert.equal(view.work.length,0);
  assert.match(view.actions[0].reason,/paused/);
  delete c.progress;
  assert.equal(model({cases:[c]}).work.length,1);
});
