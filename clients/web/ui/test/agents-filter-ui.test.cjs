'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-396: /agents renders status filter chips (all/running/error/idle), search field, result count, and empty state', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  assert.match(agentsJava, /bar\.id = "agents-filter-bar";/, '#agents-filter-bar must be rendered');
  assert.match(agentsJava, /chipsWrap\.id = "agents-status-chips";/, '#agents-status-chips must be rendered');
  assert.match(agentsJava, /searchField\.id = "agents-search-input";/, '#agents-search-input must be rendered');
  assert.match(agentsJava, /countEl\.id = "agents-filter-count";/, '#agents-filter-count must be rendered');
  for (const st of ['all', 'running', 'error', 'idle']) {
    assert.match(agentsJava, new RegExp(`"${st}",\\s*Labels\\.t\\(`), `status filter chip ${st} must exist`);
  }
  assert.match(agentsJava, /agents\.filterEmpty/, 'empty filter state must be rendered');

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.agents-filter-bar\s*\{/);
  assert.match(css, /\.agents-filter-chips\s*\{/);
  assert.match(css, /\.agents-filter-search\s*\{/);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['agents.filterAll', 'agents.filterRunning', 'agents.filterError', 'agents.filterIdle', 'agents.searchPlaceholder', 'agents.filterCount', 'agents.filterEmpty']) {
    assert.ok(ko[k] && en[k], `missing symmetric agents i18n key ${k}`);
  }
});

test('CASE-NERV-973: /agents keeps #agents-filter-bar and #agents-search-input mounted across result count changes and preserves focus', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const rxBindingsJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java'), 'utf8');
  assert.match(agentsJava, /panel\("agentFilters",\s*this::renderFilterBar,\s*"v1"\)/, 'agentFilters panel must use a stable key so result-count updates do not recreate #agents-search-input');
  assert.doesNotMatch(agentsJava, /panel\("agentFilters",[^;]*shownAgents/, 'shownAgents must not be in agentFilters cache key');
  assert.match(agentsJava, /updateFilterBar\(filterBar,\s*shownAgents,\s*totalAgents\)/);
  assert.match(agentsJava, /!RxBindings\.isFocused\(searchField\)/, 'must not overwrite focused search input');
  assert.match(rxBindingsJava, /Observable\.fromEvent\(el,\s*"compositionend"\)/, 'debouncedInput must handle IME compositionend');
});
