const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

test("CASE-212: /seats org-impact-panel & /cost org-impact summary share /api/telemetry/org-impact", () => {
  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  assert.match(hostJava, /void\s+loadOrgImpact\s*\(\s*String\s+provisionId\s*,\s*int\s+windowDays\s*,\s*JsonCallback\s+onDone\s*\)/);

  const shellJs = read("shell-ui/src/main/webapp/console.js");
  assert.match(shellJs, /async function loadOrgImpact\(/);
  assert.match(shellJs, /\/api\/telemetry\/org-impact\?/);

  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /org-impact-panel/);
  assert.match(seatsJava, /(Host|RxHost)\.loadOrgImpact\(/);
  assert.match(seatsJava, /avg_exec_wait_ms/);
  assert.match(seatsJava, /cost_per_completed_case_usd/);
  assert.match(seatsJava, /rework_rate/);
  assert.match(seatsJava, /handoff_round_trips/);
  assert.match(seatsJava, /operator_interventions/);
  assert.match(seatsJava, /org-impact-confounder/);
  assert.match(seatsJava, /review_keep_or_reassign/);
  assert.match(seatsJava, /specialized_sessions/);

  const seatsMainJava = read("seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.doesNotMatch(seatsMainJava, /panel\("org-impact"/, "Seats.java must not render duplicate org-impact panel on /companions list");

  const costJava = read("cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java");
  assert.match(costJava, /cost-org-impact-panel/);
  assert.match(costJava, /Host\.loadOrgImpact\(/);
  assert.match(costJava, /cost_per_completed_case_usd/);
  assert.match(costJava, /tokens_per_completed_case/);
  assert.match(costJava, /cost-org-impact-refresh-btn/);
  assert.match(costJava, /org-impact-confounder/);
  assert.doesNotMatch(costJava, /cost-org-impact-seats-btn/, "Cost.java must not link back to removed /companions org-impact panel");

  const css = read("shell-ui/src/main/webapp/console.css");
  assert.match(css, /\.org-impact-panel/);
  assert.match(css, /\.org-impact-grid/);
  assert.match(css, /\.org-impact-confounder/);
});

test("CASE-212: KO/EN i18n keys for org impact in seats-ui and cost-ui are symmetric", () => {
  for (const mod of ["seats-ui", "cost-ui"]) {
    const ko = JSON.parse(read(`${mod}/src/main/i18n/language.ko.json`));
    const en = JSON.parse(read(`${mod}/src/main/i18n/language.en.json`));
    assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), `${mod} KO/EN keys must match`);
  }
});
