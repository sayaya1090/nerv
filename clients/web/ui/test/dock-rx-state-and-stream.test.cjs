'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-631: 30-agent-dock-core.js and 50-agent-dock-ui-and-boot.js expose unified RxJS dock state streams and switchMap refresh pipeline', () => {
  const coreJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/31-agent-dock-sync.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');

  assert.match(coreJs, /const dockOpen\$ = dockHasRx \? new rx\.BehaviorSubject\(false\) : null;/);
  assert.match(coreJs, /const dockTarget\$ = dockHasRx \? new rx\.BehaviorSubject\(\{ seatId: "", sessionId: "", conversation: "private" \}\) : null;/);
  assert.match(coreJs, /const dockBusy\$ = dockHasRx \? new rx\.BehaviorSubject\(false\) : null;/);
  assert.match(coreJs, /window\.__nerv_dock_state\$ = dockState\$;/);
  assert.match(coreJs, /const dockSeatsRefreshReq\$ = dockHasRx \? new rx\.Subject\(\) : null;/);
  assert.match(coreJs, /dockSeatsRefreshReq\$[\s\S]*?rx\.switchMap\(/);
  assert.match(coreJs, /rx\.takeUntil\(dockSeatsRefreshCancel\$\)/);
  assert.match(coreJs, /const dockLiveTail\$ = dockHasRx \? new rx\.Subject\(\) : null;/);
  assert.match(coreJs, /const dockAnimReq\$ = dockHasRx \? new rx\.Subject\(\) : null;/);
  assert.match(bootJs, /emitDockBusy\(Boolean\(target \|\| dockSteerSubmission\)\);/);
  assert.match(bootJs, /emitDockTarget\(\);/);
});

