const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.css"), "utf8");
const casesJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java"), "utf8");
const triageJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java"), "utf8");

test("issue-bulk-assign dropdown and containers enforce max-width: 100% and min-width: 0", () => {
  assert.match(css, /\.issue-bulk-bar\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-quick\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-assign\s*\{[\s\S]*?min-width:\s*0;[\s\S]*?max-width:\s*100%;/);
  assert.match(css, /\.issue-bulk-assign md-outlined-select\s*\{[\s\S]*?width:\s*100%;[\s\S]*?max-width:\s*min\(100%, 420px\);[\s\S]*?min-width:\s*0;/);
  assert.match(css, /@media \(max-width: 820px\)\s*\{[\s\S]*?\.issue-bulk-assign md-outlined-select\s*\{[\s\S]*?width:\s*100%;[\s\S]*?max-width:\s*100%;[\s\S]*?min-width:\s*0;/);
  assert.match(css, /md-select-option \[slot="headline"\]\s*\{[\s\S]*?overflow:\s*hidden;[\s\S]*?text-overflow:\s*ellipsis;/);
});

test("Cases.java truncates long goal labels in #assign-target-case while preserving full tooltip title", () => {
  assert.match(triageJava, /targetSelect\.id = "assign-target-case";/);
  assert.match(triageJava, /String shortGoal = (?:host\.)?truncateOptionLabel\(cGoal, 36\);/);
  assert.match(triageJava, /(?:host\.)?appendSelectOption\(targetSelect, cid, displayLabel, isSel, fullLabel\);/);
  assert.match(casesJava, /static String truncateOptionLabel\(String text, int maxChars\)/);
});
