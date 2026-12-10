const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function readRel(relPath) {
  return fs.readFileSync(path.join(uiRoot, relPath), "utf8");
}

test("View.finishKanban exposes defaultLaneIndex overload while preserving legacy overloads", () => {
  const src = readRel("ui-components/src/main/java/dev/sayaya/nerv/components/View.java");
  assert.match(src, /public static void finishKanban\(HTMLElement lanesContainer\)/);
  assert.match(src, /public static void finishKanban\(HTMLElement lanesContainer, int\[\] counts\)/);
  assert.match(src, /public static void finishKanban\(HTMLElement lanesContainer, int\[\] counts, int defaultLaneIndex\)/);
  assert.match(src, /Carousel\.enhance\(\(HTMLElement\) lanesContainer\.parentElement, lanesContainer, "\.lane", specs, defaultLaneIndex\);/);
});

test("Carousel honors explicit defaultIndex and preserves manual tab selection across refreshes", () => {
  const src = readRel("ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java");
  assert.match(src, /private static final Map<String, Integer> userSelectedIndex = new HashMap<>\(\);/);
  assert.match(src, /int defaultIndex\s*\)/);
  assert.match(src, /resolveInitialIndex\(specs, defaultIndex, userSelectedIndex\.get\(key\)\)/);
  assert.match(src, /if \(remembered != null && remembered >= 0 && remembered < total\)/);
  assert.match(src, /if \(defaultIndex >= 0 && defaultIndex < total\)/);
  assert.match(src, /rememberSelection\(section, key, idx\);/);
});

test("Cases and Releases mobile kanban boards default to the active running lane (index 1)", () => {
  const casesSrc = readRel("cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
  assert.match(casesSrc, /caseLanes\[1\] = laneRunning;[\s\S]*?finishKanban\(lanes, counts, 1\);/);

  const releasesSrc = readRel("releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java");
  assert.match(releasesSrc, /kanbanLaneRunning = kanbanLaneWithIcon[\s\S]*?finishKanban\(lanes, null, 1\);/);
});
