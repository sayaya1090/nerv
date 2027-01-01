'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1530: /cost filters companion efficiency cards to active workspace seats in defined order', () => {
  const costJava = fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8');
  assert.match(costJava, /hasActiveSeats\(JSONObject payload\)/, 'Cost.java must detect active_seats payload');
  assert.match(costJava, /resolveActiveSeatRows\(JSONObject payload, List<JSONValue> bySeatRaw\)/, 'Cost.java must filter by_seat against active_seats');
  assert.match(costJava, /gateway\.sortCompanionIds\(/, 'Cost.java must preserve CompanionOrderStore sorting');
  assert.match(costJava, /Labels\.t\("cost\.noRunsBadge"/, 'Cost.java must render consistent no-runs badge for active seats without activity');
  assert.match(costJava, /Labels\.t\("cost\.activeSeatsEmpty"/, 'Cost.java must render empty-state guidance when no active companions exist');

  const navJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  assert.match(navJs, /function extractActiveSeatsFromPayload\(/, '05-core-routing-nav.js must normalize active seats from /api/seats');
  assert.match(navJs, /async function loadCostSnapshot\(/, '05-core-routing-nav.js must load /api/telemetry/usage and /api/seats together for /cost');
  assert.match(navJs, /\/api\/seats" \+ scopeQuery \+ "&view=summary"/, 'loadCostSnapshot must fetch scoped /api/seats?view=summary');
  assert.match(navJs, /menu\.id === "cost" \? loadCostSnapshot\(scope, reqOpts\)/, 'cost route must use loadCostSnapshot');

  const cacheJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');
  assert.match(cacheJs, /cost:\s*\/\^\(cell\|gate\|decision\|case\|release\|seat\)\\\.\//, 'cost SSE subscription must refresh on seat.* events');

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['cost.noRunsBadge', 'cost.activeSeatsEmpty']) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});
