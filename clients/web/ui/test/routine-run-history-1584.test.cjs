'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const timelineJsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/16b-run-history-timeline.js');
const workJsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js');
const workCssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/23-work.css');

function createMiniDom() {
  class MiniEl {
    constructor(tag) {
      this.tagName = tag.toUpperCase();
      this.children = [];
      this.attributes = {};
      this.dataset = {};
      this.className = '';
      this._text = '';
      this.open = false;
      this.listeners = {};
      this.isConnected = true;
      this.classList = {
        add: (...cls) => {
          const set = new Set(this.className.split(/\s+/).filter(Boolean));
          cls.forEach(c => set.add(c));
          this.className = Array.from(set).join(' ');
        },
        contains: (c) => this.className.split(/\s+/).includes(c)
      };
    }
    set textContent(v) { this._text = String(v ?? ''); }
    get textContent() {
      return this._text + this.children.map(c => c.textContent).join('');
    }
    setAttribute(k, v) { this.attributes[k] = String(v); }
    getAttribute(k) { return this.attributes[k]; }
    append(...nodes) {
      for (const n of nodes) {
        if (n) { n.parentElement = this; this.children.push(n); }
      }
    }
    replaceChildren(...nodes) {
      this.children = [];
      this._text = '';
      this.append(...nodes);
    }
    addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); }
    queryAll(pred, out = []) {
      if (pred(this)) out.push(this);
      for (const c of this.children) c.queryAll(pred, out);
      return out;
    }
  }
  const doc = { createElement: (tag) => new MiniEl(tag) };
  return { doc, MiniEl };
}

function loadTimeline() {
  const src = fs.readFileSync(timelineJsPath, 'utf8');
  const sandbox = {
    window: {},
    t: (key, fallback, params) => {
      let out = fallback;
      if (params) {
        for (const [k, v] of Object.entries(params)) {
          out = out.replace(new RegExp(`\\{${k}\\}`, 'g'), String(v));
        }
      }
      return out;
    }
  };
  vm.runInNewContext(src, sandbox);
  return sandbox.window.NervRunHistoryTimeline;
}