test('CASE-NERV-631: behavioral RxJS dock state propagation, switchMap stale-response drop, and live tail streaming', async () => {
  const rxjsSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/vendor/rxjs.umd.min.js'), 'utf8');
  const coreJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/31-agent-dock-sync.js'), 'utf8');

  // Load RxJS into a VM context and extract dock core up to renderDockOtherWorkspaceBanner
  const endMarker = '  function renderDockOtherWorkspaceBanner(';
  const endIdx = coreJs.indexOf(endMarker);
  assert.ok(endIdx > 0, 'expected renderDockOtherWorkspaceBanner marker in 30-agent-dock-core.js');
  const snippet = coreJs.slice(0, endIdx);

  const pendingFetches = [];
  const elements = new Map();
  const makeEl = id => {
    const el = {
      id,
      hidden: false,
      value: '',
      textContent: '',
      style: { setProperty() {}, removeProperty() {} },
      getBoundingClientRect: () => ({ width: 320, height: 400 }),
      classList: { toggle() {}, add() {}, remove() {}, contains: () => false },
      setAttribute() {},
      removeAttribute() {},
      getAttribute: () => '',
      replaceChildren() {},
      append() {},
      querySelectorAll: () => [],
    };
    elements.set(id, el);
    return el;
  };
  makeEl('dock-seat');
  makeEl('dock-drawer');
  makeEl('agent-dock');
  makeEl('dock-toggle');
  makeEl('dock-input');
  makeEl('dock-send');

  const replaced = [];
  const sandbox = {
    window: {},
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    document: {
      documentElement: makeEl('html'),
      body: makeEl('body'),
      createElement: () => makeEl('el'),
    },
    console,
    setTimeout,
    clearTimeout,
    setInterval,
    clearInterval,
    requestAnimationFrame: fn => fn(),
    $: id => elements.get(id) || null,
    t: (_k, fb) => fb,
    epoch: 1,
    NERV_ENUMS: Object.freeze({ DOCK_STATE: Object.freeze({ OPEN: 'open', CLOSED: 'closed' }) }),
    zone: 'secure',
    token: 'test-tok',
    authMode: 'token',
    workspaceID: 'nerv',
    canOperate: true,
    manager: true,
    pendingAsyncCases: new Set(),
    menus: [],
    appPath: () => '/cases',
    cancelDockLiveRefresh: () => {},
    resetDockDestination: () => {},
    syncDockDestination: () => {},
    syncDockStopButton: () => {},
    syncDockPositionClasses: () => {},
    syncDockClearance: () => {},
    syncAgentDockVisibility: () => {},
    scrollDockToBottom: () => {},
    renderDockMessages: () => {},
    appendDockMessage: () => {},
    replaceDockMessage: (seatId, msg) => replaced.push({ seatId, msg }),
    maybeExecuteDockUICommands: () => {},
    notifyAsyncCaseStream: () => {},
    renderDockOtherWorkspaceBanner: () => {},
    formatNamedId: (n, id) => n || id,
    findDockStoppableMsg: () => null,
    request: () => new Promise((resolve, reject) => pendingFetches.push({ resolve, reject })),
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  vm.runInNewContext(rxjsSrc, sandbox);
  sandbox.rx = sandbox.rxjs;

  const wrapped = `
    ${snippet}
    __export = {
      setDockDrawerOpen,
      refreshDockSeats,
      applyDockLiveTails,
      emitDockTarget,
      emitDockBusy,
      getSeatId: () => dockSeatId,
      getDockMessages,
    };
  `;
  vm.runInNewContext(wrapped, sandbox);

  const states = [];
  assert.ok(sandbox.__nerv_dock_state$, 'window.__nerv_dock_state$ must be exposed');
  sandbox.__nerv_dock_state$.subscribe(st => states.push(st));

  // 1. State stream propagates open/target/busy transitions
  sandbox.__export.setDockDrawerOpen(true);
  sandbox.__export.emitDockTarget({ seatId: 'seat-b', sessionId: 'sess-b', conversation: 'workspace' });
  sandbox.__export.emitDockBusy(true);
  const lastState = { ...states[states.length - 1] };
  assert.deepEqual(lastState, {
    open: true,
    seatId: 'seat-b',
    sessionId: 'sess-b',
    conversation: 'workspace',
    busy: true,
  });

  // 2. switchMap drops stale earlier refreshDockSeats response when a newer refresh arrives
  sandbox.__export.refreshDockSeats({ incremental: false });
  sandbox.__export.refreshDockSeats({ incremental: false });
  assert.equal(pendingFetches.length, 2, 'two concurrent refreshDockSeats calls should fire two requests');

  // Resolve the NEWER request (#2) first with seat-new, then resolve STALE request (#1) with seat-old
  pendingFetches[1].resolve({
    seats: [{ seat_id: 'seat-new', name: 'New Seat' }],
    preferred_sessions: { 'seat-new': 'sess-new' },
    active_runs: [],
  });
  await new Promise(r => setImmediate(r));
  assert.equal(sandbox.__export.getSeatId(), 'seat-new');

  pendingFetches[0].resolve({
    seats: [{ seat_id: 'seat-old', name: 'Old Seat' }],
    preferred_sessions: { 'seat-old': 'sess-old' },
    active_runs: [],
  });
  await new Promise(r => setImmediate(r));
  assert.equal(sandbox.__export.getSeatId(), 'seat-new', 'switchMap must ignore stale earlier response');

  // 3. Live stream chunks (compaction + subagent + output) flow through dockLiveTail$ cleanly
  const thread = sandbox.__export.getDockMessages('seat-new');
  thread.push({ role: 'assistant', pending: true, liveRunId: 'run-live-1' });
  const tails = new Map([
    ['run-live-1', {
      run_id: 'run-live-1',
      updated_at: new Date().toISOString(),
      latest_output: '[compaction:start] compacting\n[subagent:start] researcher | scan\n[thinking] analyzing\nHello stream',
    }],
  ]);
  sandbox.__export.applyDockLiveTails(tails);
  assert.equal(replaced.length, 1);
  assert.equal(replaced[0].msg.text, 'Hello stream');
  assert.ok(replaced[0].msg.streamBlocks.some(b => b.kind === 'compaction' && b.active === false));
  assert.ok(replaced[0].msg.streamBlocks.some(b => b.kind === 'subagent' && b.role === 'researcher'));
});
