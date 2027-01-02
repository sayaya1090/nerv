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
    'add-ep-domains',
    'open_codex_chatgpt',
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
  assert.match(java, /if \(!commitPendingEp\.get\(\)\) return;/, 'Save must stop when the pending endpoint is invalid');
});

test('CASE-NERV-320: settings-ui i18n keys for Vault/Endpoint editing are symmetric and no longer claim read-only', () => {
  const ko = JSON.parse(read('settings-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('settings-ui/src/main/i18n/language.en.json'));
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

test('CASE-NERV-1449: SettingsNodeConfigPanel adds open_codex_managed auth_mode and /api/settings/open-codex controls', () => {
  const java = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  const bridgeJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');

  // Keep existing open_codex_chatgpt and add open_codex_managed
  assert.ok(java.includes('"open_codex_chatgpt"'), 'must preserve existing open_codex_chatgpt');
  assert.ok(java.includes('"open_codex_managed"'), 'must add open_codex_managed auth_mode');

  // Managed open-codex control ids & 4 required fields + 4 actions
  for (const id of [
    'open-codex-managed-panel',
    'open-codex-workspace',
    'open-codex-seat',
    'open-codex-profile',
    'open-codex-model',
    'open-codex-login-btn',
    'open-codex-test-btn',
    'open-codex-approve-btn',
    'open-codex-revoke-btn',
    'open-codex-status',
    'open-codex-device-box',
    'open-codex-user-code',
    'open-codex-verification-link',
  ]) {
    assert.ok(java.includes(`"${id}"`), `SettingsNodeConfigPanel must expose id "${id}"`);
  }
  for (const field of ['"action"', '"workspace_id"', '"seat_id"', '"profile"', '"model"']) {
    assert.ok(java.includes(field), `open-codex request must serialize ${field}`);
  }
  for (const act of ['"login"', '"test"', '"approve"', '"revoke"']) {
    assert.ok(java.includes(act), `open-codex panel must support action ${act}`);
  }
  assert.ok(java.includes('"verification_url"') && java.includes('"user_code"'), 'login must temporarily render verification_url and user_code');
  assert.ok(java.includes('"https://auth.openai.com/codex/device".equals(verifyUrl)'), 'verification_url link must require the official HTTPS device URL');
  assert.ok(java.includes('"secure".equals(Settings.currentGateway.currentZone())'), 'managed panel must be restricted to secure zone');
  assert.doesNotMatch(java, /localStorage.*user_code|sessionStorage.*user_code|console\.log.*user_code/i, 'must never store or log ephemeral user_code');

  // Host bridge & shell-ui endpoint contract
  assert.ok(hostJava.includes('void manageOpenCodex(String bodyJson, JsonCallback onDone);'), 'Host.java must expose manageOpenCodex');
  assert.ok(bridgeJs.includes('"/api/settings/open-codex"'), 'shell-ui must POST /api/settings/open-codex');
  assert.ok(bridgeJs.includes('requireSecureManager: true'), 'manageOpenCodex must enforce requireSecureManager');
  assert.ok(bridgeJs.includes('refresh: false'), 'manageOpenCodex must not wipe ephemeral device code via immediate refresh');
  assert.ok(bootJs.includes('manageOpenCodex'), 'NervConsole must export manageOpenCodex');

  // Symmetric KO/EN i18n keys
  const ko = JSON.parse(read('settings-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('settings-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'settings.epOpenCodexManaged',
    'settings.openCodexTitle',
    'settings.epManagedDomain',
    'settings.epManagedScope',
    'settings.epManagedCredentials',
    'settings.epManagedRequired',
    'settings.openCodexDesc',
    'settings.openCodexWorkspace',
    'settings.openCodexSeat',
    'settings.openCodexProfile',
    'settings.openCodexModel',
    'settings.openCodexLoginBtn',
    'settings.openCodexTestBtn',
    'settings.openCodexApproveBtn',
    'settings.openCodexRevokeBtn',
    'settings.openCodexRequired',
    'settings.openCodexTestFirst',
    'settings.openCodexError',
    'settings.openCodexDeviceNotice',
    'settings.openCodexStatusPending',
    'settings.openCodexStatusReady',
    'settings.openCodexStatusApproved',
    'settings.openCodexStatusRevoked',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric i18n key ${key}`);
  }
});

test('CASE-NERV-1504: SettingsNodeConfigPanel adds open_agy_managed auth_mode and /api/settings/open-antigravity controls', () => {
  const java = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  const bridgeJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');

  // Preserve Codex paths and add open_agy_managed
  assert.ok(java.includes('"open_codex_chatgpt"'), 'must preserve open_codex_chatgpt');
  assert.ok(java.includes('"open_codex_managed"'), 'must preserve open_codex_managed');
  assert.ok(java.includes('"open_agy_managed"'), 'must add open_agy_managed auth_mode');
  assert.ok(java.includes('"antigravity.google"'), 'open_agy_managed must enforce antigravity.google domain');
  assert.ok(java.includes('"agy"'), 'open_agy_managed must enforce agy harness');

  // Managed open-antigravity control ids & 6 actions
  for (const id of [
    'open-agy-managed-panel',
    'open-agy-workspace',
    'open-agy-seat',
    'open-agy-profile',
    'open-agy-model',
    'open-agy-status',
    'open-agy-login-btn',
    'open-agy-status-btn',
    'open-agy-test-btn',
    'open-agy-approve-btn',
    'open-agy-refresh-btn',
    'open-agy-revoke-btn',
  ]) {
    assert.ok(java.includes(`"${id}"`), `SettingsNodeConfigPanel must expose id "${id}"`);
  }
  for (const act of ['"login"', '"status"', '"test"', '"approve"', '"refresh"', '"revoke"']) {
    assert.ok(java.includes(act), `open-antigravity panel must support action ${act}`);
  }
  for (const st of ['"login_pending"', '"connected"', '"tested"', '"approved"', '"revoked"']) {
    assert.ok(java.includes(st), `open-antigravity panel must handle status ${st}`);
  }
  for (const err of [
    'agy_owner_required',
    'agy_scope_denied',
    'agy_unsupported',
    'agy_login_required',
    'agy_refresh_failed',
    'agy_model_unsupported',
    'agy_test_required',
    'agy_busy',
    'agy_failed',
  ]) {
    assert.ok(java.includes(`"${err}"`), `open-antigravity panel must handle error ${err}`);
  }

  // Host bridge & shell-ui endpoint contract
  assert.ok(hostJava.includes('void manageOpenAntigravity(String bodyJson, JsonCallback onDone);'), 'Host.java must expose manageOpenAntigravity');
  assert.ok(bridgeJs.includes('"/api/settings/open-antigravity"'), 'shell-ui must POST /api/settings/open-antigravity');
  assert.ok(bootJs.includes('manageOpenAntigravity'), 'NervConsole must export manageOpenAntigravity');

  // Symmetric KO/EN i18n keys
  const ko = JSON.parse(read('settings-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('settings-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'settings.epOpenAgyManaged',
    'settings.epManagedAgyDomain',
    'settings.epManagedAgyScope',
    'settings.openAgyTitle',
    'settings.openAgyDesc',
    'settings.openAgyWorkspace',
    'settings.openAgySeat',
    'settings.openAgyProfile',
    'settings.openAgyModel',
    'settings.openAgyLoginBtn',
    'settings.openAgyStatusBtn',
    'settings.openAgyTestBtn',
    'settings.openAgyApproveBtn',
    'settings.openAgyRefreshBtn',
    'settings.openAgyRevokeBtn',
    'settings.openAgyRequired',
    'settings.openAgyTestFirst',
    'settings.openAgyBusy',
    'settings.openAgyError',
    'settings.openAgyHintOwner',
    'settings.openAgyHintScope',
    'settings.openAgyHintUnsupported',
    'settings.openAgyHintLoginRequired',
    'settings.openAgyHintRefreshFailed',
    'settings.openAgyHintModel',
    'settings.openAgyHintTestRequired',
    'settings.openAgyHintBusy',
    'settings.openAgyStatusLoginPending',
    'settings.openAgyStatusConnected',
    'settings.openAgyStatusTested',
    'settings.openAgyStatusApproved',
    'settings.openAgyStatusRevoked',
  ]) {
    assert.ok(ko[key] && en[key], `missing symmetric i18n key ${key}`);
  }
});
