const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");

const uiRoot = path.resolve(__dirname, '..');
const casesJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
const filtersJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueFilters.java'), 'utf8');
const triageJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java'), 'utf8');
const css = readAllConsoleCss(path.resolve(__dirname, ".."));

test('CASE-250: IssueFilters provides pagination, search, unassigned filter, compact view, and preserves selection across pages', () => {
  assert.match(casesJava, /int issuePage = 0;/);
  assert.match(casesJava, /int issuePageSize = 10;/);
  assert.match(casesJava, /String issueSearchQuery = "";/);
  assert.match(casesJava, /boolean issueUnassignedOnly = true;/);
  assert.match(casesJava, /boolean issueCompactView = false;/);

  assert.match(filtersJava, /searchField\.id = "issue-triage-search";/);
  assert.match(filtersJava, /unassignedBtn\.id = "issue-filter-unassigned";/);
  assert.match(filtersJava, /compactBtn\.id = "issue-toggle-compact";/);
  assert.match(filtersJava, /selectPageBtn\.id = "issue-select-page-btn";/);
  assert.match(filtersJava, /bar\.className = "issue-pagination-bar";/);
  assert.match(filtersJava, /prevBtn\.id = "issue-page-prev";/);
  assert.match(filtersJava, /nextBtn\.id = "issue-page-next";/);
  assert.match(filtersJava, /list\.classList\.add\("is-compact"\)/);
  assert.match(filtersJava, /list\.classList\.add\("is-page-entering"\)/);
  assert.doesNotMatch(filtersJava, /else if \(checked\.remove\(id\)\)/, 'hidden/off-page rows must keep their selection');
});

test('CASE-250: IssueTriagePanel renders selected issue ID chips with remove/clear controls and animations', () => {
  assert.match(triageJava, /paginationSlot\.className = "issue-pagination-slot";/);
  assert.match(triageJava, /chipWrap\.className = "issue-selected-chips";/);
  assert.match(triageJava, /chip\.className = "issue-selected-chip";/);
  assert.match(triageJava, /rmBtn\.className = "issue-selected-chip-remove";/);
  assert.match(triageJava, /clearAllBtn\.className = "issue-selected-clear-btn";/);

  assert.match(css, /\.issue-pagination-bar\s*\{/);
  assert.match(css, /\.issue-triage-list\.is-compact\s+\.issue-triage-excerpt-wrap/);
  assert.match(css, /\.issue-selected-chip\s*\{[\s\S]*?animation:\s*issue-chip-pop/);
  assert.match(css, /\.issue-triage-list\.is-page-entering\s*\{[\s\S]*?animation:\s*issue-page-enter/);
  assert.match(css, /\.issue-bulk-panel\.is-entering\s*\{[\s\S]*?animation:\s*issue-panel-fade-in/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.issue-triage-list\.is-page-entering[\s\S]*?animation:\s*none !important;/);
});

test('CASE-252: IssueTriagePanel applies optimistic dismiss and defers markdown rendering to visible page rows', () => {
  assert.match(triageJava, /quickDel\.setAttribute\("disabled", ""\);/);
  assert.match(triageJava, /row\.classList\.add\("is-dismissing"\);/);
  assert.match(triageJava, /excerpt\.setAttribute\("data-raw-md", issueBody\);/);
  assert.match(triageJava, /commentBody\.setAttribute\("data-raw-md", str\(cm, "body"\)\);/);
  assert.match(filtersJava, /hydrateDeferredMarkdown\(row\);/);
  assert.match(filtersJava, /el\.setAttribute\("data-md-rendered", "1"\);/);
  assert.match(css, /\.issue-triage-row\.is-dismissing\s*\{[\s\S]*?pointer-events:\s*none;/);
});

test('CASE-253: verified and resolved issues are treated as finalized and hidden from default triage list', () => {
  assert.match(triageJava, /static boolean isFinalizedIssueStatus\(JSONObject iss\)/);
  assert.match(triageJava, /"wontfix"\.equals\(st\) \|\| "released"\.equals\(st\) \|\| "closed"\.equals\(st\) \|\| "verified"\.equals\(st\)/);
  assert.match(triageJava, /!str\(iss, "resolution_kind"\)\.trim\(\)\.isEmpty\(\)/);
  assert.match(filtersJava, /IssueTriagePanel\.isFinalizedIssueStatus\(iss\)/);
});
