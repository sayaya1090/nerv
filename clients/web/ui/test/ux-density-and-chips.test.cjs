'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-428: progressive disclosure cards (agents/seats/cases/releases), inbox inline preview, top CTA bars, and chip bottom spacing', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const seatsJava = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  const inboxJava = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  const casesJava = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
  const releasesJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css'), 'utf8');

  // 1. Progressive Disclosure on Agents, Seats, Cases, and Releases cards
  assert.match(agentsJava, /card-meta-details/, 'Agents.java should collapse low-frequency quota/diagnostic metadata');
  assert.match(seatsJava, /card-meta-details/, 'Seats.java should collapse low-frequency config metadata in list view');
  assert.match(casesJava, /card-meta-details/, 'Cases.java should collapse low-frequency metrics on Kanban cards');
  assert.match(releasesJava, /card-meta-details/, 'Releases.java should collapse low-frequency deployment metadata');

  // 2. Inbox inline evidence preview
  assert.match(inboxJava, /inbox-inline-preview/, 'Inbox.java should render collapsible inline evidence preview');

  // 3. Cases & Releases detail top primary CTA bars
  assert.match(casesJava, /case-primary-cta-bar/, 'Cases.java should render #case-primary-cta-bar');
  assert.match(releasesJava, /release-primary-cta-bar/, 'Releases.java should render #release-primary-cta-bar');

  // 4. Global chip group top & bottom spacing (excluding :first-child / :last-child, with inline flex bar reset)
  assert.match(css, /md-chip-set:not\(:first-child\)/, 'CSS should apply top margin to md-chip-set when not first-child');
  assert.match(css, /\.rel-case-chips:not\(:first-child\)/, 'CSS should apply top margin to .rel-case-chips');
  assert.match(css, /\.cost-filter-chips:not\(:first-child\)/, 'CSS should apply top margin to .cost-filter-chips');
  assert.match(css, /\.settings-category-tabs:not\(:first-child\)/, 'CSS should apply top margin to .settings-category-tabs');
  assert.match(css, /margin-top:\s*8px;/, 'CSS should define consistent 8px top margin for chip groups');
  assert.match(css, /\.agents-filter-bar\s*>\s*\.agents-filter-chips[\s\S]*?margin-top:\s*0;/, 'inline flex filter bars should reset chip vertical margins');
  assert.match(css, /md-chip-set:not\(:last-child\)/, 'CSS should apply bottom margin to md-chip-set when not last-child');
  assert.match(css, /\.rel-case-chips:not\(:last-child\)/, 'CSS should apply bottom margin to .rel-case-chips');
  assert.match(css, /\.chips:not\(:last-child\)/, 'CSS should apply bottom margin to .chips');
  assert.match(css, /\.card-meta-details/, 'CSS should style .card-meta-details');
  assert.match(css, /\.inbox-inline-preview/, 'CSS should style .inbox-inline-preview');
  assert.match(css, /\.case-primary-cta-bar/, 'CSS should style .case-primary-cta-bar');
  assert.match(css, /\.release-primary-cta-bar/, 'CSS should style .release-primary-cta-bar');

  // 5. KO/EN i18n parity across all touched modules
  for (const mod of ['agents-ui', 'seats-ui', 'inbox-ui', 'cases-ui', 'releases-ui']) {
    const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.ko.json`), 'utf8'));
    const en = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.en.json`), 'utf8'));
    assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), `${mod} KO/EN i18n keys must match`);
  }
});
