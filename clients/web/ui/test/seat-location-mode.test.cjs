const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-215: Seats register and edit forms expose mutually exclusive repository vs local folder mode", () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /new-seat-location-mode/);
  assert.match(seatsJava, /new-seat-mode-repo/);
  assert.match(seatsJava, /new-seat-mode-folder/);
  assert.match(seatsJava, /new-seat-repo/);
  assert.match(seatsJava, /new-seat-repo-start-dir/);
  assert.match(seatsJava, /seat-switch-location-mode/);
  assert.match(seatsJava, /data-location-mode.*repo/);
  assert.match(seatsJava, /data-location-mode.*folder/);
  assert.match(seatsJava, /switchRepoMode\[0\]\s*&&\s*repoSelect/);
  assert.match(seatsJava, /!switchRepoMode\[0\]\s*&&\s*folderInput/);

  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  assert.match(hostJava, /provisionSeat\([^)]*String\s+startDir\s*,\s*String\s+folder\b/);

  const shellJs = read("shell-ui/src/main/webapp/console.js");
  assert.match(shellJs, /function provisionSeat\([^)]*startDir,\s*folder\b/);
  assert.match(shellJs, /cleanFolder\s*\?\s*""\s*:\s*cleanRepo/);
  assert.match(shellJs, /cleanStartDir\s*\?\s*\{start_dir:\s*cleanStartDir\}/);

  const css = read("shell-ui/src/main/webapp/console.css");
  assert.match(css, /\.seat-location-mode\s*\{/);
  assert.match(css, /\.seat-location-group\[hidden\]/);
});

test("CASE-215: seats-ui KO/EN i18n keys for location mode are symmetric", () => {
  const ko = JSON.parse(read("seats-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("seats-ui/src/main/i18n/language.en.json"));
  for (const key of [
    "seats.locationModeLabel",
    "seats.locationModeRepo",
    "seats.locationModeFolder",
    "seats.locationModeRepoHint",
    "seats.locationModeFolderHint",
  ]) {
    assert.ok(ko[key], `missing ko key ${key}`);
    assert.ok(en[key], `missing en key ${key}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
});

test("CASE-NERV-297: workspace seat edit hides host folder option and omits empty new_folder when seat had no folder", () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /allowHostFolder\s*=\s*Host\.canManage\(\)\s*&&\s*str\(payload,\s*"workspace_id"\)\.isEmpty\(\)/);
  assert.match(seatsJava, /if\s*\(!allowHostFolder\)\s*\{\s*swFolderChip\.setAttribute\("hidden",\s*""\);/s);
  assert.match(seatsJava, /hadFolder\s*\?\s*""\s*:\s*null/);
});
