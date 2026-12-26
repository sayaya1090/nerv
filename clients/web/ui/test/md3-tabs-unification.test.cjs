'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-507: companion, releases, and settings top tabs unify on standard MD3 md-tabs / md-primary-tab', () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/index.html'), 'utf8');
  const routingJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const panelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const baseCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01-shell-layout.css'), 'utf8') + '\n' + fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/01b-base-controls.css'), 'utf8');
  const deckCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css'), 'utf8');
  const releasesJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java'), 'utf8');
  const settingsJava = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');

  // 1. Companion subtabs (#companion-subtabs)
  assert.match(indexHtml, /<md-tabs\s+id="companion-subtabs"\s+class="companion-subtabs"/, '#companion-subtabs must be an <md-tabs> element');
  assert.match(routingJs, /document\.createElement\("md-primary-tab"\)/, 'drawCompanionSubtabs must create <md-primary-tab> items');
  assert.match(routingJs, /el\.setAttribute\("inline-icon",\s*""\)/, 'companion tabs must use inline-icon');
  assert.match(routingJs, /svg\.setAttribute\("slot",\s*"icon"\)/, 'companion tabs must slot SVG icons');
  assert.match(routingJs, /bar\.activeTabIndex\s*=\s*activeIdx/, 'companion tabs must sync activeTabIndex');

  // 2. Releases tabs (.rel-tabs-bar > md-tabs.rel-tabs)
  assert.match(releasesJava, /add\(wrap,\s*"md-tabs",\s*""\)/, 'Releases.renderTabBar must render <md-tabs>');
  assert.match(releasesJava, /add\(bar,\s*"md-primary-tab",\s*""\)/, 'Releases.renderTabBar must render <md-primary-tab> items');
  assert.match(releasesJava, /boardTab\.id\s*=\s*"rel-tab-board"/, 'must preserve #rel-tab-board selector');
  assert.match(releasesJava, /projTab\.id\s*=\s*"rel-tab-projects"/, 'must preserve #rel-tab-projects selector');
  assert.match(releasesJava, /Icons\.slot\(boardTab,\s*"icon",\s*Icons\.ROCKET_SOLID\)/, 'board tab must use slot="icon"');
  assert.match(releasesJava, /Icons\.slot\(projTab,\s*"icon",\s*Icons\.FOLDER_OPEN\)/, 'projects tab must use slot="icon"');
  assert.match(releasesJava, /set\("activeTabIndex"/, 'Releases tabs must sync activeTabIndex');

  // 3. Settings category tabs (#settings-category-tabs)
  assert.match(settingsJava, /add\(root\(\),\s*"md-tabs",\s*""\)/, 'Settings.renderCategoryTabs must render <md-tabs>');
  assert.match(settingsJava, /add\(nav,\s*"md-primary-tab",\s*""\)/, 'Settings.renderCategoryTabs must render <md-primary-tab> items');
  assert.match(settingsJava, /tabEl\.id\s*=\s*"settings-tab-"\s*\+\s*tabId/, 'must preserve #settings-tab-* IDs');
  assert.match(settingsJava, /Icons\.slot\(tabEl,\s*"icon",\s*icons\[i\]\)/, 'settings tabs must use slot="icon"');
  assert.match(settingsJava, /tabsEl\.querySelectorAll\("md-primary-tab\[data-tab\]"\)/, 'applySettingsTabVisibility must sync md-primary-tab elements');
  assert.doesNotMatch(settingsJava, /md-chip-set/, 'Settings category tabs must no longer use md-chip-set');

  // 4. Shared MD3 tab tokens & removal of conflicting custom indicator
  assert.match(
    deckCss,
    /\.case-detail-tabs,\s*\.companion-subtabs,\s*\.rel-tabs,\s*\.settings-category-tabs\s*\{/,
    'all 4 console tab bars must share unified MD3 tab token rules'
  );
  assert.doesNotMatch(panelJs, /syncSlidingTabIndicators/, 'custom syncSlidingTabIndicators must be removed');
  assert.doesNotMatch(routingJs, /syncSlidingTabIndicators/, 'routing must not call removed syncSlidingTabIndicators');
  assert.doesNotMatch(baseCss, /\.nerv-tab-indicator/, 'custom .nerv-tab-indicator CSS must be removed');
});
