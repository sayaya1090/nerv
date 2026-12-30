'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { execFileSync } = require('node:child_process');

const uiRoot = path.resolve(__dirname, '..');
const demoDir = path.join(uiRoot, 'demo');
const mockDir = path.join(demoDir, 'mock');

test('CASE-NERV-636: demo-mock.js matches concatenated demo/mock/*.js domain modules and passes node --check', () => {
  const parts = fs.readdirSync(mockDir).filter(f => f.endsWith('.js')).sort();
  assert.ok(parts.length >= 5, `expected modular domain parts in demo/mock/, got ${parts.length}`);
  const combined = parts.map(f => fs.readFileSync(path.join(mockDir, f), 'utf8')).join('');
  const built = fs.readFileSync(path.join(demoDir, 'demo-mock.js'), 'utf8');
  assert.equal(built, combined, 'demo-mock.js must stay in sync with demo/mock/*.js');
  execFileSync(process.execPath, ['--check', path.join(demoDir, 'demo-mock.js')]);
});

test('CASE-NERV-636: demo-mock.js API responses satisfy core backend contracts (/api/cases, /api/releases, /api/agents, /api/inbox, /api/seats)', async () => {
  const src = fs.readFileSync(path.join(demoDir, 'demo-mock.js'), 'utf8');
  const fakeWindow = {
    location: new URL('http://demo.local/'),
    WebSocket: class {},
    fetch: () => { throw new Error('unexpected real fetch'); },
  };
  const sandbox = {
    window: fakeWindow,
    globalThis: fakeWindow,
    location: fakeWindow.location,
    document: {
      currentScript: { dataset: { base: '', version: 'v0.10.81', wasm: '' } },
      readyState: 'loading',
      addEventListener: () => {},
    },
    Headers,
    Response,
    URL,
    TextEncoder,
    Buffer,
    setTimeout,
    clearTimeout,
    setInterval: () => 0,
    clearInterval: () => {},
    crypto: globalThis.crypto,
    console,
  };
  vm.runInNewContext(src, sandbox, { filename: 'demo-mock.js' });

  const api = async (method, p, body) => {
    const res = await fakeWindow.fetch('http://demo.local' + p, {
      method,
      headers: { 'X-Nerv-Token': 'demo-manager', 'Content-Type': 'application/json' },
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
    });
    return { status: res.status, data: await res.json() };
  };

  // 1. /api/cases contract
  const cases = await api('GET', '/api/cases?zone=secure');
  assert.equal(cases.status, 200);
  assert.ok(Array.isArray(cases.data.cases) && cases.data.cases.length > 0);
  assert.ok(Array.isArray(cases.data.issues));
  assert.ok(Array.isArray(cases.data.active_releases));
  assert.ok(cases.data.squad_matrix && Array.isArray(cases.data.squad_matrix.teams));
  const sampleCase = cases.data.cases[0];
  for (const field of ['case_id', 'state', 'goal', 'archived']) {
    assert.ok(field in sampleCase, `/api/cases item missing required field: ${field}`);
  }
  assert.ok(cases.data.cases.some(c => typeof c.target_release_id === 'string' && c.target_release_id.length > 0));

  const validateIssues = issues_csv => api('POST', '/api/releases/validate-issues', {issues_csv,zone:'secure'});
  assert.equal((await validateIssues('ISS-42')).data.valid, true);
  const unknown = await validateIssues('ISS-absent');
  assert.equal(unknown.status, 400);
  assert.equal(unknown.data.code, 'release_issue_unavailable');
  assert.deepEqual(await validateIssues('ISS-51'), unknown);

  // 2. /api/releases contract (including release_branch and readiness)
  const rels = await api('GET', '/api/releases?zone=secure');
  assert.equal(rels.status, 200);
  assert.ok(Array.isArray(rels.data.releases) && rels.data.releases.length > 0);
  const sampleRelRow = rels.data.releases[0];
  assert.ok(sampleRelRow.release && sampleRelRow.readiness);
  for (const field of ['release_id', 'version', 'state', 'release_branch', 'test_schedule']) {
    assert.ok(field in sampleRelRow.release, `/api/releases item missing release.${field}`);
  }

  // 3. /api/agents contract (companion_workloads + squad_matrix + scheduler)
  const agents = await api('GET', '/api/agents?zone=secure');
  assert.equal(agents.status, 200);
  assert.ok(Array.isArray(agents.data.agents));
  assert.ok(Array.isArray(agents.data.companion_workloads) && agents.data.companion_workloads.length > 0);
  const sampleWl = agents.data.companion_workloads[0];
  for (const field of ['seat_id', 'current_work', 'upcoming_work', 'recent_work']) {
    assert.ok(field in sampleWl, `/api/agents companion_workloads item missing ${field}`);
  }

  // 4. /api/inbox contract
  const inbox = await api('GET', '/api/inbox?zone=secure');
  assert.equal(inbox.status, 200);
  assert.ok(Array.isArray(inbox.data.items) && inbox.data.items.length > 0);
  assert.ok(Array.isArray(inbox.data.active_releases));
  const sampleDec = inbox.data.items[0];
  for (const field of ['decision_id', 'case_id', 'headline', 'options']) {
    assert.ok(field in sampleDec, `/api/inbox item missing ${field}`);
  }

  // 5. /api/seats contract
  const seats = await api('GET', '/api/seats?zone=secure');
  assert.equal(seats.status, 200);
  assert.ok(Array.isArray(seats.data.seats) && seats.data.seats.length > 0);
  assert.ok(Array.isArray(seats.data.active_runs));
  const sampleSeat = seats.data.seats[0];
  for (const field of ['seat_id', 'delegate', 'zone', 'required_capabilities']) {
    assert.ok(field in sampleSeat, `/api/seats item missing ${field}`);
  }
});
