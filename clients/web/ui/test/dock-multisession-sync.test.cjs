'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const dockCorePath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js');

function loadDockCoreHarness() {
  const src = fs.readFileSync(dockCorePath, 'utf8');
  // Extract the top portion of 30-agent-dock-core.js through syncDockLiveRuns.
  const endMarker = '  function currentPageLabel()';
  const endIdx = src.indexOf(endMarker);
  assert.ok(endIdx > 0, 'expected currentPageLabel marker in 30-agent-dock-core.js');
  const snippet = src.slice(0, endIdx);

  let refreshCalls = 0;
  const appended = [];
  const replaced = [];

  const sandbox = {
    t: (_key, fallback) => fallback,
    queueDockLiveRefresh: () => { refreshCalls++; },
    appendDockMessage: (seatId, msg, before) => { appended.push({seatId, msg, before}); },
    replaceDockMessage: (seatId, msg) => { replaced.push({seatId, msg}); },
    maybeExecuteDockUICommands: () => {},
    syncDockStopButton: () => {},
  };
  const wrapped = `
    ${snippet}
    __export = {
      setState(s) {
        dockSeats = s.dockSeats || [];
        dockSeatId = s.dockSeatId || "";
        dockOpen = Boolean(s.dockOpen);
        dockPrivateSession = s.dockPrivateSession || "";
        dockSessionBySeat = s.dockSessionBySeat || Object.create(null);
        dockMessagesBySeat = s.dockMessagesBySeat || Object.create(null);
        dockUnknownTailRefreshedIds.clear();
      },
      getMessages(seatId) { return getDockMessages(seatId); },
      applyDockLiveTails,
      syncDockLiveRuns,
      hydrateDockSeatHistory,
    };
  `;
  const ctx = vm.createContext(sandbox);
  vm.runInContext(wrapped, ctx);
  return {
    api: ctx.__export,
    getRefreshCalls: () => refreshCalls,
    appended,
    replaced,
  };
}

test('applyDockLiveTails triggers queueDockLiveRefresh once when an unknown run_id arrives', () => {
  const h = loadDockCoreHarness();
  h.api.setState({
    dockSeats: [{seat_id: 'agy', display_name: 'Gemini 4 Neon'}],
    dockSeatId: 'agy',
    dockOpen: true,
    dockSessionBySeat: {agy: 'sess-1'},
  });

  const tails = new Map([
    ['run-from-browser-a', {run_id: 'run-from-browser-a', latest_output: '생각 중...', updated_at: '2026-12-21T00:00:01Z'}],
  ]);
  h.api.applyDockLiveTails(tails);
  assert.equal(h.getRefreshCalls(), 1, 'unknown run_id must trigger queueDockLiveRefresh');

  // Repeated stream chunks for the same unknown run_id must not spam refresh.
  h.api.applyDockLiveTails(tails);
  assert.equal(h.getRefreshCalls(), 1, 'repeated unknown run_id chunks must not spam queueDockLiveRefresh');
});

test('syncDockLiveRuns renders user question bubble before pending assistant and hydrateDockSeatHistory merges without duplicates', () => {
  const h = loadDockCoreHarness();
  h.api.setState({
    dockSeats: [{seat_id: 'agy', display_name: 'Gemini 4 Neon'}],
    dockSeatId: 'agy',
    dockOpen: true,
    dockPrivateSession: 'dock-u-alice',
    dockSessionBySeat: {agy: 'dock-u-alice'},
  });

  // Browser B receives active_runs from GET /api/seats while Browser A's turn is running.
  const activeRun = {
    run_id: 'inq-run-42',
    request_id: 'req-42',
    seat_id: 'agy',
    session_id: 'dock-u-alice',
    question: '[콘솔 맥락]\n현재 화면: 케이스 (/cases) | 구역: secure\n\n[사용자 요청]\n다른 브라우저에서 보낸 메시지',
    latest_output: '분석 중입니다...',
    updated_at: '2026-12-21T00:00:02Z',
  };
  h.api.syncDockLiveRuns([activeRun], {agy: 'dock-u-alice'});

  let thread = h.api.getMessages('agy');
  assert.equal(thread.length, 2, 'Browser B should have both user and pending assistant bubbles');
  assert.equal(thread[0].role, 'user');
  assert.equal(thread[0].text, '다른 브라우저에서 보낸 메시지');
  assert.match(thread[0].contextLabel, /개인 대화/);
  assert.match(thread[0].contextLabel, /케이스/);
  assert.equal(thread[1].role, 'assistant');
  assert.equal(thread[1].pending, true);
  assert.equal(thread[1].liveRunId, 'inq-run-42');

  // Subsequent live tail updates the pending assistant bubble without triggering refresh.
  const tails = new Map([
    ['inq-run-42', {run_id: 'inq-run-42', latest_output: '거의 완료됨', updated_at: '2026-12-21T00:00:03Z'}],
  ]);
  h.api.applyDockLiveTails(tails);
  assert.equal(h.getRefreshCalls(), 0, 'known liveRunId tail should update in place without extra refresh');
  assert.equal(thread[1].text, '거의 완료됨');

  // Turn completes: hydrateDockSeatHistory + syncDockLiveRuns([]) runs on Browser B.
  h.api.hydrateDockSeatHistory({
    agy: [{
      inquiry_id: 'inq-run-42',
      run_id: 'inq-run-42',
      request_id: 'req-42',
      session_id: 'dock-u-alice',
      status: 'completed',
      question: activeRun.question,
      answer: '최종 답변입니다.',
    }],
  }, {agy: 'dock-u-alice'}, true);
  h.api.syncDockLiveRuns([], {agy: 'dock-u-alice'});

  thread = h.api.getMessages('agy');
  assert.equal(thread.length, 2, 'completed turn must not duplicate user or assistant bubbles');
  assert.equal(thread[0].role, 'user');
  assert.equal(thread[0].inquiryId, 'inq-run-42');
  assert.equal(thread[1].role, 'assistant');
  assert.equal(thread[1].pending, false);
  assert.equal(thread[1].text, '최종 답변입니다.');
});

test('syncDockLiveRuns does not duplicate user bubble on sender browser that already has matching requestId', () => {
  const h = loadDockCoreHarness();
  const existingUser = {role: 'user', requestId: 'req-99', text: '내가 보낸 질문'};
  const existingAssistant = {role: 'assistant', requestId: 'req-99', pending: true, text: '응답을 기다리는 중...'};
  h.api.setState({
    dockSeats: [{seat_id: 'agy', display_name: 'Gemini 4 Neon'}],
    dockSeatId: 'agy',
    dockOpen: true,
    dockSessionBySeat: {agy: 'sess-1'},
    dockMessagesBySeat: {agy: [existingUser, existingAssistant]},
  });

  h.api.syncDockLiveRuns([{
    run_id: 'inq-run-99',
    request_id: 'req-99',
    seat_id: 'agy',
    session_id: 'sess-1',
    question: '내가 보낸 질문',
    latest_output: '응답 생성 중...',
    updated_at: '2026-12-21T00:00:05Z',
  }], {agy: 'sess-1'});

  const thread = h.api.getMessages('agy');
  assert.equal(thread.length, 2, 'sender browser must not get a duplicate user bubble');
  assert.equal(thread[0], existingUser);
  assert.equal(thread[1], existingAssistant);
  assert.equal(thread[1].liveRunId, 'inq-run-99');
});
