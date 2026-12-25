'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-558 / CASE-NERV-581: Agents.java renders companion x status swimlane matrix with per-cell compact card decks and demo-mock wiring', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  const demoMock = fs.readFileSync(path.join(uiRoot, 'demo/demo-mock.js'), 'utf8');

  assert.match(agentsJava, /values\(payload,\s*"companion_workloads"\)/, 'Agents.java must read companion_workloads from payload');
  assert.match(agentsJava, /sec\.id\s*=\s*"companion-workloads-panel"/, 'Agents.java must render #companion-workloads-panel');
  assert.match(agentsJava, /scroll\.id\s*=\s*"companion-workloads-grid"/, 'Agents.java must render #companion-workloads-grid');
  assert.match(agentsJava, /workload-matrix-table/, 'Agents.java must render companion x status swimlane matrix table');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*"queued"/, 'matrix must include queued column');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*"running"/, 'matrix must include running column');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*"done"/, 'matrix must include done column');
  assert.match(agentsJava, /squad-row-head workload-row-head/, 'each companion must render as a matrix row header');
  assert.match(agentsJava, /final String deckKey = seatId \+ ":" \+ colKey;/, 'each matrix cell must support independent card deck expansion');
  assert.match(agentsJava, /workload-kcard/, 'work items must render as compact task cards');
  assert.match(agentsJava, /workload-deck-trigger/, 'cells with >= 2 items must render collapsible card deck trigger');
  assert.match(agentsJava, /workload-deck-layer layer-2/, 'card deck must render stacked back layers');
  assert.match(agentsJava, /aria-expanded/, 'card deck toggle must expose aria-expanded');
  assert.match(agentsJava, /data-workload-range/, 'Agents.java must render 24h/7d range switcher');
  assert.match(agentsJava, /workload-bar-cases/, 'Agents.java must render case activity bar segment');
  assert.match(agentsJava, /workload-bar-routines/, 'Agents.java must render routine activity bar segment');
  assert.match(agentsJava, /Host\.go\("\/cases\/"/, 'workload case card must navigate to case detail');

  for (const key of [
    'agents.workloadTitle',
    'agents.workloadSubtitle',
    'agents.workloadMatrixCorner',
    'agents.workloadColQueued',
    'agents.workloadColRunning',
    'agents.workloadColDone',
    'agents.workloadRange24h',
    'agents.workloadRange7d',
    'agents.workloadStatusRunning',
    'agents.workloadStatusScheduled',
    'agents.workloadStatusIdle',
    'agents.workloadDeckMoreItems',
    'agents.workloadDeckExpand',
    'agents.workloadDeckCollapse',
    'agents.workloadOutcomeDone',
    'agents.workloadOutcomeError',
    'agents.workloadOutcomeQueued',
    'agents.workloadMetricsSummary',
  ]) {
    assert.ok(agentsKo[key], `missing ko i18n key: ${key}`);
    assert.ok(agentsEn[key], `missing en i18n key: ${key}`);
  }
  assert.deepEqual(Object.keys(agentsKo).sort(), Object.keys(agentsEn).sort());

  assert.match(css, /\.workload-matrix-table\s*\{/, 'CSS must define .workload-matrix-table');
  assert.match(css, /\.workload-deck-layer\.layer-2\s*\{/, 'card deck CSS must style stacked back layers');
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)/, 'card deck animations must respect prefers-reduced-motion');
  assert.ok(consoleCss.includes('.workload-matrix-table'), 'assembled console.css must include swimlane matrix styles');
  assert.match(demoMock, /companion_workloads:\s*companionWorkloadsFor\(z\)/, 'demo-mock.js /api/agents must return companion_workloads');
  assert.match(demoMock, /active_routines:\s*seatRts\.length/, 'demo-mock.js squadMatrixFor must include active_routines');

  const demoSmoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.match(demoSmoke, /#companion-workloads-panel table\.workload-matrix-table/, 'demo-smoke.cjs must explicitly assert companion workloads swimlane matrix on /agents');
  assert.match(demoSmoke, /\.squad-matrix:not\(#companion-workloads-panel\)'\)\.count\(\),\s*0/, 'demo-smoke.cjs must assert redundant SquadMatrix is omitted on /agents');
  assert.doesNotMatch(agentsJava, /SquadMatrix\.render\(/, 'Agents.java must not render redundant SquadMatrix alongside #companion-workloads-panel');
  const casesJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java'), 'utf8');
  assert.match(casesJava, /SquadMatrix\.render\(/, 'Cases.java must keep SquadMatrix on /cases');
});

test('CASE-NERV-558: SquadMatrix.java surfaces active/running autonomous routine badges linked to /agents', () => {
  const matrixJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/SquadMatrix.java'), 'utf8');
  const compKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/i18n/language.ko.json'), 'utf8'));
  const compEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/i18n/language.en.json'), 'utf8'));
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(matrixJava, /\(int\)\s*num\(tm,\s*"active_routines"\)/, 'SquadMatrix must cast num() to int for active_routines');
  assert.match(matrixJava, /\(int\)\s*num\(tm,\s*"running_routines"\)/, 'SquadMatrix must cast num() to int for running_routines');
  assert.match(matrixJava, /rtBadge\.className\s*=\s*"team-routine-badge"/, 'SquadMatrix must render .team-routine-badge');
  assert.match(matrixJava, /Host\.go\("\/agents"\)/, 'clicking .team-routine-badge must navigate to /agents');

  for (const key of ['matrix.routineActive', 'matrix.routineRunning', 'matrix.routineBusy', 'matrix.routineNextHint']) {
    assert.ok(compKo[key], `missing ko i18n key: ${key}`);
    assert.ok(compEn[key], `missing en i18n key: ${key}`);
  }
  assert.ok(consoleCss.includes('.team-routine-badge'), 'assembled console.css must include .team-routine-badge');
});

test('CASE-NERV-603: card deck deal/restack and empty<->card fade transitions with prefers-reduced-motion guard', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(agentsJava, /animatingExpandDecks/, 'Agents.java must track newly expanded decks for one-shot deal-out animation');
  assert.match(agentsJava, /is-collapsing/, 'Agents.java must apply .is-collapsing before collapsing deck');
  assert.match(agentsJava, /--deck-index/, 'Agents.java must set --deck-index CSS variable for staggered fan-out');
  assert.match(agentsJava, /is-card-entering/, 'Agents.java must apply .is-card-entering when empty cell transitions to card');
  assert.match(agentsJava, /is-empty-entering/, 'Agents.java must apply .is-empty-entering when card transitions to empty cell');
  assert.match(agentsJava, /lastCellSignatures/, 'Agents.java must track per-cell signatures to avoid refresh blink');

  assert.match(css, /@keyframes workloadDeckDealIn/, 'CSS must define workloadDeckDealIn keyframe');
  assert.match(css, /@keyframes workloadDeckRestackOut/, 'CSS must define workloadDeckRestackOut keyframe');
  assert.match(css, /@keyframes workloadCardFadeIn/, 'CSS must define workloadCardFadeIn keyframe');
  assert.match(css, /@keyframes workloadEmptyFadeIn/, 'CSS must define workloadEmptyFadeIn keyframe');
  assert.match(css, /animation:\s*none !important;/, 'prefers-reduced-motion must disable deck/card animations');
  assert.ok(consoleCss.includes('workloadDeckDealIn'), 'assembled console.css must include workloadDeckDealIn');
  assert.ok(consoleCss.includes('workloadCardFadeIn'), 'assembled console.css must include workloadCardFadeIn');
});

test('CASE-NERV-605: Agents.java uses payload companion_workloads cache key + server totals and WS filter covers scheduler/routine events', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const apiCacheJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');
  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');

  assert.match(agentsJava, /payload\.get\("companion_workloads"\),\s*workloadRange/, 'Agents.java must pass raw payload.get("companion_workloads") to panel() for accurate live diffing');
  assert.match(agentsJava, /num\(wl,\s*"upcoming_total"\)/, 'Agents.java must read upcoming_total for deck and header counts');
  assert.match(agentsJava, /num\(wl,\s*"recent_total"\)/, 'Agents.java must read recent_total for deck and header counts');
  assert.match(apiCacheJs, /agents:\s*\/\^\(delegate\|seat\|cell\|gate\|hill\|case\|scheduler\|routine\|issue\|release\)\\\.\|\^stream\\\.output\$\//, 'relevantTo.agents must include scheduler/routine/issue/release events');
  assert.match(consoleJs, /agents:\s*\/\^\(delegate\|seat\|cell\|gate\|hill\|case\|scheduler\|routine\|issue\|release\)\\\.\|\^stream\\\.output\$\//, 'assembled console.js must include updated relevantTo.agents');
});

test('CASE-NERV-620: uniform workload card sizing, cell leave/deck-top-in animations, and in-place deck toggle without table blink', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(agentsJava, /populateWorkloadMatrixCell\(td, seatId, colKey, cellItems, totalCount, true\)/, 'deck expand/collapse must update cell in-place without rebuilding whole table');
  assert.doesNotMatch(agentsJava, /payload\.get\("companion_workloads"\),\s*workloadRange,\s*expandedWorkloadDecks/, 'panel("workloads") must not depend on expandedWorkloadDecks so deck toggles never blink the whole table');
  assert.match(agentsJava, /is-card-leaving/, 'leaving card must apply .is-card-leaving fade-out');
  assert.match(agentsJava, /is-deck-top-entering/, 'newly promoted deck top card must apply .is-deck-top-entering fade-in');

  assert.match(css, /\.workload-kcard\s*\{[^}]*min-height:\s*98px;/s, '.workload-kcard must enforce uniform min-height');
  assert.match(css, /@keyframes workloadCardFadeOut/, 'CSS must define workloadCardFadeOut keyframe');
  assert.match(css, /@keyframes workloadDeckTopDropIn/, 'CSS must define workloadDeckTopDropIn keyframe');
  assert.ok(consoleCss.includes('workloadCardFadeOut'), 'assembled console.css must include workloadCardFadeOut');
  assert.ok(consoleCss.includes('workloadDeckTopDropIn'), 'assembled console.css must include workloadDeckTopDropIn');
});

test('CASE-NERV-641: deck cards remove leading kind-tag gap, apply semantic status/kind colors, and polish 3D deck & expanded tray', () => {
  const agentsJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/25-settings-peers-and-routines.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  assert.match(agentsJava, /deck\.setAttribute\("data-deck-tone",\s*topMode\)/, 'deck must expose data-deck-tone for semantic layer tinting');
  assert.match(agentsJava, /kindBadge\.setAttribute\("data-work-kind"/, 'kind badge must expose data-work-kind for semantic case/routine tinting');
  assert.match(css, /\.workload-kind-tag\[data-work-kind="case"\]/, 'case kind tag must have semantic tint chip styling');
  assert.match(css, /\.workload-kind-tag\[data-work-kind="routine"\]/, 'routine kind tag must have semantic tint chip styling');
  assert.match(css, /\.workload-kcard\.is-queued\s*\{/, 'queued cards must have semantic amber accent');
  assert.match(css, /\.workload-kcard\.is-done\s*\{/, 'done cards must have semantic emerald accent');
  assert.match(css, /\.workload-kcard-state\[data-tone="active"\]::before/, 'running state pill must render live pulse dot');
  assert.match(css, /\.workload-deck\.is-expanded\s*\{/, 'expanded deck must style container tray');
  assert.match(css, /@keyframes workloadLiveDotPulse/, 'CSS must define workloadLiveDotPulse keyframe');
  assert.ok(consoleCss.includes('workloadLiveDotPulse'), 'assembled console.css must include workloadLiveDotPulse');
});

test('CASE-NERV-732: /agents companion workloads swimboard stays visible on mobile (<=760px) with min-width scroll and sticky first column', () => {
  const kanbanCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/12-kanban-and-cards.css'), 'utf8');
  const mobileCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  // Neither 12-kanban-and-cards.css nor 22-mobile-deck-responsive.css may blindly hide .squad-matrix .matrix-scroll
  assert.doesNotMatch(kanbanCss, /\.squad-matrix\s+\.matrix-scroll\s*\{\s*display:\s*none;/, '12-kanban-and-cards.css must exclude .workload-matrix from mobile .matrix-scroll hide rule');
  assert.doesNotMatch(mobileCss, /\.squad-matrix\s+\.matrix-scroll\s*\{\s*display:\s*none;/, '22-mobile-deck-responsive.css must exclude .workload-matrix from mobile .matrix-scroll hide rule');
  assert.match(kanbanCss, /\.squad-matrix:not\(\.workload-matrix\)\s+\.matrix-scroll\s*\{\s*display:\s*none;/, '12-kanban-and-cards.css must scope mobile hide rule to :not(.workload-matrix)');
  assert.match(mobileCss, /\.squad-matrix:not\(\.workload-matrix\)\s+\.matrix-scroll\s*\{\s*display:\s*none;/, '22-mobile-deck-responsive.css must scope mobile hide rule to :not(.workload-matrix)');

  // Mobile workload matrix keeps horizontal scroll, readable min-width, narrow corner, and sticky first column
  assert.match(mobileCss, /\.workload-matrix\s+\.workload-matrix-scroll\s*\{[^}]*display:\s*block;[^}]*overflow-x:\s*auto;/s, 'mobile CSS must force .workload-matrix-scroll display:block with overflow-x:auto');
  assert.match(mobileCss, /table\.workload-matrix-table\s*\{[^}]*min-width:\s*760px;/s, 'mobile CSS must set readable min-width on table.workload-matrix-table');
  assert.match(mobileCss, /\.workload-matrix-corner,\s*\n\s*\.workload-row-head\s*\{[^}]*width:\s*136px;/s, 'mobile CSS must narrow .workload-matrix-corner/.workload-row-head');
  assert.match(mobileCss, /table\.workload-matrix-table\s+th:first-child,\s*\n\s*table\.workload-matrix-table\s+td:first-child\s*\{[^}]*position:\s*sticky;[^}]*left:\s*0;/s, 'mobile CSS must keep first column sticky while scrolling horizontally');

  // Assembled console.css must be in sync
  assert.doesNotMatch(consoleCss, /\.squad-matrix\s+\.matrix-scroll\s*\{\s*display:\s*none;/, 'assembled console.css must not contain unscoped .squad-matrix .matrix-scroll { display: none; }');
  assert.ok(consoleCss.includes('.workload-matrix .workload-matrix-scroll'), 'assembled console.css must include mobile .workload-matrix-scroll rule');
});
