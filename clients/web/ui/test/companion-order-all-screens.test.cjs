'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1502: workOwnerWorkloads honors saved CompanionOrderStore order and appends unknown seats stably', () => {
  const storesSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01-domain-stores.js'), 'utf8');
  const workSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');

  const sandbox = vm.createContext({
    zone: 'secure',
    workspaceID: 'nerv',
    menus: [],
    t: (_, fb) => fb,
    register() {},
    fetch: async () => ({
      ok: true,
      status: 200,
      json: async () => ({ seat_ids: ['qa-bot', 'ui-ux'], revision: 'rev-1', initialized: true })
    })
  });

  vm.runInContext(storesSrc, sandbox);
  const store = vm.runInContext('CompanionOrderStore', sandbox);
  const st = store.getScope('secure', 'nerv');
  st.seat_ids = ['qa-bot', 'ui-ux'];
  st.loaded = true;
  vm.runInContext(workSrc, sandbox);

  const rows = [
    { type: 'case', seat: 'core-dev' },
    { type: 'case', seat: 'core-dev' },
    { type: 'case', seat: 'core-dev' },
    { type: 'case', seat: 'ui-ux' },
    { type: 'case', seat: 'qa-bot' },
    { type: 'case', seat: 'alpha-new' }
  ];
  const ordered = Array.from(sandbox.workOwnerWorkloads(rows), r => r.seat);
  assert.deepEqual(ordered, ['qa-bot', 'ui-ux', 'core-dev', 'alpha-new']);

  // Verify CompanionOrderStore.sortIds preserves saved order and stably appends unlisted/new seats
  const sortedIds = Array.from(store.sortIds('secure', 'nerv', ['alpha-new', 'ui-ux', 'zeta-new', 'qa-bot', 'core-dev']));
  assert.deepEqual(sortedIds, ['qa-bot', 'ui-ux', 'alpha-new', 'core-dev', 'zeta-new']);
});

test('CASE-NERV-1502: all 9 previously missing screens & gateways wire CompanionOrderStore / sortCompanionIds and deferred flush', () => {
  const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

  assert.match(read('shell-ui/src/main/webapp/js/16-work.js'), /CompanionOrderStore\.getScope/);
  assert.match(read('shell-ui/src/main/webapp/js/16-work.js'), /CompanionOrderStore\.sortIds\(zone,\s*workspaceID/);
  assert.match(read('shell-ui/src/main/webapp/js/16-dashboard.js'), /CompanionOrderStore\.sortIds\(zone,\s*workspaceID,\s*rawFlowOwners\)/);
  assert.match(read('shell-ui/src/main/webapp/js/16-dashboard.js'), /flowSeatSel/);
  assert.match(read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), /CompanionOrderStore\.load\(effZ,\s*effWs\)/);
  assert.match(read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), /nerv:companion-order-changed/);
  assert.match(read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), /pendingCompanionOrderRerender/);
  assert.match(read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), /flushPendingCompanionOrderRerender/);

  assert.match(read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), /sortCompanionIds/);
  assert.match(read('cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java'), /sortSeatObjects/);
  assert.match(read('cost-ui/src/main/java/dev/sayaya/nerv/cost/CostGateway.java'), /sortCompanionIds/);
  assert.match(read('cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), /gateway\.sortCompanionIds/);
  assert.match(read('seats-ui/src/main/java/dev/sayaya/nerv/seats/TeamRolesPanel.java'), /Seats\.currentGateway\.sortCompanionIds/);
  assert.match(read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasesGateway.java'), /sortCompanionIds/);
  assert.match(read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java'), /Releases\.currentGateway\.sortCompanionIds/);
  assert.match(read('settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsGateway.java'), /sortCompanionIds/);
  assert.match(read('settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsPeersPanel.java'), /Settings\.currentGateway\.sortCompanionIds/);
});
