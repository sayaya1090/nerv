'use strict';

// Consolidated static source/CSS regression guards for /companions (seats-ui).
// Consolidates:
//   - seat-capabilities-edit.test.cjs
//   - seat-consult-writable-paths.test.cjs
//   - seat-edit-layout.test.cjs
//   - seat-instructions-clamp.test.cjs
//   - seat-location-mode.test.cjs
//   - seat-restart.test.cjs
// (Redundant KO/EN key-set symmetry checks are enforced centrally by i18n-integrity.test.cjs;
//  semantic wording/placeholder edge cases are preserved below.)

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-531: companion edit form renders additional capability chips, filters compatible runtimes, and sends new_required_capabilities', () => {
  const editorJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatEditorForm.java');
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  const demoJs = read('demo/demo-mock.js');

  assert.match(editorJava, /seat-switch-capabilities/);
  assert.match(editorJava, /seat-switch-cap-warning/);
  assert.match(editorJava, /Set<String> editSelectedCaps = new LinkedHashSet<>\(curReqCaps\)/);
  assert.match(editorJava, /archSelect\.addEventListener\("change",\s*evt -> rebuildEditCapabilityChips\.run\(\)\)/);
  assert.match(editorJava, /routeSupportsAll\(r,\s*editSelectedCaps\)/);
  assert.match(editorJava, /String nextReqCapsCsv = String\.join\(",",\s*editSelectedCaps\)/);
  assert.match(editorJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.switchSeat\([^;]*nextReqCapsCsv\)/);
  assert.match(hostJava, /switchSeat\([^)]*newRequiredCapabilitiesCsv/);

  for (const rel of [
    'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = read(rel);
    assert.match(js, /function switchSeat\([^)]*newRequiredCapabilitiesCsv/);
    assert.match(js, /body\.new_required_capabilities\s*=\s*String\(newRequiredCapabilitiesCsv\)\.split\(/);
  }

  assert.match(demoJs, /Array\.isArray\(body\.new_required_capabilities\)/);
  assert.doesNotMatch(editorJava, /"필수 능력"/);
  assert.doesNotMatch(seatsJava, /"필수 능력"/);

  const ko = JSON.parse(read('seats-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('seats-ui/src/main/i18n/language.en.json'));
  assert.equal(ko['seats.requiredCaps'], '추가 기능');
  assert.equal(en['seats.requiredCaps'], 'Additional capabilities');
  assert.equal(ko['seats.cap.vision_input'], '이미지 입력');
  assert.equal(en['seats.cap.vision_input'], 'Vision input');
});

test('CASE-NERV-400: Seats.java, Host.java, and shell-ui wire consult_writable_paths with neutral placeholder', () => {
  const seatsJava = readModuleJava(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  assert.match(seatsJava, /new-seat-consult-writable-paths/);
  assert.match(seatsJava, /seat-switch-consult-writable-paths/);
  assert.match(seatsJava, /values\(row,\s*"consult_writable_paths"\)/);
  assert.doesNotMatch(seatsJava, /\.omc/);

  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  assert.match(hostJava, /provisionSeat\([^)]*consultWritablePathsCsv/);
  assert.match(hostJava, /switchSeat\([^)]*newConsultWritablePathsCsv/);

  for (const rel of [
    'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = read(rel);
    assert.match(js, /consult_writable_paths:\s*consultWritable/);
    assert.match(js, /body\.new_consult_writable_paths\s*=/);
  }

  const ko = JSON.parse(read('seats-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('seats-ui/src/main/i18n/language.en.json'));
  assert.doesNotMatch(ko['seats.consultWritablePathsPlaceholder'], /\.omc/);
  assert.doesNotMatch(en['seats.consultWritablePathsPlaceholder'], /\.omc/);
  assert.match(ko['seats.consultWritablePathsPlaceholder'], /docs\/drafts/);
  assert.match(en['seats.consultWritablePathsPlaceholder'], /docs\/drafts/);
});

test('CASE-NERV-298: Seats.java organizes seat edit into 4 sections with Markdown preview and responsive full-width layout', () => {
  const seatsJava = readModuleJava(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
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

  const baseCss = read('shell-ui/src/main/webapp/css/01-shell-layout.css') + '\n' + read('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const deckCss = ['20-settings-core.css', '22-mobile-deck-responsive.css', '25-settings-peers-and-routines.css'].map(f => read('shell-ui/src/main/webapp/css/' + f)).join('\n');
  assert.match(deckCss, /\.seat-detail-aside\.is-editing[\s\S]*grid-column:\s*1\s*\/\s*-1/);
  assert.match(deckCss, /\.seat-detail-aside:has\(details\.seat-switch-box\[open\]\)/);
  assert.match(deckCss, /order:\s*-1/);
  assert.match(baseCss, /md-outlined-card:has\(details\.seat-switch-box\[open\]\)/);
  assert.match(baseCss, /details\.seat-switch-box\[open\]\s+\.seat-edit-section\s*>\s*\.form-grid[\s\S]*repeat\(2,\s*minmax\(0,\s*1fr\)\)/);
  assert.match(baseCss, /@media\s*\(max-width:\s*759px\)[\s\S]*\.seat-edit-section\s*>\s*\.form-grid[\s\S]*minmax\(0,\s*1fr\)/);
});

test('CASE-223: Seats.java clamps long instructions on list cards, keeps detail markdown, and places delete icon in card header', () => {
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  const css = read('shell-ui/src/main/webapp/console.css');

  assert.match(
    seatsJava,
    /if\s*\(inDetail\)\s*\{\s*fieldMarkdown\(c,\s*Labels\.t\("seats\.instructions",\s*"행동 지침"\),\s*curInst\);\s*\}\s*else\s*\{\s*renderSeatInstructionsPreview\(c,\s*curInst\);\s*\}/
  );
  assert.match(seatsJava, /seat-instructions-preview/);
  assert.match(seatsJava, /val\.classList\.add\("is-clamped"\)/);
  assert.match(seatsJava, /seat-instructions-toggle/);
  assert.match(seatsJava, /val\.classList\.toggle\("is-clamped"\)/);
  assert.match(seatsJava, /add\(headEl,\s*"md-icon-button"/);
  assert.match(seatsJava, /delSeatBtn\.className\s*=\s*"delete-seat-btn"/);
  assert.match(seatsJava, /foot\.className\s*=\s*"seat-card-footer"/);
  assert.doesNotMatch(seatsJava, /seat-card-primary-actions/);

  assert.match(css, /\.seat-instructions-preview\.is-clamped\s*\{[^}]*max-height:\s*4\.8em;[^}]*overflow:\s*hidden;/);
  assert.match(css, /\.seat-instructions-preview\.is-clamped::after\s*\{[^}]*linear-gradient\(/);
  assert.match(css, /md-text-button\.seat-instructions-toggle\s*\{[^}]*--md-text-button-container-height:/);
  assert.match(css, /md-outlined-card\[data-seat-card\]\s*>\s*header\s+\.delete-seat-btn\s*\{[^}]*margin-left:\s*auto;/s);
  assert.match(css, /md-outlined-card\[data-seat-card\]\s*>\s*footer\.seat-card-footer\s*\{[^}]*margin-top:\s*auto;[^}]*border-top:/s);
});

test('CASE-215 / CASE-NERV-297: Seats forms expose mutually exclusive repo vs local folder mode and workspace edit hides host folder', () => {
  const seatsJava = readModuleJava(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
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
  assert.match(seatsJava, /allowHostFolder\s*=\s*(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.canManage\(\)\s*&&\s*str\(payload,\s*"workspace_id"\)\.isEmpty\(\)/);
  assert.match(seatsJava, /if\s*\(!allowHostFolder\)\s*\{\s*swFolderChip\.setAttribute\("hidden",\s*""\);/s);
  assert.match(seatsJava, /hadFolder\s*\?\s*""\s*:\s*null/);

  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  assert.match(hostJava, /provisionSeat\([^)]*String\s+startDir\s*,\s*String\s+folder\b/);

  const shellJs = read('shell-ui/src/main/webapp/console.js');
  assert.match(shellJs, /function provisionSeat\([^)]*startDir,\s*folder\b/);
  assert.match(shellJs, /cleanFolder\s*\?\s*""\s*:\s*cleanRepo/);
  assert.match(shellJs, /cleanStartDir\s*\?\s*\{start_dir:\s*cleanStartDir\}/);

  const css = read('shell-ui/src/main/webapp/console.css');
  assert.match(css, /\.seat-location-mode\s*\{/);
  assert.match(css, /\.seat-location-group\[hidden\]/);
});

test('CASE-NERV-295: Seats.java and shell-ui wire restartSeat to POST /api/seats/{seatID}/restart with busy confirm and dedup guard', () => {
  const seatsJava = read('seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java');
  assert.match(seatsJava, /Labels\.t\("seats\.restart",\s*"재부팅"\)/);
  assert.match(seatsJava, /restartBtn\.classList\.add\("restart-seat-btn"\)/);
  assert.match(seatsJava, /restartBtn\.setAttribute\("data-seat-restart",\s*seatId\)/);
  assert.match(seatsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.restartSeat\(seatId,\s*seatZone,\s*seatBusy\)/);
  assert.match(seatsJava, /Icons\.ARROWS_ROTATE/);

  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  assert.match(hostJava, /public static native void restartSeat\(String seatId, String zone, boolean busy\);/);

  const coreJs = read('shell-ui/src/main/webapp/js/09-manager-actions.js');
  const wsJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.match(coreJs, /const restartingSeats = new Set\(\)/);
  assert.match(coreJs, /function restartSeat\(seatId,\s*seatZone,\s*busy\)/);
  assert.match(coreJs, /pending = \{kind: "restart_seat"/);
  assert.match(coreJs, /\/api\/seats\/"\s*\+\s*encodeURIComponent\(sid\)\s*\+\s*"\/restart"/);
  assert.match(wsJs, /restart_seat\(action\b/);
  assert.match(wsJs, /\/api\/seats\/"\+encodeURIComponent\(action\.seatId\)\+"\/restart"/);
  assert.match(bootJs, /\brestartSeat\b/);
});

test('CASE-NERV-1437: missing role options retain the full ID as value and impact rows resolve labels', () => {
  const dir = 'seats-ui/src/main/java/dev/sayaya/nerv/seats/';
  const roles = read(dir + 'TeamRolesPanel.java');
  assert.ok(roles.includes('str(obj(payload, "seat_names"), entry[0]).trim()'));
  assert.ok(roles.includes('appendSelectOpt(seatSel, entry[0], (name.isEmpty() ? entry[0] : name)'));
  assert.ok(read(dir + 'JudgeModelsPanel.java').includes('seatDisplayName(payload, str(target, "seat_id"))'));
});
