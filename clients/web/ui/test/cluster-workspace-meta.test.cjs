'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-522: join_cluster wizard previews workspace_meta and settings marks shared vs local workspace fields with confirm guard', () => {
  const wizardJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/26-setup-wizard-review.js'), 'utf8');
  const authJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/20-settings-auth.js'), 'utf8');
  const wsJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const settingsPanelJava = fs.readFileSync(
    path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java'),
    'utf8'
  );

  // 1. Provisioning wizard dry-run previews remote workspace_meta
  assert.match(wizardJs, /renderChecks\(res\.checks \|\| \[\],\s*res\.workspace_meta \|\| null\)/, 'wizard must pass res.workspace_meta to renderChecks');
  assert.match(wizardJs, /provision-join-meta-preview/, 'wizard must render .provision-join-meta-preview');

  // 2. SettingsNodeConfigPanel marks shared vs local fields with scope badges
  assert.match(settingsPanelJava, /wsName\.setAttribute\("data-cluster-shared",\s*"true"\)/, '#workspace-name must be tagged data-cluster-shared');
  assert.match(settingsPanelJava, /wsDesc\.setAttribute\("data-cluster-shared",\s*"true"\)/, '#workspace-description must be tagged data-cluster-shared');
  assert.match(settingsPanelJava, /sync-scope-badge is-shared/, 'shared fields must render .sync-scope-badge.is-shared');
  assert.match(settingsPanelJava, /sync-scope-badge is-local/, 'local fields must render .sync-scope-badge.is-local');

  // 3. Shared-field edit confirm guard when paired peers > 0
  assert.match(authJs, /kind:\s*"unlock_shared_workspace_edit"/, '20-settings-auth.js must prompt confirm before editing shared fields when peers > 0');
  assert.match(wsJs, /action\.kind==="unlock_shared_workspace_edit"/, 'submitDecision must handle unlock_shared_workspace_edit');

  // 4. CSS styles
  assert.match(css, /\.sync-scope-badge\.is-shared\s*\{/, 'CSS must style .sync-scope-badge.is-shared');
  assert.match(css, /\.sync-scope-badge\.is-local\s*\{/, 'CSS must style .sync-scope-badge.is-local');
  assert.match(css, /\.provision-join-meta-preview\s*\{/, 'CSS must style .provision-join-meta-preview');

  // 5. Symmetric KO/EN i18n keys
  const settingsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const settingsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['settings.scopeShared', 'settings.scopeLocal']) {
    assert.ok(settingsKo[k] && settingsEn[k], `missing settings i18n key ${k}`);
  }
  assert.deepEqual(Object.keys(settingsKo).sort(), Object.keys(settingsEn).sort());

  const shellKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const shellEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of [
    'shell.apply.shared_edit',
    'shell.cluster.scopeShared',
    'shell.cluster.scopeSharedHint',
    'shell.cluster.scopeSharedStandalone',
    'shell.confirm.shared_edit_body',
    'shell.confirm.shared_edit_title',
    'setup.joinMetaRepos',
    'setup.joinMetaStages',
  ]) {
    assert.ok(shellKo[k] && shellEn[k], `missing shell i18n key ${k}`);
  }
  assert.deepEqual(Object.keys(shellKo).sort(), Object.keys(shellEn).sort());
});
