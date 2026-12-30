'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-427 / CASE-NERV-464: rail compresses to 6 destinations, /companions integrates runtime/cost sub-tabs, and shell chrome is slimmed', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');

  // 1. Companion sub-tabs container and rail compression (declarative via NervExtensionRegistry in CASE-NERV-1276)
  const registryJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/01b-ui-extension-registry.js'), 'utf8');
  assert.match(indexHtml, /id="companion-subtabs"/, 'index.html should declare #companion-subtabs');
  assert.match(routingJs, /NervExtensionRegistry\.isRailVisible\(m\.id\)/, 'rail should filter hidden sub-tab destinations via NervExtensionRegistry.isRailVisible');
  assert.match(routingJs, /railActiveId = typeof NervExtensionRegistry !== "undefined"[\s\S]*?NervExtensionRegistry\.resolveRailParent\(currentId\)/, 'companions rail item should stay active for sub-tab routes via NervExtensionRegistry.resolveRailParent');
  assert.match(registryJs, /id:\s*"agents"[\s\S]*?railParent:\s*"seats",\s*showInRail:\s*false/, 'agents plugin must declare railParent seats and showInRail false');
  assert.match(registryJs, /id:\s*"cost"[\s\S]*?railParent:\s*"seats",\s*showInRail:\s*false/, 'cost plugin must declare railParent seats and showInRail false');
  assert.match(routingJs, /drawCompanionSubtabs/, 'drawMenu should render companion sub-tabs');

  // 2. CASE-NERV-464: redundant shell chrome removed (#scope-context-badge, #open-node-admin, #section-code) & #stream hidden when live
  assert.doesNotMatch(indexHtml, /id="scope-context-badge"/, 'index.html must remove redundant #scope-context-badge');
  assert.doesNotMatch(indexHtml, /id="open-node-admin"/, 'index.html #railFoot must unify on #open-settings without #open-node-admin');
  assert.doesNotMatch(indexHtml, /id="section-code"/, 'index.html .page-heading must remove redundant #section-code eyebrow');
  assert.doesNotMatch(bootJs, /\$\("open-node-admin"\)/, '50-agent-dock-ui-and-boot.js must not bind removed #open-node-admin');
  assert.match(routingJs, /el\.hidden = Boolean\(connected\);/, 'streamState should hide #stream when connected');
  assert.match(baseCss, /\.wire\.live,\s*\.wire\[hidden\]\s*\{\s*display:\s*none;\s*\}/, '01-base-and-shell.css should hide .wire when live or hidden');
  assert.doesNotMatch(baseCss, /\.scope-context-badge/, '01-base-and-shell.css must remove .scope-context-badge styles');

  // 3. CSS styles exist
  assert.match(baseCss, /\.companion-subtabs/, '01-base-and-shell.css should style .companion-subtabs');

  // 4. KO/EN i18n symmetry
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of [
    'shell.companionTabs.aria', 'shell.companionTabs.seats', 'shell.companionTabs.agents', 'shell.companionTabs.cost'
  ]) {
    assert.ok(ko[key], `KO i18n missing ${key}`);
    assert.ok(en[key], `EN i18n missing ${key}`);
  }

  // 5. demo-smoke.cjs must navigate to /agents and /cost via #companion-subtabs, never #railNav
  const demoSmoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.doesNotMatch(demoSmoke, /#railNav\s+\.dest\[href=[^\]]*\/(agents|cost)/, 'demo-smoke.cjs must not click removed /agents or /cost rail links');
  assert.doesNotMatch(demoSmoke, /for\s*\(const\s+slug\s+of\s*\[[^\]]*['"]\/(agents|cost)['"]/, 'demo-smoke.cjs rail loop must not include /agents or /cost');
  assert.match(demoSmoke, /#companion-subtabs\s+\[data-companion-tab=/, 'demo-smoke.cjs should navigate runtime/cost via #companion-subtabs');
});

test('CASE-NERV-464: unified #open-settings rail state stays visible across node and workspace contexts with scoped label', () => {
  const vm = require('node:vm');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const m = routingJs.match(/function computeSettingsRailState\([^)]*\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'computeSettingsRailState must be defined in 05-core-routing-nav.js');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}; __fn = computeSettingsRailState;`, ctx);
  const fn = (...a) => ({...ctx.__fn(...a)});

  // 1. Node-global context: single #open-settings entry active on /settings
  assert.deepEqual(fn(true, '', 'settings'), {
    showSettings: true,
    settingsActive: true,
    settingsScope: 'node'
  });
  assert.deepEqual(fn(true, '', 'cases'), {
    showSettings: true,
    settingsActive: false,
    settingsScope: 'node'
  });

  // 2. Workspace context: #open-settings labeled workspace & active on /settings
  assert.deepEqual(fn(true, 'nerv', 'settings'), {
    showSettings: true,
    settingsActive: true,
    settingsScope: 'workspace'
  });

  // 3. Non-admin user: #open-settings shown and active on /settings
  assert.deepEqual(fn(false, '', 'settings'), {
    showSettings: true,
    settingsActive: true,
    settingsScope: 'node'
  });

  // 4. Workspace settings i18n keys exist symmetrically; collapsed rail label stays concise ('설정' / 'Settings')
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of ['menu.settings.short', 'menu.settings', 'menu.workspaceSettings']) {
    assert.ok(ko[key], `KO i18n missing ${key}`);
    assert.ok(en[key], `EN i18n missing ${key}`);
  }
  assert.equal(ko['menu.settings.short'], '설정');
  assert.equal(en['menu.settings.short'], 'Settings');
  assert.match(routingJs, /const shortLabel = t\("menu\.settings\.short", "설정"\);/, 'CASE-NERV-501: collapsed #open-settings label must stay concise to avoid line wrapping');
  assert.doesNotMatch(routingJs, /menu\.workspaceSettings\.short/, 'CASE-NERV-501: collapsed #open-settings label must not use long workspaceSettings.short');
  assert.match(routingJs, /menu\.workspaceSettings/, 'syncScopeContextBadge should keep scoped fullLabel in title/aria-label/supporting-text');
  assert.match(routingJs, /settingsEl\.setAttribute\("aria-label", fullLabel\);/, 'syncScopeContextBadge should expose fullLabel via aria-label');
});
