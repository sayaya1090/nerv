'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('Seats.java, Host.java, and 10-workspace-and-releases.js wire consult_writable_paths for provision and switch', () => {
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.match(seatsJava, /new-seat-consult-writable-paths/, 'Seats.java must render #new-seat-consult-writable-paths in provision form');
  assert.match(seatsJava, /seat-switch-consult-writable-paths/, 'Seats.java must render .seat-switch-consult-writable-paths in edit form');
  assert.match(seatsJava, /values\(row,\s*"consult_writable_paths"\)/, 'Seats.java must read consult_writable_paths from seat row');

  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  assert.match(hostJava, /provisionSeat\([^)]*consultWritablePathsCsv/, 'Host.java provisionSeat must accept consultWritablePathsCsv');
  assert.match(hostJava, /switchSeat\([^)]*newConsultWritablePathsCsv/, 'Host.java switchSeat must accept newConsultWritablePathsCsv');

  for (const rel of [
    'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = fs.readFileSync(path.join(uiRoot, rel), 'utf8');
    assert.match(js, /consult_writable_paths:\s*consultWritable/, `${rel} must send consult_writable_paths on provisionSeat`);
    assert.match(js, /body\.new_consult_writable_paths\s*=/, `${rel} must send new_consult_writable_paths on switchSeat`);
  }
});

test('seats-ui i18n defines symmetric ko/en keys for consult writable paths', () => {
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of [
    'seats.consultWritablePaths',
    'seats.consultWritablePathsPlaceholder',
    'seats.consultWritablePathsHint',
  ]) {
    assert.ok(ko[key] && ko[key].trim().length > 0, `ko i18n missing ${key}`);
    assert.ok(en[key] && en[key].trim().length > 0, `en i18n missing ${key}`);
  }
  // CASE-NERV-400: placeholder uses general relative path examples instead of tool-specific .omc
  assert.doesNotMatch(ko['seats.consultWritablePathsPlaceholder'], /\.omc/);
  assert.doesNotMatch(en['seats.consultWritablePathsPlaceholder'], /\.omc/);
  assert.match(ko['seats.consultWritablePathsPlaceholder'], /docs\/drafts/);
  assert.match(en['seats.consultWritablePathsPlaceholder'], /docs\/drafts/);
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.doesNotMatch(seatsJava, /\.omc/);
});
