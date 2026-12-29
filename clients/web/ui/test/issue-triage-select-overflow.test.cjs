const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAllConsoleCss } = require("./read-all-css.cjs");

const uiRoot = path.resolve(__dirname, "..");
const css = readAllConsoleCss(path.resolve(__dirname, ".."));
const casesJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java"), "utf8");
const triageJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java"), "utf8");

test("issue-bulk 3-mode panel and assign dropdown enforce full width without 420px overflow cap", () => {
  assert.match(css, /\.issue-bulk-bar\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-quick\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-assign\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-assign md-outlined-select\s*\{[\s\S]*?width:\s*100%;[\s\S]*?max-width:\s*100%;[\s\S]*?min-width:\s*0;/);
  assert.match(css, /md-filter-chip\.issue-bulk-mode-chip\s*\{[^}]*--md-filter-chip-selected-container-color:\s*var\(--md-sys-color-primary\)[^}]*--md-filter-chip-selected-label-text-color:\s*var\(--md-sys-color-on-primary\)/);
  assert.match(css, /\.issue-bulk-panel\[hidden\]\s*\{[\s\S]*?display:\s*none !important;/);
  assert.match(css, /@media \(max-width: 820px\)\s*\{[\s\S]*?\.issue-bulk-assign md-outlined-select\s*\{[\s\S]*?width:\s*100%;[\s\S]*?max-width:\s*100%;[\s\S]*?min-width:\s*0;/);
  assert.match(css, /md-select-option \[slot="headline"\]\s*\{[\s\S]*?overflow:\s*hidden;[\s\S]*?text-overflow:\s*ellipsis;/);
});

test("CASE-248: #assign-target-case uses clamp-menu-width, CJK display-width truncation, and separate display-text/headline", () => {
  assert.match(triageJava, /targetSelect\.id = "assign-target-case";/);
  assert.match(triageJava, /targetSelect\.setAttribute\("clamp-menu-width", ""\);/);
  assert.match(triageJava, /String shortGoal = host\.truncateOptionLabel\(cGoal, 28\);/);
  assert.match(triageJava, /host\.appendSelectOption\(targetSelect, cid, fullLabel, isSel, fullLabel, displayText\);/);
  assert.match(casesJava, /static String truncateOptionLabel\(String text, int maxCols\)/);
  assert.match(casesJava, /int w = ch > 0x7f \? 2 : 1;/);
  assert.match(casesJava, /opt\.setAttribute\("display-text", displayText\);/);
});

test("CASE-248: IssueTriagePanel renders 3-mode selector and disables bulk submit buttons when 0 issues are selected", () => {
  assert.match(triageJava, /bulkStatus\.className = "issue-bulk-status";/);
  assert.match(triageJava, /modeBar\.className = "issue-bulk-mode-bar";/);
  assert.match(triageJava, /proposePanel\.setAttribute\("data-bulk-panel", "propose"\);/);
  assert.match(triageJava, /assignPanel\.setAttribute\("data-bulk-panel", "assign"\);/);
  assert.match(triageJava, /bundleBox\.setAttribute\("data-bulk-panel", "create"\);/);
  assert.match(triageJava, /Runnable syncBulkSelectionState = \(\) -> \{/);
  assert.match(triageJava, /if \(hasSelection\) btn\.removeAttribute\("disabled"\);/);
  assert.match(triageJava, /else btn\.setAttribute\("disabled", ""\);/);
});
