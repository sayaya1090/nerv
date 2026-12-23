const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const releasesJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
const casesJava = fs.readFileSync(
  path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java"),
  "utf8"
);
const consoleCss = fs.readFileSync(
  path.join(uiRoot, "shell-ui/src/main/webapp/console.css"),
  "utf8"
);

test("Releases.java provides #archived-releases-panel with #archive-release-search and multi-field filtering", () => {
  assert.match(releasesJava, /panel\.id = "archived-releases-panel";/);
  assert.match(releasesJava, /searchField\.id = "archive-release-search";/);
  assert.match(releasesJava, /countEl\.className = "archive-result-count";/);
  assert.match(releasesJava, /releaseStateLabel\(state\)/);
  assert.match(releasesJava, /strings\(r,\s*"included_cases"\)/);
  assert.match(releasesJava, /setReleaseArchived\(relId,\s*false\)/);
  assert.match(releasesJava, /showArchivedReleases = true;/);
});

test("Cases.java #archived-cases-panel displays result count, distinct empty message, and searches aborted/workspace/PRs", () => {
  assert.match(casesJava, /panel\.id = "archived-cases-panel";/);
  assert.match(casesJava, /searchField\.id = "archive-case-search";/);
  assert.match(casesJava, /countEl\.className = "archive-result-count";/);
  assert.match(casesJava, /values\(row,\s*"pull_requests"\)/);
  assert.match(casesJava, /str\(row,\s*"workspace_id"\)/);
  assert.match(casesJava, /cases\.archiveNoneYet/);
  assert.match(casesJava, /cases\.archiveResultCount/);
});

test("console.css styles .archive-result-count for archived search toolbars", () => {
  assert.match(consoleCss, /\.archive-result-count\s*\{[^}]*tabular-nums;/);
});
