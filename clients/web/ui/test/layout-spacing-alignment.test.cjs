'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");

const uiRoot = path.resolve(__dirname, '..');
const cssDir = path.join(uiRoot, 'shell-ui/src/main/webapp/css');

function readCss(name) {
  return fs.readFileSync(path.join(cssDir, name), 'utf8');
}

test('CASE-NERV-532: shared layout inset/padding tokens are defined and applied across cards and footers', () => {
  const baseCss = readCss('01-shell-layout.css') + '\n' + readCss('01b-base-controls.css');
  const projectsCss = readCss('32-cases-detail-and-projects.css');
  const wpCss = readCss('50-workspace-projects.css');
  const consoleCss = readAllConsoleCss(path.resolve(__dirname, ".."));

  assert.match(baseCss, /--nerv-card-pad:\s*20px;/, '.desk should define --nerv-card-pad: 20px');
  assert.match(baseCss, /--nerv-inset-pad:\s*14px 16px;/, '.desk should define --nerv-inset-pad');
  assert.match(baseCss, /--nerv-footer-gap:\s*14px;/, '.desk should define --nerv-footer-gap');

  assert.match(baseCss, /md-outlined-card\s*\{[^}]*padding:\s*var\(--nerv-card-pad,\s*20px\);/s);
  assert.match(projectsCss, /\.proj-card\s*\{[^}]*padding:\s*var\(--nerv-card-pad,\s*20px\);/s);
  assert.match(projectsCss, /\.proj-card-actions\s*\{[^}]*padding-top:\s*var\(--nerv-footer-gap,\s*14px\);/s);
  assert.match(wpCss, /\.wp-form-actions\s*\{[^}]*padding-top:\s*var\(--nerv-footer-gap,\s*14px\);/s);
  assert.ok(consoleCss.includes('--nerv-inset-pad: 14px 16px;'), 'assembled console.css must include --nerv-inset-pad');
  assert.ok(consoleCss.includes('--nerv-footer-gap: 14px;'), 'assembled console.css must include --nerv-footer-gap');
});

test('CASE-NERV-532: card footers and form/panel action bars default to right alignment (justify-content: flex-end)', () => {
  const baseCss = readCss('01-shell-layout.css') + '\n' + readCss('01b-base-controls.css');
  const chipsCss = readCss('15-chips-markdown-overlays.css');
  const settingsCss = readCss('20-settings-core.css');
  const routinesCss = readCss('25-settings-peers-and-routines.css');
  const projectsCss = readCss('32-cases-detail-and-projects.css');
  const wpCss = readCss('50-workspace-projects.css');
  const setupCss = readCss('55-setup-provisioning.css');

  assert.match(baseCss, /md-outlined-card footer\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(baseCss, /footer\.seat-card-footer\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(chipsCss, /\.case-cta-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(chipsCss, /\.rel-secondary-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(settingsCss, /\.archived-case-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(routinesCss, /\.upgrade-actions-row,\s*\.upgrade-session-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(routinesCss, /\.org-impact-panel \.org-impact-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(projectsCss, /\.proj-card-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(wpCss, /\.wp-form-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(setupCss, /\.provision-dyn-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
  assert.match(setupCss, /\.provision-footer-actions\s*\{[^}]*justify-content:\s*flex-end;/s);
});

test('CASE-NERV-532: main card grid, form grid, release pipeline columns, and hub wiki widths are expanded', () => {
  const baseCss = readCss('01-shell-layout.css') + '\n' + readCss('01b-base-controls.css');
  const kanbanCss = readCss('12-kanban-and-cards.css') + '\n' + readCss('28-hub-wiki.css');
  const settingsCss = readCss('20-settings-core.css');
  const releasesCss = readCss('30-releases.css');

  assert.match(baseCss, /#nerv-view\s*\{[^}]*minmax\(min\(100%,\s*440px\),\s*1fr\)/s, '#nerv-view card min width should be expanded to 440px');
  assert.match(baseCss, /\.form-grid\s*\{[^}]*minmax\(min\(100%,\s*340px\),\s*1fr\)/s, '.form-grid field min width should be expanded to 340px');
  assert.match(releasesCss, /\.rel-pipe-col\s*\{[^}]*max-width:\s*640px;/s, '.rel-pipe-col max-width should expand to 640px');
  assert.match(releasesCss, /\.rel-pipe-plan-col\s*\{[^}]*max-width:\s*640px;/s, '.rel-pipe-plan-col max-width should expand to 640px');

  for (const sel of ['.hub-wiki-doc-header', '.hub-wiki-byline', '.hub-wiki-lineage-bar', '.hub-wiki-body', '.hub-wiki-declass']) {
    const escaped = sel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    assert.match(kanbanCss, new RegExp(`${escaped}\\s*\\{[^}]*max-width:\\s*1080px;`, 's'), `${sel} max-width should expand to 1080px`);
  }
});

test('CASE-NERV-567 / CASE-NERV-647 / CASE-NERV-1454: .scheduler-grid lives in core console.css, stretches cards to equal height, and pins footer buttons', () => {
  // CASE-NERV-1454: .scheduler-grid moved from lazy 20-settings-core.css to core 25-settings-peers-and-routines.css
  const corePartCss = readCss('25-settings-peers-and-routines.css');
  const mobileCss = readCss('22-mobile-deck-responsive.css');
  const coreBundleCss = fs.readFileSync(path.resolve(__dirname, '../shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(corePartCss, /\.scheduler-grid\s*\{[^}]*align-items:\s*stretch;/s, '.scheduler-grid must stretch cards to equal row height');
  assert.match(
    corePartCss,
    /\.scheduler-grid > \[data-panel-key\],\s*\.scheduler-grid md-outlined-card,\s*\.scheduler-grid md-filled-card,\s*\.scheduler-grid \.subcard\s*\{[^}]*display:\s*flex;[^}]*flex-direction:\s*column;[^}]*height:\s*100%;/s,
    'scheduler outlined/filled/subcard cards must use full-height flex column layout'
  );
  assert.match(
    corePartCss,
    /\.scheduler-grid md-outlined-card > footer,\s*\.scheduler-grid md-filled-card > footer,\s*\.scheduler-grid \.subcard > footer\s*\{[^}]*margin-top:\s*auto;[^}]*justify-content:\s*flex-end;/s,
    'scheduler card footer must pin action buttons to bottom right for outlined, filled, and subcard elements'
  );
  assert.doesNotMatch(
    mobileCss,
    /\.scheduler-panel\s+\.subcard\s*>\s*footer/,
    'duplicate .scheduler-panel .subcard > footer rule should be consolidated into core CSS'
  );
  assert.ok(coreBundleCss.includes('.scheduler-grid .subcard > footer'), 'core console.css must include scheduler subcard footer alignment');
});
