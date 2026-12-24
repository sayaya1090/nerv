const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-NERV-298: Seats.java organizes seat edit into 4 sections with Markdown preview, validation, and workspace folder guard", () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /cardEl\.classList\.toggle\("is-editing",\s*box\.open\)/);
  assert.match(seatsJava, /seat-edit-sections/);
  assert.match(seatsJava, /data-edit-section",\s*"profile"/);
  assert.match(seatsJava, /data-edit-section",\s*"runtime"/);
  assert.match(seatsJava, /data-edit-section",\s*"instructions"/);
  assert.match(seatsJava, /data-edit-section",\s*"workspace"/);
  assert.match(seatsJava, /seat-inst-mode-edit/);
  assert.match(seatsJava, /seat-inst-mode-preview/);
  assert.match(seatsJava, /seat-switch-instructions-preview/);
  assert.match(seatsJava, /instInput\.setAttribute\("rows",\s*"8"\)/);
  assert.match(seatsJava, /seat-edit-validation/);
  assert.match(seatsJava, /seat-switch-cancel-btn/);
  assert.match(seatsJava, /allowHostFolder\s*=\s*Host\.canManage\(\)\s*&&\s*str\(payload,\s*"workspace_id"\)\.isEmpty\(\)/);
  assert.match(seatsJava, /hadFolder\s*\?\s*""\s*:\s*null/);
});

test("CASE-NERV-298: CSS expands seat editor to full width on open with 2-col desktop grid and 1-col mobile fallback", () => {
  const baseCss = read("shell-ui/src/main/webapp/css/00-base-and-shell.css");
  const deckCss = ["20-settings-core.css", "22-mobile-deck-responsive.css", "25-settings-peers-and-routines.css"].map(f => read("shell-ui/src/main/webapp/css/" + f)).join("\n");

  assert.match(deckCss, /\.seat-detail-aside\.is-editing[\s\S]*grid-column:\s*1\s*\/\s*-1/);
  assert.match(deckCss, /\.seat-detail-aside:has\(details\.seat-switch-box\[open\]\)/);
  assert.match(deckCss, /order:\s*-1/);
  assert.match(baseCss, /md-outlined-card:has\(details\.seat-switch-box\[open\]\)/);
  assert.match(baseCss, /details\.seat-switch-box\[open\]\s+\.seat-edit-section\s*>\s*\.form-grid[\s\S]*repeat\(2,\s*minmax\(0,\s*1fr\)\)/);
  assert.match(baseCss, /@media\s*\(max-width:\s*759px\)[\s\S]*\.seat-edit-section\s*>\s*\.form-grid[\s\S]*minmax\(0,\s*1fr\)/);
});

test("CASE-NERV-298: seats-ui KO/EN i18n keys for seat edit sections and preview are symmetric", () => {
  const ko = JSON.parse(read("seats-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("seats-ui/src/main/i18n/language.en.json"));
  for (const key of [
    "seats.editSectionProfile",
    "seats.editSectionRuntime",
    "seats.editSectionInstructions",
    "seats.editModeWrite",
    "seats.editModePreview",
    "seats.instructionsEmptyPreview",
    "seats.workspaceRepoOnlyHint",
    "seats.editCancel",
    "seats.editIdRequired",
  ]) {
    assert.ok(ko[key], `missing ko key ${key}`);
    assert.ok(en[key], `missing en key ${key}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
});

test("CASE-NERV-681: unifies seat edit entry point per view and aligns seats.s027 KO/EN labels", () => {
  const seatsJava = read("seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  const ko = JSON.parse(read("seats-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("seats-ui/src/main/i18n/language.en.json"));

  assert.match(seatsJava, /if \(inDetail\)\s*\{[\s\S]*?seatEditorForm\.renderSeatSwitchBox\(/, "inline edit details box must only render in detail view");
  assert.match(seatsJava, /if \(canManage && !inDetail\)\s*\{[\s\S]*?edit-seat-btn/, "footer edit button must only render on list cards");
  assert.equal(ko["seats.s027"], "에이전트 편집 (이름·역할·런타임·모델)");
  assert.equal(en["seats.s027"], "Edit agent (profile · runtime · model)");
});