test('CASE-NERV-1584: NervRunHistoryTimeline expands latest run, collapses past runs, renders trigger/retry/tokens/activities/artifacts/failure, and strips private reasoning', () => {
  const tl = loadTimeline();
  const { doc } = createMiniDom();
  const container = doc.createElement('section');
  container.ownerDocument = doc;

  const runs = [
    {
      run_id: 'RRUN-20270102-LIVE0001',
      routine_id: 'rt-omc-trends',
      status: 'running',
      stage: 'tool',
      trigger: 'manual',
      attempt: 2,
      previous_run_id: 'RRUN-20270102-FAIL0000',
      session_id: 'sess-shared-1',
      started_at: '2027-01-02T01:00:00Z',
      delegate: 'codex',
      model: 'gpt-5.3-codex',
      request_summary: '일일 동향 조사 실행',
      request_prompt: '일일 동향 조사 실행\n<thought>private reasoning must never render</thought>\n공개 지침',
      activities: [
        { id: 'a1', at: '2027-01-02T01:00:05Z', kind: 'tool', label: 'web_search', detail: 'harness trends', status: 'running' }
      ],
      latest_output: ''
    },
    {
      run_id: 'RRUN-20270102-OK000002',
      routine_id: 'rt-omc-trends',
      status: 'ok',
      trigger: 'scheduled',
      session_id: 'sess-shared-1',
      started_at: '2027-01-01T01:00:00Z',
      finished_at: '2027-01-01T01:01:11Z',
      duration_ms: 71000,
      tokens_used: 18420,
      cost_usd: 0.042,
      request_summary: '예약 동향 조사',
      final_answer: 'Hub에 research/harness/omc-trends v1 문서를 발행했습니다.',
      artifacts: [{ uri: 'research/harness/omc-trends', version: 1, title: 'OMC Trends' }]
    },
    {
      run_id: 'RRUN-20270102-FAIL0000',
      routine_id: 'rt-omc-trends',
      status: 'failed',
      trigger: 'scheduled',
      session_id: 'sess-shared-1',
      started_at: '2026-12-31T01:00:00Z',
      finished_at: '2026-12-31T01:00:15Z',
      duration_ms: 15000,
      error: 'upstream timeout 504',
      next_action: '네트워크 확인 후 수동 실행으로 재시도하세요.'
    },
    {
      run_id: 'RRUN-20261230-LEGACY01',
      routine_id: 'rt-omc-trends',
      status: 'ok',
      trigger: 'scheduled',
      started_at: '2026-12-30T01:00:00Z',
      summary: '과거 실행 요약만 존재'
    }
  ];

  tl.render(container, { state: 'ready', runs, total: 4, canManage: true, onRetryRun: () => {} });

  const cards = container.queryAll(el => el.tagName === 'DETAILS' && el.classList.contains('nerv-run-card'));
  assert.equal(cards.length, 4);
  assert.equal(cards[0].open, true, 'latest run must be expanded by default');
  assert.equal(cards[1].open, false, 'past runs must be collapsed by default');
  assert.equal(cards[2].open, false);
  assert.equal(cards[3].open, false);

  // Active run: empty output state clearly distinct from loading/error; private thought stripped; retry relation shown
  const liveText = cards[0].textContent;
  assert.match(liveText, /RRUN-20270102-LIVE0001/);
  assert.match(liveText, /수동 실행/);
  assert.match(liveText, /재시도 #2 ← RRUN-20270102-FAIL0000/);
  assert.match(liveText, /web_search/);
  assert.match(liveText, /아직 수신된 출력이 없습니다/);
  assert.doesNotMatch(liveText, /private reasoning must never render/, 'private <thought> must be stripped');
  assert.doesNotMatch(liveText, /upstream timeout 504/, 'error from previous run sharing session_id must not bleed into active run');
  const outSections = cards[0].queryAll(el => el.dataset.runSection === 'output');
  assert.equal(outSections[0].dataset.outputState, 'empty');

  // Completed run: final answer + versioned Hub artifact link + tokens
  const okText = cards[1].textContent;
  assert.match(okText, /18,420 토큰/);
  assert.match(okText, /Hub에 research\/harness\/omc-trends v1/);
  const artLinks = cards[1].queryAll(el => el.dataset.artifactUri === 'research/harness/omc-trends');
  assert.equal(artLinks.length, 1);
  assert.equal(artLinks[0].dataset.artifactVersion, '1');

  // Failed run: error + next action isolated to failed run
  const failText = cards[2].textContent;
  assert.match(failText, /upstream timeout 504/);
  assert.match(failText, /네트워크 확인 후 수동 실행으로 재시도하세요/);

  // Legacy run: summary fallback + legacy note
  const legacyText = cards[3].textContent;
  assert.match(legacyText, /과거 실행 요약만 존재/);
  assert.match(legacyText, /상세 실행 기록이 없는 과거 실행입니다/);
});

test('CASE-NERV-1584: NervRunHistoryTimeline distinguishes loading, empty, and error states cleanly', () => {
  const tl = loadTimeline();
  const { doc } = createMiniDom();
  const container = doc.createElement('section');
  container.ownerDocument = doc;

  tl.render(container, { state: 'loading', runs: [] });
  assert.equal(container.dataset.timelineState, 'loading');
  assert.match(container.textContent, /실행 이력 조회 중/);

  tl.render(container, { state: 'error', runs: [], errorMessage: '503 unavailable', onRefresh: () => {} });
  assert.equal(container.dataset.timelineState, 'error');
  assert.match(container.textContent, /503 unavailable/);
  assert.match(container.textContent, /다시 시도/);

  tl.render(container, { state: 'ready', runs: [] });
  assert.equal(container.dataset.timelineState, 'empty');
  assert.match(container.textContent, /실행 이력이 없습니다/);
});

test('CASE-NERV-1584: 16-work.js and CaseOutputRenderer.java both share NervRunHistoryTimeline, and 23-work.css uses semantic tokens only', () => {
  const workJs = fs.readFileSync(workJsPath, 'utf8');
  const workCss = fs.readFileSync(workCssPath, 'utf8');
  const caseOutputJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseOutputRenderer.java'), 'utf8');

  assert.match(workJs, /const isRoutineDetail = tab === "routines" && Boolean\(id\);/);
  assert.match(workJs, /data-stale-last-error|staleLastError/);
  assert.match(workJs, /NervRunHistoryTimeline\.render\(timelineHost/);
  assert.match(workJs, /link\(links, text\("routineRuns"\), "\/work\/runs\?routine_id="/, 'existing routineRuns link must be preserved');
  assert.match(caseOutputJava, /get\("NervRunHistoryTimeline"\)/, 'CaseOutputRenderer must invoke shared NervRunHistoryTimeline');
  assert.match(caseOutputJava, /get\("renderRequestBlock"\)/, 'CaseOutputRenderer must delegate renderRequestBlock to NervRunHistoryTimeline');
  assert.match(workCss, /\.nerv-run-card\s*\{/);
  assert.match(workCss, /var\(--nerv-status-info-accent\)/);
});
