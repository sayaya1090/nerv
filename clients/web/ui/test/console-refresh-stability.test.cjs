'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const UI_ROOT = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(UI_ROOT, rel), 'utf8');

test('View provides shared volatile timestamp stripping helpers for panel cache keys (#1224)', () => {
  const view = read('ui-components/src/main/java/dev/sayaya/nerv/components/View.java');
  assert.match(view, /public static boolean isVolatileTimestampKey\(String key\)/);
  assert.match(view, /public static JSONValue stripVolatileTimestamps\(JSONValue value\)/);
  assert.match(view, /public static JSONValue stripVolatileFields\(JSONValue value, String\.\.\. extraKeys\)/);
  assert.match(view, /public static JSONObject stableFields\(JSONObject source, String\.\.\. keys\)/);
  for (const key of ['updated_at', 'checked_at', 'observed_at', 'fetched_at', 'last_heartbeat', 'last_seen', 'synced_at', 'last_run_at']) {
    assert.match(view, new RegExp(`case "${key}":`), `expected volatile key ${key} in View.isVolatileTimestampKey`);
  }
});

test('All 6 audited console modules strip volatile timestamps from panel cache keys (#1224)', () => {
  const agents = read('agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java');
  assert.match(agents, /stripVolatileTimestamps\(row\),\s*stripVolatileTimestamps\(effectiveProviderQuota\)/);
  assert.match(agents, /stripVolatileTimestamps\(run\),\s*stripVolatileTimestamps\(payload\.get\("seats"\)\)/);

  const seats = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  assert.match(seats, /stripVolatileTimestamps\(row\),\s*stripVolatileTimestamps\(obj\(dossiers, seatId\)\)/);
  assert.match(seats, /stripVolatileTimestamps\(seatRow\),\s*stripVolatileTimestamps\(obj\(dossiers, seatId\)\)/);
  assert.match(seats, /panel\("provision",[\s\S]*?stableFields\(payload,/);
  assert.match(seats, /panel\("judge",[\s\S]*?stableFields\(payload,/);
  assert.match(seats, /stripVolatileTimestamps\(seat\),\s*project,\s*seatZone/);

  const hub = read('hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java');
  assert.match(hub, /stripVolatileTimestamps\(activeDoc\)/);
  const hubTree = read('hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java');
  assert.match(hubTree, /panelAt\(resultsHost,\s*"hub-home-results"/);
  assert.match(hubTree, /"hub-folder\/"\s*\+\s*folder\.path/);
  assert.doesNotMatch(hubTree, /resultsHost\.innerHTML\s*=\s*"";/, 'Hub Space Home must not wipe resultsHost.innerHTML unconditionally');

  const cost = read('cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java');
  assert.match(cost, /panel\("summary",[\s\S]*?stripVolatileTimestamps\(aq\),\s*stripVolatileTimestamps\(cache\)/);
  assert.doesNotMatch(cost, /orgImpactSummary|renderOrgImpactSummaryPanel/, 'CASE-NERV-1559: org-impact summary must not live in core Cost.java');
  assert.match(cost, /panelAt\(grid,\s*cKey,[\s\S]*?stripVolatileTimestamps\(s\)\)/);
  assert.match(cost, /"cost-case\/"\s*\+\s*cid/);
  assert.doesNotMatch(cost, /host\.innerHTML\s*=\s*"";/, 'Cost results must patch per item/section instead of wiping host.innerHTML');

  const settings = read('settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java');
  assert.match(settings, /panel\("settings-ws-scheduler",[\s\S]*?stableFields\(payload,\s*"scheduler_status"/);
  assert.match(settings, /panel\("settings-scheduler",[\s\S]*?stableFields\(payload,\s*"scheduler_status"/);
  assert.match(settings, /panel\("settings-runtime",[\s\S]*?stableFields\(payload,\s*"config_path"/);

  const cases = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  assert.match(cases, /panel\("triage",[\s\S]*?stableFields\(payload,\s*"issues"/);
  assert.match(cases, /JSONObject cardInputs = stableFields\(row,/);
  assert.match(cases, /stripVolatileTimestamps\(row\.get\("active_runs"\)\)/);

  const caseDetail = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  assert.match(caseDetail, /panelAt\(overview,\s*"overview",[\s\S]*?stableFields\(payload,/);
  assert.match(caseDetail, /panelAt\(issues,\s*"issues",[\s\S]*?stripVolatileTimestamps\(linked\)/);
  assert.match(caseDetail, /panel\("dag",[\s\S]*?stableFields\(row,\s*"dag_nodes",\s*"pact_id"\)/);
});
