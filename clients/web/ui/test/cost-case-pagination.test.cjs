'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1505: /cost case section wires pagination, priority sorting, filter/search reset, and KO/EN i18n', () => {
  const costJava = fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8');
  assert.match(costJava, /private int casePage = 1;/);
  assert.match(costJava, /private int casePageSize = 12;/);
  assert.match(costJava, /CASE_PAGE_SIZES = new int\[\]\{12, 24, 48\}/);
  assert.match(costJava, /sortActiveCases\(activeCases\)/);
  assert.match(costJava, /pagerSlot\.id = "cost-case-pagination";/);
  assert.match(costJava, /prevBtn\.id = "cost-case-prev";/);
  assert.match(costJava, /nextBtn\.id = "cost-case-next";/);
  assert.match(costJava, /info\.id = "cost-case-page-info";/);
  assert.match(costJava, /renderCasePagination\(pagerSlot, totalCases, totalPages\)/);
  assert.match(costJava, /if \(casePage > totalPages\) casePage = totalPages;/);

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.cost-pagination-bar\s*\{/);
  assert.match(css, /\.cost-pagination-info\s*\{/);
  assert.ok(Buffer.byteLength(css, 'utf8') < 450000, `console.css must stay under 450000B budget (got ${Buffer.byteLength(css, 'utf8')}B)`);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['cost.casePageRange', 'cost.paginationAria', 'cost.pagePrev', 'cost.pageNext', 'cost.pageInfo', 'cost.pageSizeLabel']) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});
