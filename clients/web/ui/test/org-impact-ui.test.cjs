const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

// CASE-NERV-1559: Organization impact evaluation UI and /api/telemetry/org-impact calls are separated
// out of core Seats/Cost/Shell into examples/ext-org-analysis so uninstalled hosts expose zero DOM/API calls.
test("CASE-NERV-1559: core UI removes org-impact panels and dedicated /api/telemetry/org-impact calls", () => {
  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  assert.doesNotMatch(hostJava, /\bloadOrgImpact\s*\(/);
  assert.doesNotMatch(hostJava, /\bdiagnoseOrgOptimization\s*\(/);

  const shellJs = read("shell-ui/src/main/webapp/console.js");
  assert.doesNotMatch(shellJs, /async function loadOrgImpact\(/);
  assert.doesNotMatch(shellJs, /\/api\/telemetry\/org-impact/);

  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.doesNotMatch(seatsJava, /org-impact-panel/);
  assert.doesNotMatch(seatsJava, /loadOrgImpact\(/);

  const costJava = read("cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java");
  assert.doesNotMatch(costJava, /cost-org-impact-panel/);
  assert.doesNotMatch(costJava, /loadOrgImpact\(/);

  const pluginUi = fs.readFileSync(path.resolve(uiRoot, "../../../examples/ext-org-analysis/ui.js"), "utf8");
  assert.match(pluginUi, /kindImpact/);
  assert.match(pluginUi, /kindDiagnosis/);
  assert.match(pluginUi, /modeStandalone/);
  assert.match(pluginUi, /modeCoupled/);
  assert.match(pluginUi, /diagnosis_requires_coupling/);
});
