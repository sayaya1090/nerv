'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

function loadCompanionOrderStore({ fetchImpl, initialStorage = {} } = {}) {
  const src = read('shell-ui/src/main/webapp/js/01-domain-stores.js');
  const startIdx = src.indexOf('const COMPANION_ORDER_LEGACY_PREFIX');
  const endIdx = src.indexOf('const ShellStores = Object.freeze');
  assert.ok(startIdx >= 0 && endIdx > startIdx, 'CompanionOrderStore block must exist in 01-domain-stores.js');
  const slice = src.slice(startIdx, endIdx);

  const mem = new Map(Object.entries(initialStorage));
  const localStorage = {
    getItem: (k) => (mem.has(k) ? mem.get(k) : null),
    setItem: (k, v) => mem.set(k, String(v)),
    removeItem: (k) => mem.delete(k),
  };

  const ctx = vm.createContext({
    URLSearchParams,
    localStorage,
    token: 'tok-user-a',
    window: {},
    fetch: fetchImpl || (async () => ({ status: 200, ok: true, json: async () => ({ seat_ids: [], revision: 'r0', initialized: false }) })),
  });
  vm.runInContext(
    `${slice}\n__api = { companionOrderScopeKey, companionOrderApiPath, normalizeSeatIdList, sortSeatIdsByOrder, computeReorderedSeatIds, CompanionOrderStore };`,
    ctx
  );
  return { ...ctx.__api, storage: mem, ctx };
}

test('CASE-NERV-1205: pure scope path, sorting, and hidden-item preservation', () => {
  const { companionOrderApiPath, sortSeatIdsByOrder, computeReorderedSeatIds } = loadCompanionOrderStore();

  assert.equal(companionOrderApiPath('secure', 'nerv'), '/api/me/companion-order?zone=secure&workspace_id=nerv');
  assert.equal(companionOrderApiPath('secure', ''), '/api/me/companion-order?zone=secure');

  // Unseen new items appended sorted ascending; empty order = ascending; deleted excluded
  assert.deepEqual(
    Array.from(sortSeatIdsByOrder(['zeta', 'beta', 'alpha'], ['zeta', 'deleted-seat'])),
    ['zeta', 'alpha', 'beta']
  );
  assert.deepEqual(Array.from(sortSeatIdsByOrder(['zeta', 'alpha', 'beta'], [])), ['alpha', 'beta', 'zeta']);

  // Hidden/filtered item ('mid-hidden') preserves its relative position when reordering visible items
  const reordered = computeReorderedSeatIds(
    ['a', 'mid-hidden', 'b', 'c'],
    ['a', 'mid-hidden', 'b', 'c'],
    ['a', 'b', 'c'],
    'c',
    -1
  );
  assert.deepEqual(Array.from(reordered), ['a', 'mid-hidden', 'c', 'b']);
});

