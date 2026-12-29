const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAllConsoleCss } = require("./read-all-css.cjs");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const releasesJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
const casesJava = fs.readFileSync(
  path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java"),
  "utf8"
);
const consoleCss = readAllConsoleCss(path.resolve(__dirname, ".."));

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
  assert.match(consoleCss, /\.archived-at-badge\s*\{[^}]*tabular-nums;/);
});

test("Cases.java and ReleaseDetailCard.java sort archived lists by archived_at descending and render date badges", () => {
  const viewJava = fs.readFileSync(
    path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/View.java"),
    "utf8"
  );
  assert.match(viewJava, /public static double parseIsoMillis\(String iso\)/);
  assert.match(viewJava, /public static String formatArchivedTimestamp\(String iso\)/);

  // Cases.java sorting + date badge + search blob
  assert.match(casesJava, /sortedRows\.sort\(\(a,\s*b\)\s*->/);
  assert.match(casesJava, /parseIsoMillis\(str\(b,\s*"archived_at"\)\)/);
  assert.match(casesJava, /formatArchivedTimestamp\(archivedAt\)/);
  assert.match(casesJava, /timeEl\.className = "archived-at-badge";/);
  assert.match(casesJava, /timeEl\.setAttribute\("datetime",\s*archivedAt\);/);
  assert.match(casesJava, /timeEl\.setAttribute\("title",\s*archivedAt\);/);
  assert.match(casesJava, /cases\.archivedAtPrefix/);

  // Releases.java / ReleaseDetailCard.java sorting + dependency tracking + date badge
  assert.match(releasesJava, /fields\(row,\s*"archived_at"\)/);
  assert.match(releasesJava, /sortedRows\.sort\(\(a,\s*b\)\s*->/);
  assert.match(releasesJava, /Double\.compare\(parseIsoMillis\(archB\),\s*parseIsoMillis\(archA\)\)/);
  assert.match(releasesJava, /formatArchivedTimestamp\(archivedAt\)/);
  assert.match(releasesJava, /timeEl\.className = "archived-at-badge";/);
  assert.match(releasesJava, /releases\.archivedAtPrefix/);

  // Symmetric KO/EN i18n keys
  const casesKo = JSON.parse(fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/i18n/language.ko.json"), "utf8"));
  const casesEn = JSON.parse(fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/i18n/language.en.json"), "utf8"));
  const relKo = JSON.parse(fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/i18n/language.ko.json"), "utf8"));
  const relEn = JSON.parse(fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/i18n/language.en.json"), "utf8"));
  assert.ok(casesKo["cases.archivedAtPrefix"]);
  assert.ok(casesEn["cases.archivedAtPrefix"]);
  assert.ok(relKo["releases.archivedAtPrefix"]);
  assert.ok(relEn["releases.archivedAtPrefix"]);
});
