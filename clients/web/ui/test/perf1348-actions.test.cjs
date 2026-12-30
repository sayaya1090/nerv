const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const {join} = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const read = name => readFileSync(join(__dirname, '../shell-ui/src/main/webapp/js', name), 'utf8');
const actions = read('09-manager-actions.js');
const routing = read('05-core-routing-nav.js');

// Use the real mutation and refresh functions. Model each mounted screen's
// initial list reads and one closed-dock snapshot, excluding live events.
function mounted(screen, lists) {
  const calls = [];
  const draw = [];
  const row = version => ({release: {release_id: 'REL-1', version}});
  const other = {release: {release_id: 'REL-2'}};
  const view = {zone: 'secure', body: {releases: [row('initial'), other]}};
  const savedSteps = {case_id: 'CASE-1', steps: [{step_id: 's1', status: 'done'}], removed_steps: [{step_id: 's0'}]};
  const request = async (url, options = {}) => {
    calls.push((options.method || 'GET') + ' ' + url);
    if (url.endsWith('/steps')) return savedSteps;
    return options.method ? row('saved') : {releases: [row('fresh')]};
  };
  const noop = () => {};
  const scope = vm.createContext({
    request, zone: 'secure', manager: true, submitting: false, epoch: 1, page: 1,
    lastClickedActionBtn: null, location: {pathname: '/' + screen}, navInFlight: false,
    panels: new Set([screen]), mountedReleases: screen === 'releases' ? view : null, lastMenuId: screen,
    mountedOutput: null, mountedWorkspace: 'ws1', workspaceID: 'ws1', isGuideFormProtected: () => false,
    clearFormDirty: noop, applyMenu: noop, cancelQueuedRefresh: noop,
    fail(err) { throw err; },
    drawSnapshot: (_, data) => draw.push(JSON.parse(data).releases[0].release.version),
    render: () => Promise.all(lists.map(list => request('/api/' + list + '?zone=secure'))),
    refreshDockSeats: () => request('/api/seats?zone=secure&dock=summary')
  });
  vm.runInContext(routing.slice(routing.indexOf('async function refresh('), routing.indexOf('if (rx && dockLiveRefreshRequests$)')) +
    actions.slice(actions.indexOf('const managerActionQueue ='), actions.indexOf('function publishCaseReport(')), scope);
  return {scope, calls, draw, view, other, savedSteps};
}

const listReads = {
  dashboard: ['cases', 'agents', 'releases', 'inbox', 'routines/runs'],
  inbox: ['inbox'],
  work: ['cases', 'work'],
  releases: ['releases'],
  companions: ['seats'],
  agents: ['agents']
};

for (const [path, body] of [
  ['/api/cases/CASE-1/archive', {archived: true}],
  ['/api/cases/CASE-1/archive', {archived: false}],
  ['/api/cases/archive-completed', {zone: 'secure'}],
  ['/api/releases/REL-1/archive', {archived: true}]
]) {
  test('488 refreshes menu counts without a dock read: ' + path + ' ' + JSON.stringify(body), async () => {
    const {scope, calls} = mounted('cases', listReads.work);
    await scope.postManagerAction(path, body);
    assert.deepEqual(calls, ['POST ' + path, 'GET /api/menus?zone=secure',
      'GET /api/cases?zone=secure', 'GET /api/work?zone=secure']);
  });
}

for (const [screen, lists] of Object.entries(listReads)) {
  test('1348 scoped case mutation on /' + screen + ' skips menu and dock', async t => {
    const {scope, calls} = mounted(screen === 'work' ? 'cases' : screen, lists);
    await scope.postManagerAction('/api/cases/CASE-1/steps', {steps: []});
    t.diagnostic(JSON.stringify(calls));
    assert.deepEqual(calls, ['POST /api/cases/CASE-1/steps', ...lists.map(list => 'GET /api/' + list + '?zone=secure')]);
  });
}

test('1348 milestone change refreshes just one release and preserves its neighbours', async t => {
  const {scope, calls, draw, view, other} = mounted('releases', listReads.releases);
  await scope.postManagerAction('/api/releases/REL-1/milestones/qa', {status: 'passed'});
  t.diagnostic(JSON.stringify(calls));
  assert.deepEqual(calls, [
    'POST /api/releases/REL-1/milestones/qa',
    'GET /api/releases/REL-1?zone=secure&workspace_id=ws1&async=1'
  ]);
  assert.deepEqual(draw, ['saved', 'fresh']);
  assert.equal(view.body.releases[1], other);
});

test('1348 case detail uses returned steps without additional GET requests', async () => {
  const {scope, calls, savedSteps} = mounted('cases', ['cases']);
  scope.location.pathname = '/work/cases/CASE-1';
  scope.mountedOutput = {
    menu: 'cases', zone: 'secure', detail: 'CASE-1', draw: () => {},
    body: {cases: [{case_id: 'CASE-1', goal: 'unchanged'}]}
  };
  const snapshots = [];
  scope.drawSnapshot = (_, data) => snapshots.push(JSON.parse(data).cases[0]);
  await scope.postManagerAction('/api/cases/CASE-1/steps', {steps: savedSteps.steps});
  assert.deepEqual(calls, ['POST /api/cases/CASE-1/steps']);
  assert.deepEqual(snapshots, [{...savedSteps, goal: 'unchanged'}]);
});

test('488 waiver waits for the scoped readback before updating the gate', async () => {
  const {scope, draw} = mounted('releases', listReads.releases);
  await scope.postManagerAction('/api/releases/REL-1/milestones/qa', {status: 'waived', waive_decision_id: 'D1'});
  assert.deepEqual(draw, ['fresh']);
});
