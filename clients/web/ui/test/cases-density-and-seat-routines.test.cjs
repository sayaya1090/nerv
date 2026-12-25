"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

test("CASE-NERV-711: /cases mounts compact #cases-new-cta-btn in .page-heading-actions and prioritizes active overview before create/triage panels", () => {
  const casesJava = read("cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");

  assert.match(casesJava, /mountNewCaseHeadingCta\(canCreateCase\);/);
  assert.match(casesJava, /btn\.id = "cases-new-cta-btn";/);
  assert.match(casesJava, /DomGlobal\.document\.querySelector\("\.page-heading-actions"\)/);
  assert.match(casesJava, /DomGlobal\.document\.querySelector\("details\.new-case-panel"\)/);
  assert.match(casesJava, /Host\.onPageCleanup\(\(\) -> \{[\s\S]*getElementById\("cases-new-cta-btn"\)/);

  // In non-empty overview, renderOverview must run before create and triage panels
  const overviewBranch = casesJava.slice(
    casesJava.indexOf("if (detail.isEmpty()) {\n            renderOverview("),
    casesJava.indexOf("} else {\n            detailPanel.renderDetail(")
  );
  const idxOverview = overviewBranch.indexOf("renderOverview(");
  const idxCreate = overviewBranch.indexOf('panel("create"');
  const idxTriage = overviewBranch.indexOf('panel("triage"');
  assert.ok(idxOverview >= 0 && idxCreate > idxOverview && idxTriage > idxCreate,
    "non-empty /cases overview must render Kanban/overview before create and triage panels");
});

test("CASE-NERV-711: /companions/{id} renders seat-routines panel only in routines tab (no duplicate in config tab) and demo-smoke switches tab", () => {
  const seatsJava = read("seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  const smokeJs = read("demo/demo-smoke.cjs");

  const matches = seatsJava.match(/panel\("seat-routines\/"\s*\+\s*seatId/g) || [];
  assert.equal(matches.length, 1, `expected exactly 1 seat-routines panel registration in Seats.java, found ${matches.length}`);
  assert.match(seatsJava, /else if \("routines"\.equals\(currentHubTab\)\) \{\s*panel\("seat-routines\/" \+ seatId,/);
  assert.match(smokeJs, /data-seat-hub-tab="routines"[\s\S]*#seat-routines-panel/);
});
