const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

function load(file, start, end, env) {
  const source = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/js', file + '.js'), 'utf8');
  const pos = source.indexOf(start);
  const stop = source.indexOf(end, pos);
  assert.ok(pos >= 0 && stop > pos);
  vm.runInNewContext(source.slice(pos, stop), env);
}

test('lists request projections, archive is opt-in and detail uses scoped single-resource URLs', () => {
  const env = {location: {search: ''}, URLSearchParams};
  load('05-core-routing-nav', 'function projectionURL(', 'function render(opts', env);
  const scope = '?zone=open&workspace_id=demo';
  const url = (route, detail = '', extra = '') => env.projectionURL(route, detail, scope, extra);
  for (const route of ['cases', 'seats', 'agents', 'releases']) {
    assert.ok(url(route).startsWith('/api/' + route + scope + '&view=summary'));
  }
  assert.equal(url('cases'), '/api/cases' + scope + '&view=summary');
  env.location.search = '?include_archived=1';
  assert.ok(url('cases').endsWith('&include_archived=1'));
  assert.equal(url('cases', 'CASE-A B'), '/api/cases/CASE-A%20B' + scope);
  assert.equal(url('seats', 'qa/edit/'), '/api/seats/qa' + scope);
  assert.equal(url('releases', 'REL-1', '&refresh=1'), '/api/releases/REL-1' + scope + '&refresh=1');
  for (const detail of ['new', 'stages', 'stages/qa', 'REL-1/edit']) {
    assert.equal(url('releases', detail), '/api/releases' + scope);
  }
});

test('inbox and drawer coalesce reads, discard late snapshots on scope or decision changes', async () => {
  const requests = [];
  const env = {epoch: 1, zone: 'secure', workspaceID: 'one', lastMenuId: 'inbox', navInFlight: false,
    DOMException, request: url => new Promise(resolve => requests.push({url, resolve}))};
  load('07-inbox-drawer', 'let inboxRead,', 'let inboxDrawerVersion', env);
  const first = env.loadInboxSnapshot();
  assert.equal(first, env.loadInboxSnapshot(true));
  assert.equal(requests.length, 1);
  assert.equal(requests[0].url, '/api/inbox?zone=secure&view=summary&board=1&workspace_id=one');
  requests[0].resolve({snapshot_token: 'one'});
  assert.equal(await first, await env.loadInboxSnapshot(true));
  const old = env.loadInboxSnapshot();
  env.workspaceID = 'two';
  const newer = env.loadInboxSnapshot();
  requests[1].resolve({});
  await assert.rejects(old, {name: 'AbortError'});
  env.invalidateInboxRead();
  requests[2].resolve({});
  await assert.rejects(newer, {name: 'AbortError'});
  const fresh = env.loadInboxSnapshot(true);
  requests[3].resolve({snapshot_token: 'two'});
  assert.equal((await fresh).snapshot_token, 'two');
});

test('milestone patches preserve other rows and ignore late reads after a new action', async () => {
  const reads = [], snapshots = [];
  const row = id => ({release: {release_id: id}});
  const other = row('REL-2');
  const env = {
    zone: 'secure', epoch: 1, page: 1, mountedWorkspace: 'one', workspaceID: 'one',
    lastMenuId: 'releases', navInFlight: false, panels: new Set(['board']),
    managerActionSeq: 1, managerActionQueue: [],
    mountedReleases: {zone: 'secure', body: {releases: [row('REL-1'), other]}},
    drawSnapshot: (_, text) => snapshots.push(JSON.parse(text)),
    refresh: () => assert.fail('unexpected full refresh'),
    request: url => new Promise(resolve => reads.push({url, resolve}))
  };
  load('09-manager-actions', 'async function refreshManagerResult(', 'async function postManagerAction(', env);
  const update = () => env.refreshManagerResult('/api/releases/REL-1/milestones/qa',
    {release: {release_id: 'REL-1', state: 'testing'}}, {actionSeq: env.managerActionSeq});
  const first = update();
  assert.equal(snapshots[0].releases[0].release.state, 'testing');
  assert.equal(reads[0].url, '/api/releases/REL-1?zone=secure&workspace_id=one&async=1');
  env.managerActionSeq++;
  reads[0].resolve({releases: [row('REL-1')]});
  await first;
  assert.equal(snapshots.length, 1);
  const second = update();
  reads[1].resolve({releases: [{...row('REL-1'), readiness: 'ready'}]});
  await second;
  assert.equal(env.mountedReleases.body.releases[0].readiness, 'ready');
  assert.equal(env.mountedReleases.body.releases[1], other);
});
