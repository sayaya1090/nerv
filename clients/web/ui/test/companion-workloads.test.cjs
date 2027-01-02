'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-558 / CASE-NERV-581: Agents.java renders companion x status swimlane matrix with per-cell compact card decks and demo-mock wiring', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const agentsKo = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const agentsEn = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');
  const demoMock = fs.readFileSync(path.join(uiRoot, 'demo/demo-mock.js'), 'utf8');

  assert.match(agentsJava, /values\(payload,\s*"companion_workloads"\)/, 'Agents.java must read companion_workloads from payload');
  assert.match(agentsJava, /sec\.id\s*=\s*"companion-workloads-panel"/, 'Agents.java must render #companion-workloads-panel');
  assert.match(agentsJava, /scroll\.id\s*=\s*"companion-workloads-grid"/, 'Agents.java must render #companion-workloads-grid');
  assert.match(agentsJava, /workload-matrix-table/, 'Agents.java must render companion x status swimlane matrix table');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*WorkloadCol\.QUEUED\.wire\(\)/, 'matrix must include queued column');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*WorkloadCol\.RUNNING\.wire\(\)/, 'matrix must include running column');
  assert.match(agentsJava, /appendWorkloadColHeader\(headRow,\s*WorkloadCol\.DONE\.wire\(\)/, 'matrix must include done column');
  assert.match(agentsJava, /squad-row-head workload-row-head/, 'each companion must render as a matrix row header');
  assert.match(agentsJava, /final String deckKey = seatId \+ ":" \+ colKey;/, 'each matrix cell must support independent card deck expansion');
  assert.match(agentsJava, /workload-kcard/, 'work items must render as compact task cards');
  assert.match(agentsJava, /workload-deck-trigger/, 'cells with >= 2 items must render collapsible card deck trigger');
  assert.match(agentsJava, /workload-deck-layer layer-2/, 'card deck must render stacked back layers');
  assert.match(agentsJava, /aria-expanded/, 'card deck toggle must expose aria-expanded');
  assert.match(agentsJava, /data-workload-range/, 'Agents.java must render 24h/7d range switcher');
  assert.match(agentsJava, /workload-bar-cases/, 'Agents.java must render case activity bar segment');
  assert.match(agentsJava, /workload-bar-routines/, 'Agents.java must render routine activity bar segment');
  assert.match(agentsJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.go\("\/cases\/"/, 'workload case card must navigate to case detail');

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

  assert.match(css, /\.workload-matrix-table\s*\{/, 'CSS must define .workload-matrix-table');
  assert.match(css, /\.workload-deck-layer\.layer-2\s*\{/, 'card deck CSS must style stacked back layers');
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)/, 'card deck animations must respect prefers-reduced-motion');
  assert.ok(consoleCss.includes('.workload-matrix-table'), 'assembled console.css must include swimlane matrix styles');
  assert.match(demoMock, /companion_workloads:\s*companionWorkloadsFor\(z\)/, 'demo-mock.js /api/agents must return companion_workloads');
  assert.match(demoMock, /active_routines:\s*seatRts\.length/, 'demo-mock.js squadMatrixFor must include active_routines');

  const demoSmoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.match(demoSmoke, /#companion-workloads-panel table\.workload-matrix-table/, 'demo-smoke.cjs must explicitly assert companion workloads swimlane matrix on /agents');
  assert.match(demoSmoke, /\.squad-matrix:not\(#companion-workloads-panel\)/, 'demo-smoke.cjs must verify duplicate SquadMatrix is absent on /agents');

  const agentsEntry = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java'), 'utf8');
  assert.doesNotMatch(agentsEntry, /SquadMatrix\.render/, 'CASE-NERV-791: Agents.java must not render duplicate SquadMatrix alongside #companion-workloads-panel');
  assert.doesNotMatch(agentsEntry, /panel\("squads"/, 'CASE-NERV-791: Agents.java must not mount duplicate squads panel');
});

test('CASE-NERV-603: card deck deal/restack and empty<->card fade transitions with prefers-reduced-motion guard', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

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
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const apiCacheJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/00-core-api-cache.js'), 'utf8');
  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');

  assert.match(agentsJava, /panel\("workloads",\s*this::mountWorkloadShell,\s*"v2"\)/, 'CASE-NERV-1037: AgentsWorkloadMatrix must mount #companion-workloads-panel shell once with a stable key');
  assert.match(agentsJava, /reconcileWorkloadMatrix\(panelEl,\s*items\)/, 'CASE-NERV-1037: AgentsWorkloadMatrix must reconcile rows and cells in-place');
  assert.match(agentsJava, /lastRenderedCellSignatures/, 'CASE-NERV-1037: AgentsWorkloadMatrix must skip DOM mutation for unchanged cells');
  assert.match(agentsJava, /lastRowHeadSignatures/, 'CASE-NERV-1037: AgentsWorkloadMatrix must skip DOM mutation for unchanged row headers');
  const workloadModelJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15b-companion-workload-model.js'), 'utf8');
  assert.match(agentsJava, /ORDER_STORAGE_PREFIX = "nerv\.companion_order\."/, 'CASE-NERV-1037: AgentsWorkloadMatrix must persist companion display order in localStorage');
  assert.match(agentsJava, /moveCompanionOrder/, 'CASE-NERV-1037: AgentsWorkloadMatrix must provide companion row reorder controls');
  assert.match(agentsJava + '\n' + workloadModelJs, /(?:num\(wl,\s*"upcoming_total"\)|wl\?\.upcoming_total)/, 'Workload model must read upcoming_total for deck and header counts');
  assert.match(agentsJava + '\n' + workloadModelJs, /(?:num\(wl,\s*"recent_total"\)|wl\?\.recent_total)/, 'Workload model must read recent_total for deck and header counts');
  assert.match(apiCacheJs, /agents:\s*\/\^\(delegate\|seat\|cell\|gate\|hill\|case\|scheduler\|routine\|issue\|release\)\\\.\|\^stream\\\.output\$\//, 'relevantTo.agents must include scheduler/routine/issue/release events');
  assert.match(consoleJs, /agents:\s*\/\^\(delegate\|seat\|cell\|gate\|hill\|case\|scheduler\|routine\|issue\|release\)\\\.\|\^stream\\\.output\$\//, 'assembled console.js must include updated relevantTo.agents');
});

test('CASE-NERV-620: uniform workload card sizing, cell leave/deck-top-in animations, and in-place deck toggle without table blink', () => {
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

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
  const agentsJava = [
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/Agents.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java',
    'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsSchedulerPanel.java',
  ].map(p => fs.readFileSync(path.join(uiRoot, p), 'utf8')).join('\n');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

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

test('CASE-NERV-790: workload cards render compact 1-line todo step progress (N/M · current step title) with ellipsis truncation', () => {
  const workloadJava = fs.readFileSync(
    path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'),
    'utf8'
  );
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

  assert.match(workloadJava, /num\(item,\s*"todo_total"\)/, 'AgentsWorkloadMatrix must read todo_total from workload items');
  assert.match(workloadJava, /num\(item,\s*"todo_current_index"\)/, 'AgentsWorkloadMatrix must read todo_current_index');
  assert.match(workloadJava, /str\(item,\s*"todo_current_title"\)/, 'AgentsWorkloadMatrix must read todo_current_title');
  assert.match(workloadJava, /workload-kcard-todo-step/, 'AgentsWorkloadMatrix must render .workload-kcard-todo-step ratio badge');
  assert.match(workloadJava, /workload-kcard-todo-title/, 'AgentsWorkloadMatrix must render .workload-kcard-todo-title');
  assert.match(workloadJava, /todoRow\.title\s*=/, 'AgentsWorkloadMatrix must set tooltip title for truncated step names');
  assert.match(css, /\.workload-kcard-todo\s*\{[^}]*display:\s*flex;/s, 'CSS must style .workload-kcard-todo as compact 1-line flex row');
  assert.match(css, /\.workload-kcard-todo-title\s*\{[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;/s, 'CSS must truncate long todo step titles with ellipsis');
  assert.ok(consoleCss.includes('.workload-kcard-todo-title'), 'assembled console.css must include .workload-kcard-todo-title');
});

test('CASE-NERV-792: AgentsWorkloadMatrix defensively deduplicates case_id across running/done/queued columns per row via unified WorkloadModel', () => {
  const workloadJava = fs.readFileSync(
    path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'),
    'utf8'
  );
  const workloadModelJs = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/js/15b-companion-workload-model.js'),
    'utf8'
  );

  assert.match(workloadJava, /private static RowBuckets deduplicateRowBuckets\(JSONObject wl\)/, 'AgentsWorkloadMatrix must define defensive deduplicateRowBuckets helper');
  assert.match(workloadJava, /RowBuckets buckets = deduplicateRowBuckets\(wl\);/, 'AgentsWorkloadMatrix must apply deduplicateRowBuckets for totals and cells');
  assert.match(workloadJava, /WorkloadModel\.deduplicateBucketsJson\(/, 'AgentsWorkloadMatrix must delegate bucket deduplication to unified WorkloadModel');
  assert.match(workloadModelJs, /if \(item\.kind === "case"\)/, 'NervWorkloadModel must deduplicate case items across columns');
  assert.match(workloadModelJs, /seenCaseIds\.add\(cid\)/, 'NervWorkloadModel must enforce per-row case_id mutual exclusion');
});

test('CASE-NERV-1062: mountWorkloadShell clears caches, initial row creation forces head render, header controls are grouped, and reorder edit mode keeps default column clean', () => {
  const workloadJava = fs.readFileSync(
    path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'),
    'utf8'
  );
  const dashJs = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'),
    'utf8'
  );
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'),
    'utf8'
  );
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/i18n/language.en.json'), 'utf8'));

  // 1. Re-entry cache reset + force initial head population
  assert.match(workloadJava, /private void mountWorkloadShell\(\)\s*\{\s*lastRowHeadSignatures\.clear\(\);\s*lastRenderedCellSignatures\.clear\(\);/, 'mountWorkloadShell must clear row/cell signature caches');
  assert.match(workloadJava, /updateRowHeadInPlace\(tr, seatId, wl, is24h, rankIndex, canMoveUp, canMoveDown, lang, true\);/, 'createWorkloadMatrixRow must force initial head population');
  assert.match(workloadJava, /if \(!force && headSig\.equals\(lastRowHeadSignatures\.get\(seatId\)\)\)/, 'updateRowHeadInPlace must respect force flag');

  // 2. Unified header control grouping & edit mode toggle in both /agents and /dashboard
  assert.match(workloadJava, /headControls\.className = "workload-head-controls";/);
  assert.match(workloadJava, /editOrderBtn\.id = "workload-order-edit-btn";/);
  assert.match(workloadJava, /setAttribute\("data-order-edit",\s*orderEditMode \? "true" : "false"\)/);
  assert.match(workloadJava, /moveCompanionOrderTo\(/);
  assert.match(dashJs, /editOrderBtn\.id = "workload-order-edit-btn";/);
  assert.match(dashJs, /setAttribute\("data-order-edit",\s*dashWorkloadState\.orderEditMode \? "true" : "false"\)/);
  assert.match(dashJs, /moveDashCompanionOrderTo\(/);

  // 3. CSS hides order bar by default and reveals in edit mode; reset button no longer floats solo
  assert.match(css, /\.workload-order-bar\s*\{[^}]*display:\s*none;/s);
  assert.match(css, /\.companion-workloads-panel\[data-order-edit="true"\]\s+\.workload-order-bar\s*\{[^}]*display:\s*flex;/s);
  assert.doesNotMatch(css, /\.workload-order-reset-btn\s*\{[^}]*margin-left:\s*auto;/s);

  // 4. Symmetric KO/EN keys
  for (const k of ['agents.workloadOrderEdit', 'agents.workloadOrderDone', 'agents.workloadOrderDragHint']) {
    assert.ok(ko[k] && ko[k].trim(), `missing ko key ${k}`);
    assert.ok(en[k] && en[k].trim(), `missing en key ${k}`);
  }
});

test('CASE-NERV-1075: MD3 unification for workload order controls, mobile 40px touch targets, and companion button emphasis', () => {
  const seatsJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java'), 'utf8');
  const editorJava = fs.readFileSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatEditorForm.java'), 'utf8');
  const workloadJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), 'utf8');
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');

  // 1. Dead SeatDetailPanel.java removed in CASE-NERV-1098
  assert.equal(fs.existsSync(path.join(uiRoot, 'seats-ui/src/main/java/dev/sayaya/nerv/seats/SeatDetailPanel.java')), false);

  // 2. Workload order header actions & row reorder buttons migrated to MD3 in both /agents and /dashboard
  assert.match(workloadJava, /add\(orderToolbar,\s*"md-outlined-button"/);
  assert.match(workloadJava, /add\(orderToolbar,\s*"md-text-button"/);
  assert.match(workloadJava, /add\(orderBtns,\s*"md-icon-button",\s*"↑"\)/);
  assert.match(workloadJava, /add\(orderBtns,\s*"md-icon-button",\s*"↓"\)/);
  assert.match(dashJs, /document\.createElement\("md-outlined-button"\)/);
  assert.match(dashJs, /document\.createElement\("md-text-button"\)/);
  assert.match(dashJs, /document\.createElement\("md-icon-button"\)/);

  // 3. Mobile 40x40px touch target for reorder buttons
  assert.match(css, /@media\s*\(max-width:\s*720px\)[\s\S]*\.workload-order-btn\s*\{[^}]*min-width:\s*40px;[^}]*min-height:\s*40px;/s);

  // 4. Button emphasis hierarchy in Seats.java and SeatEditorForm.java
  assert.match(seatsJava, /add\(foot,\s*"md-filled-tonal-button",\s*Labels\.t\("seats\.edit"/);
  assert.match(seatsJava, /add\(foot,\s*"md-text-button",\s*Labels\.t\("seats\.restart"/);
  assert.match(editorJava, /add\(act,\s*"md-text-button",\s*Labels\.t\("seats\.editCancel"/);
});

test('CASE-NERV-1208: running workload cards show normalized 2-line output preview with in-place partial updates', () => {
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const workloadJava = fs.readFileSync(path.join(uiRoot, 'agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

  assert.match(dashJs, /function normalizeDashWorkloadOutputSnippet\(/, '16-dashboard.js must normalize markdown/log noise');
  assert.match(dashJs, /function attachActiveRunOutputsToWorkloads\(/, '16-dashboard.js must join active_runs latest_output');
  assert.match(dashJs, /function patchDashWorkloadCellOutputsInPlace\(/, '16-dashboard.js must patch live output in-place without recreating card DOM');
  assert.match(dashJs, /cardMode === "running" \? resolveDashWorkloadItemOutput\(item\) : ""/, '16-dashboard.js must only render output on running cards');
  assert.match(dashJs, /workload-kcard-output/, '16-dashboard.js must render .workload-kcard-output');

  assert.match(workloadJava, /indexActiveRunOutputs\(/, 'AgentsWorkloadMatrix must index active_runs output');
  assert.match(workloadJava, /normalizeWorkloadOutputSnippet\(/, 'AgentsWorkloadMatrix must normalize markdown/log noise');
  assert.match(workloadJava, /patchWorkloadCellOutputsInPlace\(/, 'AgentsWorkloadMatrix must patch live output in-place');
  assert.match(workloadJava, /WorkloadCol\.RUNNING\.matches\(cardMode\)\s*\?\s*resolveItemOutputSnippet/, 'AgentsWorkloadMatrix must only render output on running cards');

  const outBlock = css.match(/\.workload-kcard-output\s*\{[^}]*\}/s);
  assert.ok(outBlock, 'CSS must define .workload-kcard-output');
  assert.match(outBlock[0], /-webkit-line-clamp:\s*2;/, '.workload-kcard-output must clamp to 2 lines');
  assert.match(outBlock[0], /text-overflow:\s*ellipsis;/, '.workload-kcard-output must apply ellipsis');
  assert.match(outBlock[0], /overflow:\s*hidden;/, '.workload-kcard-output must hide overflow');
  assert.ok(consoleCss.includes('.workload-kcard-output'), 'assembled console.css must include .workload-kcard-output');
});

test('CASE-NERV-1210: dashboard deck restores expand/collapse/restack animations with reduced-motion guard, removes expanded outer border, and preserves card gradients', () => {
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/26-companions-workloads.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/packages/shared-workloads/bundle.css'), 'utf8');

  assert.match(dashJs, /animatingExpandDecks/, '16-dashboard.js must track animatingExpandDecks');
  assert.match(dashJs, /animatingRestackDecks/, '16-dashboard.js must track animatingRestackDecks');
  assert.match(dashJs, /prefers-reduced-motion:\s*reduce/, '16-dashboard.js must respect prefers-reduced-motion: reduce');
  assert.match(dashJs, /is-expanding/, '16-dashboard.js must apply .is-expanding on expand');
  assert.match(dashJs, /is-collapsing/, '16-dashboard.js must apply .is-collapsing before collapse');
  assert.match(dashJs, /is-restacked/, '16-dashboard.js must apply .is-restacked after collapse');

  const expandedBlock = css.match(/\.workload-deck\.is-expanded\s*\{[^}]*\}/s);
  assert.ok(expandedBlock, 'CSS must define .workload-deck.is-expanded');
  assert.match(expandedBlock[0], /border:\s*none;/, '.workload-deck.is-expanded must remove outer border');
  assert.match(expandedBlock[0], /background:\s*transparent;/, '.workload-deck.is-expanded must remove outer tray background');
  assert.match(expandedBlock[0], /padding:\s*0;/, '.workload-deck.is-expanded must remove outer tray padding');

  const hoverBlock = css.match(/\.workload-kcard:hover\s*\{[^}]*\}/s);
  assert.ok(hoverBlock, 'CSS must define .workload-kcard:hover');
  assert.doesNotMatch(hoverBlock[0], /background\s*:/, '.workload-kcard:hover must not flatten diagonal card gradient to solid background');
  assert.match(consoleCss, /\.workload-deck\.is-expanded\s*\{[^}]*border:\s*none;/s, 'assembled console.css must include borderless .workload-deck.is-expanded');
});

test('CASE-NERV-1273: mobile workload card header and cells clear .squad-row-head max-width: 280px cap', () => {
  const mobileCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css'), 'utf8');
  const consoleCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');

  const headBlock = mobileCss.match(/table\.workload-matrix-table\s+th\.workload-row-head\s*\{[^}]*\}/s);
  assert.ok(headBlock, '22-mobile-deck-responsive.css must style table.workload-matrix-table th.workload-row-head');
  assert.match(headBlock[0], /width:\s*100%;/, 'mobile th.workload-row-head must span 100% width');
  assert.match(headBlock[0], /max-width:\s*none;/, 'mobile th.workload-row-head must clear .squad-row-head max-width: 280px');

  const cellBlock = mobileCss.match(/table\.workload-matrix-table\s+td\.workload-cell\s*\{[^}]*\}/s);
  assert.ok(cellBlock, '22-mobile-deck-responsive.css must style table.workload-matrix-table td.workload-cell');
  assert.match(cellBlock[0], /max-width:\s*none;/, 'mobile td.workload-cell must clear any max-width cap');

  assert.match(consoleCss, /table\.workload-matrix-table\s+th\.workload-row-head\s*\{[^}]*max-width:\s*none;/s, 'assembled console.css must include max-width: none on mobile th.workload-row-head');
});

test('CASE-NERV-1366: NervWorkloadModel sorts upcoming card deck numerically ascending by queue_position (1, 2, 3, 10, 13)', () => {
  const vm = require('node:vm');
  const modelSrc = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/15b-companion-workload-model.js'), 'utf8');
  const sandbox = { globalThis: {} };
  vm.runInNewContext(modelSrc, sandbox);
  const model = sandbox.globalThis.NervWorkloadModel;
  assert.ok(model, 'NervWorkloadModel must be exported');

  const workload = {
    seat_id: 'dev-seat',
    current_work: [],
    recent_work: [],
    upcoming_work: [
      { kind: 'case', id: 'CASE-10', title: 'Tenth', queue_position: 10 },
      { kind: 'case', id: 'CASE-13', title: 'Thirteenth', queue_position: 13 },
      { kind: 'routine', id: 'RT-1', title: 'Nightly', status: 'scheduled' },
      { kind: 'case', id: 'CASE-1', title: 'First', queue_position: 1 },
      { kind: 'case', id: 'CASE-WAIT', title: 'Waiting', queue_position: 0 },
      { kind: 'case', id: 'CASE-2', title: 'Second', queue_position: '2' },
      { kind: 'case', id: 'CASE-3', title: 'Third', queue_position: 3 },
    ],
  };

  const buckets = model.deduplicateBuckets(workload);
  assert.deepEqual(
    Array.from(buckets.upcomingItems, it => it.id),
    ['CASE-1', 'CASE-2', 'CASE-3', 'CASE-10', 'CASE-13', 'CASE-WAIT', 'RT-1'],
    'upcomingItems must sort positive queue_position numerically ascending (1, 2, 3, 10, 13) before non-queued cases and routines'
  );

  const jsonBuckets = JSON.parse(model.deduplicateBucketsJson(JSON.stringify(workload)));
  assert.deepEqual(
    Array.from(jsonBuckets.upcomingItems, it => it.id),
    ['CASE-1', 'CASE-2', 'CASE-3', 'CASE-10', 'CASE-13', 'CASE-WAIT', 'RT-1'],
    'deduplicateBucketsJson bridge must preserve numeric ascending queue_position order'
  );
});
