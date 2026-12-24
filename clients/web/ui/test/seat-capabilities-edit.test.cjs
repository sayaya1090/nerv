'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-531: companion edit form renders additional capability chips, filters compatible runtimes, and sends new_required_capabilities', () => {
  const editorJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatEditorForm.java'), 'utf8');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8');
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const demoJs = fs.readFileSync(path.join(uiRoot, 'demo/demo-mock.js'), 'utf8');

  // 1. Edit form capability chips, template change refresh, delegate compatibility warning, and switchSeat wiring
  assert.match(editorJava, /seat-switch-capabilities/, 'SeatEditorForm.java must render .seat-switch-capabilities chip set in edit form');
  assert.match(editorJava, /seat-switch-cap-warning/, 'SeatEditorForm.java must render .seat-switch-cap-warning for incompatible capability selections');
  assert.match(editorJava, /Set<String> editSelectedCaps = new LinkedHashSet<>\(curReqCaps\)/, 'edit form must seed capability selection from curReqCaps');
  assert.match(editorJava, /archSelect\.addEventListener\("change",\s*evt -> rebuildEditCapabilityChips\.run\(\)\)/, 'changing template must rebuild capability chips');
  assert.match(editorJava, /routeSupportsAll\(r,\s*editSelectedCaps\)/, 'edit form must filter compatible delegates against editSelectedCaps');
  assert.match(editorJava, /String nextReqCapsCsv = String\.join\(",",\s*editSelectedCaps\)/, 'edit form must serialize selected capabilities on save');
  assert.match(editorJava, /Host\.switchSeat\([^;]*nextReqCapsCsv\)/, 'edit form must pass nextReqCapsCsv to Host.switchSeat');

  // 2. Host bridge and shell-ui switchSeat wiring
  assert.match(hostJava, /switchSeat\([^)]*newRequiredCapabilitiesCsv/, 'Host.java switchSeat must accept newRequiredCapabilitiesCsv');

  for (const rel of [
    'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = fs.readFileSync(path.join(uiRoot, rel), 'utf8');
    assert.match(js, /function switchSeat\([^)]*newRequiredCapabilitiesCsv/, `${rel} switchSeat must accept newRequiredCapabilitiesCsv`);
    assert.match(js, /body\.new_required_capabilities\s*=\s*String\(newRequiredCapabilitiesCsv\)\.split\(/, `${rel} must send body.new_required_capabilities on switchSeat`);
  }

  // 3. Demo mock keeps required_capabilities in sync on switch
  assert.match(demoJs, /Array\.isArray\(body\.new_required_capabilities\)/, 'demo-mock.js switchDemoSeat should update required_capabilities');

  // 4. Label cleanup: "필수 능력" -> "추가 기능" / "Additional capabilities"
  assert.doesNotMatch(editorJava, /"필수 능력"/, 'SeatEditorForm.java should not use legacy "필수 능력" fallback');
  assert.doesNotMatch(seatsJava, /"필수 능력"/, 'Seats.java should not use legacy "필수 능력" fallback');
});

test('CASE-NERV-531: seats-ui KO/EN i18n updates requiredCaps label to Additional capabilities and keeps parity', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.en.json'), 'utf8'));

  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'seats-ui KO/EN i18n keys must stay symmetric');
  assert.equal(ko['seats.requiredCaps'], '추가 기능');
  assert.equal(en['seats.requiredCaps'], 'Additional capabilities');
  assert.equal(ko['seats.cap.vision_input'], '이미지 입력');
  assert.equal(en['seats.cap.vision_input'], 'Vision input');
  assert.ok(ko['seats.editNoCompatibleDelegate'] && ko['seats.editNoCompatibleDelegate'].length > 0);
  assert.ok(en['seats.editNoCompatibleDelegate'] && en['seats.editNoCompatibleDelegate'].length > 0);
});
