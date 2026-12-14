const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

test("Seats.java clamps long instructions on list cards with expand/collapse toggle while keeping full markdown in detail view", () => {
  const seatsJava = fs.readFileSync(
    path.join(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java"),
    "utf8"
  );

  // Detail view preserves full fieldMarkdown; list cards use preview clamp helper
  assert.match(
    seatsJava,
    /if\s*\(inDetail\)\s*\{\s*fieldMarkdown\(c,\s*Labels\.t\("seats\.instructions",\s*"행동 지침"\),\s*curInst\);\s*\}\s*else\s*\{\s*renderSeatInstructionsPreview\(c,\s*curInst\);\s*\}/
  );
  assert.match(seatsJava, /seat-instructions-preview/);
  assert.match(seatsJava, /val\.classList\.add\("is-clamped"\)/);
  assert.match(seatsJava, /seat-instructions-toggle/);
  assert.match(seatsJava, /val\.classList\.toggle\("is-clamped"\)/);
  assert.match(seatsJava, /seats\.instructionsExpand/);
  assert.match(seatsJava, /seats\.instructionsCollapse/);

  // Symmetric KO / EN i18n keys
  const ko = JSON.parse(
    fs.readFileSync(path.join(uiRoot, "seats-ui/src/main/i18n/language.ko.json"), "utf8")
  );
  const en = JSON.parse(
    fs.readFileSync(path.join(uiRoot, "seats-ui/src/main/i18n/language.en.json"), "utf8")
  );
  assert.ok(ko["seats.instructionsExpand"], "missing ko seats.instructionsExpand");
  assert.ok(ko["seats.instructionsCollapse"], "missing ko seats.instructionsCollapse");
  assert.ok(en["seats.instructionsExpand"], "missing en seats.instructionsExpand");
  assert.ok(en["seats.instructionsCollapse"], "missing en seats.instructionsCollapse");
});

test("console.css defines 3-line clamp max-height, fade overlay, and compact toggle for seat instructions preview", () => {
  const css = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/console.css"),
    "utf8"
  );
  assert.match(
    css,
    /\.seat-instructions-preview\.is-clamped\s*\{[^}]*max-height:\s*4\.8em;[^}]*overflow:\s*hidden;/
  );
  assert.match(
    css,
    /\.seat-instructions-preview\.is-clamped::after\s*\{[^}]*linear-gradient\(/
  );
  assert.match(
    css,
    /md-text-button\.seat-instructions-toggle\s*\{[^}]*--md-text-button-container-height:/
  );
});

test("CASE-221: seat card footer separates primary actions from delete button with divider and matching height", () => {
  const seatsJava = fs.readFileSync(
    path.join(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java"),
    "utf8"
  );
  const css = fs.readFileSync(
    path.join(uiRoot, "shell-ui/src/main/webapp/console.css"),
    "utf8"
  );
  assert.match(seatsJava, /foot\.className\s*=\s*"seat-card-footer"/);
  assert.match(seatsJava, /primaryActions\.className\s*=\s*"seat-card-primary-actions"/);
  assert.match(css, /md-outlined-card\[data-seat-card\]\s*>\s*footer\.seat-card-footer\s*\{[^}]*justify-content:\s*space-between;[^}]*border-top:/s);
  assert.match(css, /md-outlined-card\[data-seat-card\]\s*\.delete-seat-btn\s*\{[^}]*--md-text-button-container-height:\s*40px;[^}]*margin-left:\s*0;/s);
  assert.doesNotMatch(css, /md-outlined-card\[data-seat-card\]\s+footer\s+\.delete-seat-btn\s*\{[^}]*margin-left:\s*auto;/s);
});
