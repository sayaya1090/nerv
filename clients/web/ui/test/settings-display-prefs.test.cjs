'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.css removes legacy checkbox .scanline-switch::after dot and aligns theme/scanline controls', () => {
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.doesNotMatch(css, /\.scanline-switch::after/, 'legacy .scanline-switch::after dot must be removed');
  assert.doesNotMatch(css, /\.scanline-switch:checked/, 'legacy .scanline-switch:checked rules must be removed');
  assert.match(css, /\.theme-control-box\s*\{[^}]*display:\s*flex;[^}]*align-items:\s*center;[^}]*min-height:\s*56px;/s);
});

test('Settings.java and shell-ui sync #theme icon after panel mounts into live DOM', () => {
  const settings = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  assert.match(
    settings,
    /panel\("settings-display",[^\n]+\);\s*(Host\.syncPreferenceControls|bindLivePreferencesAndSession)\(\);/,
    'Settings.java must sync preference controls (via Live.prefs() or Host.syncPreferenceControls()) after settings-display panel mounts into the live DOM'
  );
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  assert.match(
    bootJs,
    /syncPreferenceControls:\s*\(\)\s*=>\s*\{\s*applyStaticLabels\(\);\s*queueMicrotask\(applyStaticLabels\);\s*\}/,
    'syncPreferenceControls must also defer via queueMicrotask so staged panels receive theme toggle SVG icons'
  );
});

test('CASE-NERV-392: /settings groups panels into 4 hierarchical category tabs and moves display prefs to access/bottom', () => {
  const settings = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  assert.match(settings, /nav\.id = "settings-category-tabs";/, '#settings-category-tabs must be rendered');
  for (const tabId of ['core', 'resources', 'cluster', 'access']) {
    assert.match(settings, new RegExp(`"${tabId}",\\s*Labels\\.t\\(`), `category tab ${tabId} must exist`);
  }
  assert.match(settings, /querySelectorAll\("\[data-panel-key\]"\)/, 'tab switcher must target View.panel data-panel-key elements');

  // Verify hierarchy order in global settings: tabs -> doctor -> runtime -> workspaces -> peers -> cluster-upgrade -> access -> display
  const idxTabs = settings.indexOf('panel("settings-tabs"');
  const idxDoctor = settings.indexOf('panel("settings-doctor"');
  const idxRuntime = settings.indexOf('panel("settings-runtime"');
  const idxWorkspaces = settings.indexOf('panel("settings-workspaces"');
  const idxPeers = settings.indexOf('panel("settings-peers"');
  const idxUpgrade = settings.indexOf('panel("settings-cluster-upgrade"');
  const idxAccess = settings.indexOf('panel("settings-access"');
  const idxDisplayGlobal = settings.lastIndexOf('panel("settings-display"');
  assert.ok(idxTabs > 0 && idxTabs < idxDoctor && idxDoctor < idxRuntime && idxRuntime < idxWorkspaces && idxWorkspaces < idxPeers && idxPeers < idxUpgrade && idxUpgrade < idxAccess && idxAccess < idxDisplayGlobal,
    'global /settings panels must follow hierarchical order with settings-display last under access tab');

  // Verify workspace settings places settings-ws-scope before settings-display
  const idxWsScope = settings.indexOf('panel("settings-ws-scope"');
  const idxFirstDisplay = settings.indexOf('panel("settings-display"');
  assert.ok(idxWsScope > 0 && idxWsScope < idxFirstDisplay, 'workspace settings must render settings-ws-scope before settings-display');

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.settings-category-tabs\s*\{/);
  assert.match(css, /\.settings-editor-panel\[data-tab-view="core"\]/);
  assert.match(css, /\.settings-editor-panel\[data-tab-view="resources"\]/);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['settings.tabsAria', 'settings.tabCore', 'settings.tabResources', 'settings.tabCluster', 'settings.tabAccess']) {
    assert.ok(ko[k] && en[k], `missing symmetric tab i18n key ${k}`);
  }
});

