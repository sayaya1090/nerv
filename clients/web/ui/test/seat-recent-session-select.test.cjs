'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-397: companion detail session resume exposes recent-session md-outlined-select dropdown with custom ID option', () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /recentSessionSelect\.id = "ask-seat-recent-session-select";/, '#ask-seat-recent-session-select must be rendered');
  assert.match(seatsJava, /createElement\("md-outlined-select"\)[\s\S]*?ask-seat-recent-session-select/, 'recent session selector must use md-outlined-select');
  assert.match(seatsJava, /"__custom__"/, 'recent session dropdown must retain custom session ID option');
  assert.match(seatsJava, /sessionBox\.startNewSession\(\);/, 'selecting custom option must reveal direct session ID input');
  assert.match(seatsJava, /sessionBox\.selectExisting\(picked\);/, 'selecting a recent session must switch active session');

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['seats.recentSessions', 'seats.customSessionOption']) {
    assert.ok(ko[k] && en[k], `missing symmetric seats i18n key ${k}`);
  }
});
