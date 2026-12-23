'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-320: Settings.java enables full add/edit/remove forms for Vaults and Model Endpoints', () => {
  const java = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  for (const id of [
    'add-vault-name',
    'add-vault-zone',
    'add-vault-path',
    'add-vault-btn',
    'add-ep-name',
    'add-ep-zone',
    'add-ep-auth-mode',
    'add-ep-url',
    'add-ep-auth-env',
    'add-ep-model',
    'add-ep-harnesses',
    'add-ep-approved-secure',
    'add-ep-btn',
  ]) {
    assert.ok(java.includes(`"${id}"`), `Settings.java must include control id "${id}"`);
  }
  assert.match(java, /commitPendingVault\.run\(\)/, 'Settings.java save handler must commit pending vault inputs');
  assert.match(java, /commitPendingEp\.run\(\)/, 'Settings.java save handler must commit pending endpoint inputs');
});

test('CASE-NERV-320: settings-ui i18n keys for Vault/Endpoint editing are symmetric and no longer claim read-only', () => {
  const ko = JSON.parse(read('settings-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('settings-ui/src/main/i18n/language.en.json'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  assert.doesNotMatch(ko['settings.s058'], /열람 전용/);
  assert.doesNotMatch(ko['settings.s059'], /열람 전용/);
  assert.doesNotMatch(en['settings.s058'], /read-only/i);
  assert.doesNotMatch(en['settings.s059'], /read-only/i);
  for (const key of [
    'settings.epAuthMode',
    'settings.epHarnesses',
    'settings.epApprovedSecure',
    'settings.epApprovedYes',
    'settings.epApprovedNo',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric i18n key ${key}`);
  }
});