test('CASE-NERV-1205: CompanionOrderStore handles GET/PUT, reset, 409 conflict, browser_only, error, legacy import, and stale responses', async () => {
  let mode = 'init_empty';
  let putCalls = [];
  let slowResolve = null;

  const { CompanionOrderStore, storage } = loadCompanionOrderStore({
    initialStorage: {
      'nerv.companion_order.secure.nerv': JSON.stringify(['qa', 'removed-seat', 'dev']),
    },
    fetchImpl: async (url, opts = {}) => {
      const method = opts.method || 'GET';
      const body = opts.body ? JSON.parse(opts.body) : null;
      if (method === 'PUT') putCalls.push({ url, body });

      if (mode === 'slow_get' && method === 'GET') {
        return new Promise((resolve) => {
          slowResolve = () => resolve({
            status: 200,
            ok: true,
            json: async () => ({ seat_ids: ['stale-seat'], revision: 'r-stale', initialized: true }),
          });
        });
      }
      if (mode === 'init_empty' && method === 'GET') {
        return { status: 200, ok: true, json: async () => ({ seat_ids: [], revision: 'r0', initialized: false }) };
      }
      if (mode === 'save_fail' && method === 'PUT') {
        return { status: 500, ok: false, json: async () => ({ error: 'db down' }) };
      }
      if (mode === 'save_ok' && method === 'PUT') {
        return { status: 200, ok: true, json: async () => ({ seat_ids: body.seat_ids, revision: 'r1', initialized: true }) };
      }
      if (mode === 'conflict' && method === 'PUT') {
        mode = 'after_conflict';
        return { status: 409, ok: false, json: async () => ({ error: 'stale revision' }) };
      }
      if (mode === 'after_conflict' && method === 'GET') {
        return { status: 200, ok: true, json: async () => ({ seat_ids: ['ops', 'dev'], revision: 'r2', initialized: true }) };
      }
      if (mode === 'browser_only') {
        return { status: 403, ok: false, json: async () => ({ error: 'shared auth', code: 'personal_scope_unavailable' }) };
      }
      return { status: 200, ok: true, json: async () => ({ seat_ids: [], revision: 'r0', initialized: true }) };
    },
  });

  // 1. Initial GET (initialized=false) offers legacy import without auto-uploading!
  await CompanionOrderStore.load('secure', 'nerv');
  assert.equal(putCalls.length, 0, 'legacy localStorage must NEVER auto-upload');
  const snap0 = CompanionOrderStore.snapshot('secure', 'nerv', ['dev', 'qa', 'ops']);
  assert.equal(snap0.has_legacy, true);
  assert.deepEqual(Array.from(snap0.legacy_ids), ['qa', 'dev'], 'legacy candidate must filter to valid known IDs');

  // 2. Failed import PUT keeps legacy localStorage intact and surfaces error
  mode = 'save_fail';
  const failRes = await CompanionOrderStore.importLegacy('secure', 'nerv', ['dev', 'qa', 'ops']);
  assert.equal(failRes.ok, false);
  assert.equal(storage.has('nerv.companion_order.secure.nerv'), true, 'legacy key must NOT be deleted before save succeeds');
  assert.equal(CompanionOrderStore.snapshot('secure', 'nerv', ['dev', 'qa', 'ops']).mode, 'error');

  // 3. Successful import PUT clears legacy localStorage and saves valid IDs
  mode = 'save_ok';
  const okRes = await CompanionOrderStore.importLegacy('secure', 'nerv', ['dev', 'qa', 'ops']);
  assert.equal(okRes.ok, true);
  assert.equal(storage.has('nerv.companion_order.secure.nerv'), false, 'legacy key removed after successful save');
  assert.deepEqual(Array.from(CompanionOrderStore.snapshot('secure', 'nerv').seat_ids), ['qa', 'dev']);

  // 4. 409 conflict re-fetches latest server order without overwriting
  mode = 'conflict';
  const confRes = await CompanionOrderStore.save('secure', 'nerv', ['dev', 'qa'], ['dev', 'qa', 'ops']);
  assert.equal(confRes.conflict, true);
  const afterConf = CompanionOrderStore.snapshot('secure', 'nerv');
  assert.equal(afterConf.mode, 'conflict');
  assert.deepEqual(Array.from(afterConf.seat_ids), ['ops', 'dev']);
  assert.equal(afterConf.revision, 'r2');

  // 5. Reset sends empty array & keeps initialized=true
  mode = 'save_ok';
  const resetRes = await CompanionOrderStore.reset('secure', 'nerv');
  assert.equal(resetRes.ok, true);
  assert.deepEqual(Array.from(putCalls[putCalls.length - 1].body.seat_ids), []);
  assert.equal(CompanionOrderStore.snapshot('secure', 'nerv').initialized, true);

  // 6. personal_scope_unavailable (403) switches to browser_only mode cleanly
  mode = 'browser_only';
  await CompanionOrderStore.load('open', 'team2');
  assert.equal(CompanionOrderStore.snapshot('open', 'team2').mode, 'browser_only');
  const boSave = await CompanionOrderStore.save('open', 'team2', ['b', 'a'], ['a', 'b']);
  assert.equal(boSave.ok, true);
  assert.equal(boSave.mode, 'browser_only');

  // 7. resetAll() ignores late responses from previous account/session
  mode = 'slow_get';
  const pending = CompanionOrderStore.load('secure', 'nerv', { force: true });
  CompanionOrderStore.resetAll();
  slowResolve();
  await pending;
  assert.deepEqual(Array.from(CompanionOrderStore.snapshot('secure', 'nerv').seat_ids), [], 'late response after resetAll must be ignored');
});

test('CASE-NERV-1451: .companion-order-banner spans full grid width in source and core console.css', () => {
  const srcCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const coreCss = fs.readFileSync(path.join(__dirname, '../shell-ui/src/main/webapp/console.css'), 'utf8');
  const ruleRe = /\.companion-order-banner\s*\{([^}]*)\}/;
  for (const [name, css] of [['25-settings-peers-and-routines.css', srcCss], ['console.css', coreCss]]) {
    const m = css.match(ruleRe);
    assert.ok(m, `.companion-order-banner rule missing in ${name}`);
    assert.match(m[1], /grid-column:\s*1\s*\/\s*-1\s*;/, `grid-column: 1 / -1 missing in ${name}`);
    assert.match(m[1], /width:\s*100%\s*;/, `width: 100% missing in ${name}`);
    assert.match(m[1], /box-sizing:\s*border-box\s*;/, `box-sizing: border-box missing in ${name}`);
  }
});
