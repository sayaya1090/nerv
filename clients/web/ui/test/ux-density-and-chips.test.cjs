'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-428: progressive disclosure cards, inbox inline preview, case top CTA bar, and chip bottom spacing', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8');
  const inboxJava = fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java'), 'utf8');
  const casesJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/10-graphs-matrix-kanban.css'), 'utf8');

  // 1. Progressive Disclosure on Agents & Seats cards
  assert.match(agentsJava, /card-meta-details/, 'Agents.java should collapse low-frequency quota/diagnostic metadata');
  assert.match(seatsJava, /card-meta-details/, 'Seats.java should collapse low-frequency config metadata in list view');

  // 2. Inbox inline evidence preview
  assert.match(inboxJava, /inbox-inline-preview/, 'Inbox.java should render collapsible inline evidence preview');

  // 3. Cases detail top primary CTA bar
  assert.match(casesJava, /case-primary-cta-bar/, 'Cases.java should render #case-primary-cta-bar');

  // 4. Global chip group bottom spacing (excluding :last-child)
  assert.match(css, /md-chip-set:not\(:last-child\)/, 'CSS should apply bottom margin to md-chip-set when not last-child');
  assert.match(css, /\.rel-case-chips:not\(:last-child\)/, 'CSS should apply bottom margin to .rel-case-chips');
  assert.match(css, /\.chips:not\(:last-child\)/, 'CSS should apply bottom margin to .chips');
  assert.match(css, /\.card-meta-details/, 'CSS should style .card-meta-details');
  assert.match(css, /\.inbox-inline-preview/, 'CSS should style .inbox-inline-preview');
  assert.match(css, /\.case-primary-cta-bar/, 'CSS should style .case-primary-cta-bar');

  // 5. KO/EN i18n parity
  for (const mod of ['agents-ui', 'seats-ui', 'inbox-ui', 'cases-ui']) {
    const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.ko.json`), 'utf8'));
    const en = JSON.parse(fs.readFileSync(path.join(uiRoot, `${mod}/src/main/i18n/language.en.json`), 'utf8'));
    assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), `${mod} KO/EN i18n keys must match`);
  }
});
