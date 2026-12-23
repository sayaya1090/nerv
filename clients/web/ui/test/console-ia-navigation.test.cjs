'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-427: rail compresses to 6 destinations, /companions integrates runtime/cost sub-tabs, and node admin + scope badge are separated', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-routing-api.js'), 'utf8');
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/00-base-and-shell.css'), 'utf8');

  // 1. Companion sub-tabs container and rail compression
  assert.match(indexHtml, /id="companion-subtabs"/, 'index.html should declare #companion-subtabs');
  assert.match(routingJs, /menus\.filter\(m => m\.id !== "agents" && m\.id !== "cost"\)/, 'rail should compress out agents and cost into companion sub-tabs');
  assert.match(routingJs, /railActiveId = \(currentId === "agents" \|\| currentId === "cost"\) \? "seats" : currentId/, 'companions rail item should stay active for /agents and /cost');
  assert.match(routingJs, /drawCompanionSubtabs/, 'drawMenu should render companion sub-tabs');

  // 2. Node global management button & scope context badge
  assert.match(indexHtml, /id="open-node-admin"/, 'index.html #railFoot should declare dedicated #open-node-admin entry');
  assert.match(indexHtml, /id="scope-context-badge"/, 'index.html toolbar should declare #scope-context-badge');
  assert.match(routingJs, /syncScopeContextBadge/, '00-core-routing-api.js should update #scope-context-badge');
  assert.match(bootJs, /\$\("open-node-admin"\)/, '50-agent-dock-ui-and-boot.js should wire #open-node-admin click handler');

  // 3. CSS styles exist
  assert.match(baseCss, /\.companion-subtabs/, '00-base-and-shell.css should style .companion-subtabs');
  assert.match(baseCss, /\.scope-context-badge\[data-scope="node"\]/, '00-base-and-shell.css should style node scope badge distinctly');

  // 4. KO/EN i18n symmetry
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of [
    'menu.nodeAdmin', 'menu.nodeAdmin.short',
    'shell.scope.node', 'shell.scope.workspace',
    'shell.companionTabs.aria', 'shell.companionTabs.seats', 'shell.companionTabs.agents', 'shell.companionTabs.cost'
  ]) {
    assert.ok(ko[key], `KO i18n missing ${key}`);
    assert.ok(en[key], `EN i18n missing ${key}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'shell-ui KO/EN i18n keys must match');

  // 5. demo-smoke.cjs must navigate to /agents and /cost via #companion-subtabs, never #railNav
  const demoSmoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.doesNotMatch(demoSmoke, /#railNav\s+\.dest\[href=[^\]]*\/(agents|cost)/, 'demo-smoke.cjs must not click removed /agents or /cost rail links');
  assert.doesNotMatch(demoSmoke, /for\s*\(const\s+slug\s+of\s*\[[^\]]*['"]\/(agents|cost)['"]/, 'demo-smoke.cjs rail loop must not include /agents or /cost');
  assert.match(demoSmoke, /#companion-subtabs\s+\[data-companion-tab=/, 'demo-smoke.cjs should navigate runtime/cost via #companion-subtabs');
});

test('CASE-NERV-450: node admin context hides duplicate #open-settings while workspace context distinguishes workspace settings from node admin', () => {
  const vm = require('node:vm');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-routing-api.js'), 'utf8');
  const m = routingJs.match(/function computeSettingsRailState\([^)]*\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'computeSettingsRailState must be defined in 00-core-routing-api.js');

  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}; __fn = computeSettingsRailState;`, ctx);
  const fn = (...a) => ({...ctx.__fn(...a)});

  // 1. Node-global admin context: hide duplicate #open-settings, highlight #open-node-admin on /settings
  assert.deepEqual(fn(true, '', 'settings'), {
    showNodeAdmin: true,
    showSettings: false,
    nodeAdminActive: true,
    settingsActive: false,
    settingsScope: 'node'
  });
  assert.deepEqual(fn(true, '', 'cases'), {
    showNodeAdmin: true,
    showSettings: false,
    nodeAdminActive: false,
    settingsActive: false,
    settingsScope: 'node'
  });

  // 2. Workspace context (node admin): both buttons shown, #open-settings labeled workspace & active on /settings, #open-node-admin inactive
  assert.deepEqual(fn(true, 'nerv', 'settings'), {
    showNodeAdmin: true,
    showSettings: true,
    nodeAdminActive: false,
    settingsActive: true,
    settingsScope: 'workspace'
  });

  // 3. Non-admin user: #open-node-admin hidden, #open-settings shown and active on /settings
  assert.deepEqual(fn(false, '', 'settings'), {
    showNodeAdmin: false,
    showSettings: true,
    nodeAdminActive: false,
    settingsActive: true,
    settingsScope: 'node'
  });

  // 4. Workspace settings i18n keys exist symmetrically
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const key of ['menu.workspaceSettings', 'menu.workspaceSettings.short']) {
    assert.ok(ko[key], `KO i18n missing ${key}`);
    assert.ok(en[key], `EN i18n missing ${key}`);
  }
  assert.match(routingJs, /menu\.workspaceSettings\.short/, 'syncScopeContextBadge should apply workspace settings label');
});
