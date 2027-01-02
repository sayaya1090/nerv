'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-395: /cost uses COMPANION EFFICIENCY eyebrow and provides period & target filter toolbar', () => {
  const costJava = fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8');
  assert.match(costJava, /"COMPANION EFFICIENCY"/, 'Cost.java must use COMPANION EFFICIENCY eyebrow');
  assert.doesNotMatch(costJava, /"SEAT EFFICIENCY"/, 'legacy SEAT EFFICIENCY eyebrow must be removed');
  assert.match(costJava, /bar\.id = "cost-filter-bar";/, '#cost-filter-bar must be rendered');
  assert.match(costJava, /chipsWrap\.id = "cost-period-chips";/, '#cost-period-chips must be rendered');
  assert.match(costJava, /searchField\.id = "cost-target-search";/, '#cost-target-search must be rendered');
  assert.match(costJava, /renderFilteredSections\(resultsHost, lastPayload\)/, 'filter events must re-render resultsHost without calling panel() outside drawSnapshot');
  for (const period of ['all', '7d', '30d']) {
    assert.match(costJava, new RegExp(`"${period}",\\s*Labels\\.t\\(`), `period chip ${period} must exist`);
  }

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/cost/bundle.css'), 'utf8');
  assert.match(css, /\.cost-filter-bar\s*\{/);
  assert.match(css, /\.cost-filter-chips\s*\{/);
  assert.match(css, /\.cost-filter-search\s*\{/);
  assert.match(css, /\.cost-results\s*\{/);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['cost.periodAll', 'cost.period7d', 'cost.period30d', 'cost.searchPlaceholder', 'cost.filterEmpty']) {
    assert.ok(ko[k] && en[k], `missing symmetric cost i18n key ${k}`);
  }
});
