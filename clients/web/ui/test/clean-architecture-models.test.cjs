'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const jsDir = path.join(uiRoot, 'shell-ui/src/main/webapp/js');

function loadPureModel(fileName, globalName) {
  const src = fs.readFileSync(path.join(jsDir, fileName), 'utf8');
  // Strict DOM-free sandbox: no document, window, or localStorage
  const sandbox = {
    globalThis: {},
    Date,
    Math,
    JSON,
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    RegExp,
    encodeURIComponent,
    parseFloat,
    isNaN,
    Infinity,
    NaN
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(src, sandbox, { filename: fileName });
  assert.ok(sandbox[globalName], `${fileName} must expose globalThis.${globalName}`);
  return { src, model: sandbox[globalName] };
}

test('CASE-NERV-1251: pure Model modules have zero DOM/storage dependencies and load in a DOM-free sandbox', () => {
  const files = [
    ['15b-companion-workload-model.js', 'NervWorkloadModel'],
    ['15c-dashboard-model.js', 'NervDashboardModel'],
    ['47-agent-dock-model.js', 'NervAgentDockModel']
  ];
  for (const [fileName, globalName] of files) {
    const { src } = loadPureModel(fileName, globalName);
    assert.doesNotMatch(src, /\bdocument\b/, `${fileName} must not reference document`);
    assert.doesNotMatch(src, /\bwindow\b/, `${fileName} must not reference window`);
    assert.doesNotMatch(src, /\blocalStorage\b/, `${fileName} must not reference localStorage`);
    assert.doesNotMatch(src, /\bHTMLElement\b/, `${fileName} must not reference HTMLElement`);
  }
});

test('CASE-NERV-1251: NervWorkloadModel unifies sorting, deduplication, output normalization, and signatures across /dashboard and /agents', () => {
  const { model: M } = loadPureModel('15b-companion-workload-model.js', 'NervWorkloadModel');

  // 1. scopeKey
  assert.equal(M.scopeKey('secure', 'nerv'), 'secure.nerv');
  assert.equal(M.scopeKey('', ''), 'default.default');

  // 2. sortWorkloads (custom order + fallback lexicographical tie-break)
  const sorted = M.sortWorkloads(
    [{ seat_id: 'qa' }, { seat_id: 'core' }, { seat_id: 'ui' }, { seat_id: 'arch' }],
    ['ui', 'qa']
  );
  assert.deepEqual(Array.from(sorted.map(r => r.seat_id)), ['ui', 'qa', 'arch', 'core']);
  assert.deepEqual(
    Array.from(JSON.parse(M.sortSeatIdsJson(JSON.stringify(['qa', 'core', 'ui']), JSON.stringify(['core'])))),
    ['core', 'qa', 'ui']
  );

  // 3. deduplicateBuckets (running > done > queued + total adjustment)
  const buckets = M.deduplicateBuckets({
    current_work: [{ kind: 'case', id: 'CASE-1', status: 'running' }],
    recent_work: [
      { kind: 'case', id: 'CASE-1', status: 'ok' },
      { kind: 'case', id: 'CASE-2', status: 'ok' }
    ],
    upcoming_work: [
      { kind: 'case', id: 'CASE-1', status: 'queued' },
      { kind: 'case', id: 'CASE-2', status: 'queued' },
      { kind: 'case', id: 'CASE-3', status: 'queued' }
    ],
    recent_total: 5,
    upcoming_total: 4
  });
  assert.deepEqual(Array.from(buckets.currentItems.map(i => i.id)), ['CASE-1']);
  assert.deepEqual(Array.from(buckets.recentItems.map(i => i.id)), ['CASE-2']);
  assert.deepEqual(Array.from(buckets.upcomingItems.map(i => i.id)), ['CASE-3']);
  assert.equal(buckets.recentTotal, 4);
  assert.equal(buckets.upcomingTotal, 2);

  // JSON bridge parity for GWT AgentsWorkloadMatrix
  const bridgeBuckets = JSON.parse(M.deduplicateBucketsJson(JSON.stringify({
    current_work: [{ kind: 'case', id: 'CASE-9' }],
    recent_work: [{ kind: 'case', id: 'CASE-9' }],
    upcoming_work: [{ kind: 'case', id: 'CASE-10' }],
    recent_total: 2,
    upcoming_total: 1
  })));
  assert.equal(bridgeBuckets.recentItems.length, 0);
  assert.equal(bridgeBuckets.upcomingItems.length, 1);

  // 4. normalizeOutputSnippet & attachActiveRunOutputs
  assert.equal(
    M.normalizeOutputSnippet('```sh\n## Step 1\n- Running **tests** `npm test`\n---\nAll 42 passed\n```'),
    'Running tests npm test · All 42 passed'
  );
  const longText = 'A'.repeat(220);
  const truncated = M.normalizeOutputSnippet(longText);
  assert.equal(truncated.length, 180);
  assert.ok(truncated.endsWith('…'));

  const attached = M.attachActiveRunOutputs(
    [{ seat_id: 'ui', current_work: [{ kind: 'case', id: 'CASE-1251' }] }],
    [{ seat_id: 'ui', case_id: 'CASE-1251', latest_output: 'Compiling GWT...' }]
  );
  assert.equal(attached[0].current_work[0].latest_output, 'Compiling GWT...');
  assert.equal(M.outputSignature('running', attached[0].current_work), 'CASE-1251:Compiling GWT...');
  assert.equal(M.outputSignature('done', attached[0].current_work), '');

  // 5. cardMode, compactIsoStamp, cellSignature
  assert.equal(M.cardMode('running', { status: 'running' }), 'running');
  assert.equal(M.cardMode('queued', { status: 'scheduled' }), 'queued');
  assert.equal(M.cardMode('done', { status: 'error' }), 'error');
  assert.equal(M.cardMode('done', { status: 'ok' }), 'done');
  assert.equal(M.cardModeByFields('done', 'error', 'case'), 'error');
  assert.equal(M.compactIsoStamp('2026-12-30T05:18:06Z'), '12-30 05:18');
  assert.ok(M.cellSignature([{ kind: 'case', id: 'CASE-1', status: 'running', title: 'T', todo_total: 3, todo_current_index: 2, todo_current_title: 'Build' }]).includes('#2/3:Build'));

  // 6. AgentsWorkloadMatrix.java & 16-dashboard.js both delegate to NervWorkloadModel / WorkloadModel
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), 'utf8');
  const dashJs = fs.readFileSync(path.join(jsDir, '16-dashboard.js'), 'utf8');
  assert.match(agentsJava, /WorkloadModel\.sortSeatIdsJson\(/);
  assert.match(agentsJava, /WorkloadModel\.deduplicateBucketsJson\(/);
  assert.match(agentsJava, /WorkloadModel\.normalizeOutputSnippet\(/);
  assert.match(agentsJava, /WorkloadModel\.cellSignatureJson\(/);
  assert.match(dashJs, /NervWorkloadModel\.sortWorkloads\(/);
  assert.match(dashJs, /NervWorkloadModel\.deduplicateBuckets\(/);
  assert.match(dashJs, /NervWorkloadModel\.normalizeOutputSnippet\(/);
});

test('CASE-NERV-1251: NervDashboardModel computes tones, release ordering, dashboard model, and stable signatures without DOM', () => {
  const { model: D } = loadPureModel('15c-dashboard-model.js', 'NervDashboardModel');

  assert.equal(D.flowKpiTone('running', 0), 'info');
  assert.equal(D.flowKpiTone('delayed', 1), 'warn');
  assert.equal(D.flowKpiTone('failed', 0), 'neutral');
  assert.equal(D.flowKpiTone('failed', 2), 'error');

  const ordered = D.prioritizeReleases([
    { id: 'r-done', state: 'released', blockers: [] },
    { id: 'r-act', state: 'testing', blockers: [] },
    { id: 'r-blk', state: 'testing', blockers: ['gate failed'] },
    { id: 'r-fail', state: 'deploy_failed', blockers: [] }
  ]);
  assert.deepEqual(Array.from(ordered.map(r => r.id)), ['r-fail', 'r-blk', 'r-act', 'r-done']);

  const blockers = D.summarizeReleaseBlockers({ back: 'blocked', reason: 'conflict', blockers: ['b1', 'b2', 'b3'] }, '역병합');
  assert.equal(blockers.visible.length, 2);
  assert.equal(blockers.hiddenCount, 2);
  assert.equal(blockers.total, 4);

  const now = Date.parse('2026-12-30T05:00:00Z');
  const built = D.buildDashboardModel({
    at: now,
    cases: [{
      case_id: 'CASE-50',
      zone: 'secure',
      workspace_id: 'nerv',
      state: 'cell_running',
      goal: 'Refactor UI',
      assigned_seat: 'ui',
      active_runs: [{ run_id: 'R1', case_id: 'CASE-50', seat_id: 'ui', started_at: '2026-12-30T04:55:00Z' }]
    }],
    inbox: [{
      decision_id: 'DEC-1',
      case_id: 'CASE-50',
      zone: 'secure',
      workspace_id: 'nerv',
      risk_tier: 'high',
      headline: 'Approve deploy',
      requested_at: '2026-12-30T04:50:00Z'
    }],
    routines: [],
    runs: [],
    releases: []
  }, 'secure', 'nerv', { type: '', seat_id: '', status: '' }, { dashText: k => k, hasWorkMenu: true });

  assert.equal(built.work.length, 1);
  assert.equal(built.work[0].status, 'running');
  assert.equal(built.work[0].path, '/work/cases/CASE-50');
  assert.equal(built.actions.length, 1);
  assert.equal(built.actions[0].rank, 1);

  const sig1 = D.buildSectionSignatures({
    model: built, data: { at: now, errors: [] }, list: false,
    filters: { type: '', seat_id: '', status: '' }, incomplete: false,
    hasWorkloads: true, seatName: id => id, hasWorkMenu: true, hasReleasesMenu: true,
    label: k => k, lang: 'ko'
  });
  const sig2 = D.buildSectionSignatures({
    model: built, data: { at: now + 99999, errors: [] }, list: false,
    filters: { type: '', seat_id: '', status: '' }, incomplete: false,
    hasWorkloads: true, seatName: id => id, hasWorkMenu: true, hasReleasesMenu: true,
    label: k => k, lang: 'ko'
  });
  assert.equal(sig1.flowSig, sig2.flowSig);
  assert.equal(sig1.actionsSig, sig2.actionsSig);
  assert.equal(sig1.releasesSig, sig2.releasesSig);
});

test('CASE-NERV-1251: NervAgentDockModel normalizes activity blocks, tokens, timestamps, markdown, todos, and inbox matches without DOM', () => {
  const { model: A } = loadPureModel('47-agent-dock-model.js', 'NervAgentDockModel');

  // Duration & tokens
  const start = '2026-12-30T05:00:00Z';
  assert.equal(A.formatElapsedDuration(start, Date.parse('2026-12-30T05:00:45Z')), '45s');
  assert.equal(A.formatElapsedDuration(start, Date.parse('2026-12-30T05:02:05Z')), '2m 05s');
  assert.equal(A.parseCompactTok('128k'), 128000);
  assert.equal(A.parseCompactTok('1.5M'), 1500000);
  assert.equal(A.parseCompactTok('invalid'), 0);
  assert.equal(A.resolveCompactionContextLimit({ model: 'gemini-2.5-pro' }), 1000000);
  assert.equal(A.resolveCompactionContextLimit({ model: 'claude-sonnet', context_tokens: 150000 }), 150000);

  // Message time formatting (same day vs different day)
  const sameDay = A.formatDockMessageTime('2026-12-30T08:05:10Z', new Date('2026-12-30T09:00:00Z'));
  assert.match(sameDay.label, /^\d{2}:\d{2}$/);
  const otherDay = A.formatDockMessageTime('2026-12-28T08:05:10Z', new Date('2026-12-30T09:00:00Z'));
  assert.match(otherDay.label, /^\d{2}-\d{2} \d{2}:\d{2}$/);

  // Markdown stripping & folder shortening
  assert.equal(A.stripMarkdownToPlainText('## Title\n- **bold** and `code`\n[link](https://example.com)'), 'Title\n• bold and code\nlink');
  assert.equal(A.shortFolderLabel('/Users/sayaya/IdeaProjects/nerv'), '…/IdeaProjects/nerv');
  assert.equal(A.shortFolderLabel('/nerv'), '/nerv');

  // Stage status normalization & todo extraction
  assert.equal(A.normalizeStageStepStatus('in_progress'), 'running');
  assert.equal(A.normalizeStageStepStatus('completed'), 'done');
  assert.equal(A.normalizeStageStepStatus('blocked'), 'failed');
  assert.equal(A.normalizeStageStepStatus('unknown'), 'waiting');
  assert.deepEqual(
    Array.from(A.extractTodosFromStreamOutput('log line\n{"todos":[{"title":"Step 1","status":"done"}]}\n')).map(t => ({ title: t.title, status: t.status })),
    [{ title: 'Step 1', status: 'done' }]
  );

  // Activity block normalization (completed vs cancelled)
  const liveBlocks = A.normalizeActivityBlocks([
    { kind: 'tool', items: [{ callId: 'c1', name: 'read_file', status: 'running' }] },
    { kind: 'tool', items: [{ callId: 'c1', name: 'read_file', status: 'done', out: 'ok' }] }
  ], { isLive: true });
  assert.equal(liveBlocks.length, 1);
  assert.equal(liveBlocks[0].items[0].status, 'done');
  assert.equal(liveBlocks[0].items[0].out, 'ok');

  const cancelledBlocks = A.normalizeActivityBlocks([
    { kind: 'tool', items: [{ callId: 'c2', name: 'run_command', status: 'running' }] },
    { kind: 'compaction', active: true }
  ], { isLive: false, cancelled: true });
  assert.equal(cancelledBlocks[0].items[0].status, 'cancelled');
  assert.equal(cancelledBlocks[1].active, false);
  assert.equal(cancelledBlocks[1].cancelled, true);

  // Inbox matching
  const matched = A.findMatchingPendingInboxItems(
    JSON.stringify({
      items: [
        { decision_id: 'D1', case_id: 'CASE-1', resolved: false },
        { decision_id: 'D2', case_id: 'CASE-2', resolved: true },
        { decision_id: 'D3', case_id: 'CASE-3', seat_id: 'ui', resolved: false }
      ],
      assignees: {},
      case_seats: {}
    }),
    'ui',
    'CASE-1',
    []
  );
  assert.deepEqual(Array.from(matched.map(m => m.decision_id)), ['D1', 'D3']);
});
