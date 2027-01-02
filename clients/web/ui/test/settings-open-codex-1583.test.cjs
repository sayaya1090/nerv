'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const panelPath = path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java');
const jsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
const bootPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
const koPath = path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json');
const enPath = path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json');

test('CASE-NERV-1583: GET /api/settings/open-codex (no query), all 10 statuses, codex_account_unavailable, no arbitrary multi-select, and no credential storage', () => {
  const panelSrc = fs.readFileSync(panelPath, 'utf8');
  const jsSrc = fs.readFileSync(jsPath, 'utf8');
  const bootSrc = fs.readFileSync(bootPath, 'utf8');

  // 1. Bridge & JS expose listOpenCodex calling GET /api/settings/open-codex with no query params
  assert.match(jsSrc, /function listOpenCodex\(onDone\)\s*\{\s*return apiRequest\("GET",\s*"\/api\/settings\/open-codex",\s*null,\s*onDone/);
  assert.match(bootSrc, /listOpenCodex,\s*manageOpenCodex/);

  // 2. All 10 statuses and codex_account_unavailable handled
  for (const st of [
    'disconnected', 'pending', 'test_required', 'ready', 'approved',
    'revoked', 'error', 'timeout', 'expired', 'login_failed'
  ]) {
    assert.match(panelSrc, new RegExp(`case "${st}":`), `SettingsNodeConfigPanel must handle status ${st}`);
  }
  assert.match(panelSrc, /case "codex_account_unavailable":/);

  // 3. No arbitrary auto-selection on multiple connections & no localStorage/sessionStorage for device codes
  assert.match(panelSrc, /savedConnections\.size\(\) > 1/);
  assert.match(panelSrc, /open-codex-ws-guidance/);
  assert.doesNotMatch(panelSrc, /localStorage|sessionStorage/, 'must never persist open-codex device codes or credentials in browser storage');

  // 4. KO/EN i18n parity for all new keys
  const ko = JSON.parse(fs.readFileSync(koPath, 'utf8'));
  const en = JSON.parse(fs.readFileSync(enPath, 'utf8'));
  for (const k of [
    'settings.openCodexHintAccountUnavailable',
    'settings.openCodexLoading',
    'settings.openCodexMultiSelectPrompt',
    'settings.openCodexRefreshBtn',
    'settings.openCodexSavedCount',
    'settings.openCodexSavedEmpty',
    'settings.openCodexSavedTitle',
    'settings.openCodexChangedBlocked',
    'settings.openCodexStatusDisconnected',
    'settings.openCodexStatusError',
    'settings.openCodexStatusExpired',
    'settings.openCodexStatusLoginFailed',
    'settings.openCodexStatusPendingSaved',
    'settings.openCodexStatusTestRequired',
    'settings.openCodexStatusTimeout',
    'settings.openCodexWsGuideCurrent',
    'settings.openCodexWsGuideNode'
  ]) {
    assert.ok(ko[k], `settings ko missing ${k}`);
    assert.ok(en[k], `settings en missing ${k}`);
  }
});