test('CASE-NERV-458: workspace /settings removes duplicate node-admin button, naturalizes members heading, and marks personal browser prefs', () => {
  const settings = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  const authPanel = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsAuthPanel.java'), 'utf8');

  // 1. No duplicate #open-node-settings button inside workspace /settings banner
  assert.doesNotMatch(settings, /open-node-settings/, 'workspace /settings must not render redundant #open-node-settings button');

  // 2. Workspace membership panel uses settings.wsMembersTitle while global user form preserves auth.workspaceRoles
  assert.match(authPanel, /Labels\.t\("settings\.wsMembersTitle"/, 'SettingsAuthPanel should use settings.wsMembersTitle for single-workspace membership heading');
  assert.match(authPanel, /Labels\.t\("auth\.workspaceRoles"/, 'SettingsAuthPanel should keep auth.workspaceRoles for global user-creation form legend');

  // 3. Personal browser display preferences badge & hint
  assert.match(settings, /prefs-personal-badge/, 'Settings.java should render .prefs-personal-badge on display preferences card');
  assert.match(settings, /settings\.displayPersonalBadge/, 'Settings.java should use settings.displayPersonalBadge');
  assert.match(settings, /settings\.displayPersonalHint/, 'Settings.java should use settings.displayPersonalHint');

  // 4. Symmetric KO/EN i18n keys
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['settings.wsMembersTitle', 'settings.displayPersonalBadge', 'settings.displayPersonalHint']) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
});

test('CASE-NERV-521: openUserManagement hydrates #workspace-form alongside #workspace-membership via /api/workspace/config', () => {
  const authJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/20-settings-auth.js'), 'utf8');

  // 1. Scoped workspace form queries /api/workspace/config instead of node-only /api/users
  assert.match(authJs, /scopedWsId\s*\?\s*\[await request\("\/api\/workspace\/config"\),\s*null\]/, 'scoped #workspace-form must load via GET /api/workspace/config');

  // 2. openUserManagement must NOT early-return after binding #workspace-membership when #workspace-form coexists
  const openBlockStart = authJs.indexOf('openUserManagement=async ()=>');
  assert.ok(openBlockStart > 0, 'must locate openUserManagement');
  const openBlock = authJs.slice(openBlockStart);
  assert.match(openBlock, /const hasWorkspaceForm = Boolean\(\$\("workspace-form"\) && \$\("workspace-edit"\)\);/, 'openUserManagement must check #workspace-form presence');
  assert.match(openBlock, /if\(!hasUserForm && !hasWorkspaceForm\)return;/, 'openUserManagement must proceed to load() when #workspace-form is present');
  assert.doesNotMatch(openBlock, /if\(membership\)\s*\{[\s\S]*?return;\s*\}/, 'openUserManagement must not return early inside if(membership)');
});

test('CASE-NERV-574: runtime config editor places #add-repo-btn inline on repo row without leaking into core tab', () => {
  const panelJava = fs.readFileSync(
    path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java'),
    'utf8'
  );
  const runtimeIdx = panelJava.indexOf('void renderRuntimeConfigEditor(');
  assert.ok(runtimeIdx > 0, 'renderRuntimeConfigEditor must exist');
  const runtimeSrc = panelJava.slice(runtimeIdx);

  assert.match(runtimeSrc, /addRepoGrid\.className\s*=\s*"form-grid settings-add-grid settings-repo-add-row";/);
  assert.match(runtimeSrc, /actionWithIcon\(addRepoGrid,[\s\S]*?\.id\s*=\s*"add-repo-btn";/, '#add-repo-btn must be mounted inline inside addRepoGrid');
  assert.doesNotMatch(runtimeSrc, /addRepoAct\s*=\s*add\(panel,\s*"div"/, '#add-repo-btn must not create a separate panel > .form-actions row');

  const formActionRows = runtimeSrc.match(/className\s*=\s*"form-actions"/g) || [];
  assert.equal(formActionRows.length, 1, 'renderRuntimeConfigEditor should have only a single .form-actions row for #save-settings-btn');

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.settings-repo-add-row\s*\{[^}]*align-items:\s*center;/s);
  assert.match(css, /\.settings-repo-add-row\s*>\s*#add-repo-btn\s*\{[^}]*justify-self:\s*end;/s);
  assert.match(css, /@media\s*\(min-width:\s*720px\)\s*\{\s*\.settings-repo-add-row\s*\{[^}]*grid-template-columns:/s);
});

test('CASE-NERV-573: version & updates panel moves to core tab, supports local self-upgrade and staged session cancel', () => {
  const settings = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  assert.match(settings, /"settings-cluster-upgrade":\s*\["core"\]/, 'settings-cluster-upgrade must be mapped to the core tab');

  const peersPanel = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsPeersPanel.java'), 'utf8');
  assert.match(peersPanel, /settings\.upgradeStandaloneMode/, 'standalone mode badge must be shown when no peers exist');
  assert.match(peersPanel, /"staged"\.equals\(uState\)/, 'staged upgrade sessions must render actionable controls');
  assert.match(peersPanel, /Host\.actClusterUpgrade\(uid,\s*"apply-local"/, 'staged session must offer apply-local self-upgrade action');
  assert.match(peersPanel, /Host\.actClusterUpgrade\(uid,\s*"cancel"/, 'staged session must offer cancel action');
  assert.match(peersPanel, /obj\(u,\s*"peer_statuses"\)/, 'session card must read canonical peer_statuses map');

  const wsJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/10-workspace-and-releases.js'), 'utf8');
  assert.match(wsJs, /rawAction === "apply-local"\s*\?\s*"apply-local"/, 'actClusterUpgrade must allow apply-local action');

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of [
    'settings.upgradeStandaloneMode',
    'settings.upgradeLocalApplied',
    'settings.upgradeLocalPending',
    'settings.upgradeLocalError',
    'settings.upgradeApplyLocalBtn',
    'settings.upgradeLocalAppliedRestarting',
    'settings.upgradeLocalAppliedDone'
  ]) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
});
