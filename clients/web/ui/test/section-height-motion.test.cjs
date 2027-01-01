const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const panelEnginePath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js');
const progShellsPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/16d-progressive-route-shells.js');
const inboxDrawerPath = path.join(uiRoot, 'shell-ui/src/main/webapp/js/07-inbox-drawer.js');
const motionCssPath = path.join(uiRoot, 'shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css');

test('CASE-NERV-1399: panel engine implements smooth section height controller, <details> open/close height animation, and keyed item enter/leave fade transitions', () => {
  const engine = fs.readFileSync(panelEnginePath, 'utf8');
  const prog = fs.readFileSync(progShellsPath, 'utf8');
  const drawer = fs.readFileSync(inboxDrawerPath, 'utf8');
  const css = fs.readFileSync(motionCssPath, 'utf8');

  // 1. Section height controller & guards
  assert.match(engine, /SECTION_HEIGHT_SELECTOR\s*=\s*"[^"]*\.dash-box[^"]*\[data-shell-region\][^"]*\.panel[^"]*md-outlined-card[^"]*details[^"]*\.workload-deck/);
  assert.match(engine, /MIN_HEIGHT_DELTA\s*=\s*4/);
  assert.match(engine, /SECTION_HEIGHT_EASING\s*=\s*"var\(--nerv-ease-emphasized,\s*cubic-bezier\(0\.22,\s*1,\s*0\.36,\s*1\)\)"/);
  assert.match(engine, /function cleanupHeightAnimation\(/);
  assert.match(engine, /el\.style\.height\s*=\s*""/);
  assert.match(engine, /el\.style\.overflow\s*=\s*""/);
  assert.match(engine, /el\.style\.transition\s*=\s*""/);
  assert.match(engine, /hasActiveFormInteractionInView\(\)/, 'must guard against locking height during active form edits');
  assert.match(engine, /activeHeightAnims\.get\(el\)/, 'must support continuous interrupt re-interpolation');
  assert.match(engine, /globalThis\.NervSectionMotion\s*=\s*NervSectionMotion/);

  // 2. Keyed item enter fade-in & leave fade-out engine
  assert.match(engine, /function animateItemEnter\(/);
  assert.match(engine, /function animateItemLeave\(/);
  assert.match(engine, /function cancelItemLeave\(/);
  assert.match(engine, /function reconcileKeyedItemsTransition\(/);
  assert.match(engine, /!prevItems\.has\(itemKey\)/, 'must only fade-in newly added keys so live updates never flicker unchanged items');
  assert.match(engine, /cancelItemLeave\(fullKey\)/, 'must cancel in-flight leave if same key re-appears');

  // 3. Progressive route regions, inbox drawer, /work, /dashboard (.workload-deck), /inbox, /releases integration
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const inboxCardJava = fs.readFileSync(path.join(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java'), 'utf8');
  const msKanbanJava = fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java'), 'utf8');

  assert.match(prog, /NervSectionMotion\.animateHeightChange\(refs\.sec/);
  assert.match(drawer, /NervSectionMotion\.animateItemLeave\(/);
  assert.match(drawer, /NervSectionMotion\.animateItemEnter\(/);
  assert.match(workJs, /motion\.animateItemEnter\(added\)/, '/work must fade-in newly added keyed items');
  assert.match(workJs, /motion\.animateItemLeave\(child,\s*\{\s*key:\s*"work::"\s*\+\s*key/, '/work must fade-out removed keyed items');
  assert.match(workJs, /motion\.cancelItemLeave\("work::"\s*\+\s*key\)/, '/work must cancel mid-leave on re-appearance');
  assert.match(workJs, /motion\.animateHeight\(curList,\s*fromH,\s*toH\)/, '/work must animate list height on filter/item changes');
  assert.match(dashJs, /data-motion-key.*action:/, '/dashboard actions rows must carry explicit data-motion-key');
  assert.match(dashJs, /data-motion-key.*rel:/, '/dashboard releases rows must carry explicit data-motion-key');
  assert.match(dashJs, /NervSectionMotion\.animateHeight\(nextDeck,\s*prevDeckH,\s*nextDeckH/, '/dashboard .workload-deck expand/collapse must animate height');
  assert.match(inboxCardJava, /data-decision-id/, '/inbox decision cards must carry data-decision-id for keyed panel transitions');
  assert.match(msKanbanJava, /data-milestone-key/, '/releases milestone cards must carry data-milestone-key');
  assert.match(msKanbanJava, /nerv-card-entering/, '/releases milestone cards must animate entering items');
  assert.match(msKanbanJava, /nerv-card-leaving/, '/releases milestone cards must animate leaving items');

  // 4. CSS motion rules & reduced-motion guard
  assert.match(css, /@supports\s*\(interpolate-size:\s*allow-keywords\)/);
  assert.match(css, /@keyframes nerv-item-enter/);
  assert.match(css, /\.nerv-item-entering\s*\{/);
  assert.match(css, /\.nerv-item-leaving\s*\{/);
  assert.match(css, /\.nerv-height-animating\s*\{/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*\.nerv-item-entering[\s\S]*animation:\s*none\s*!important/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)[\s\S]*\.nerv-item-leaving[\s\S]*\.nerv-height-animating[\s\S]*transition:\s*none\s*!important/);

  // 5. CASE-496: <details> click listener runs in bubble phase and ignores defaultPrevented / interactive children inside <summary>
  assert.match(engine, /if\s*\(evt\.defaultPrevented\s*\|\|\s*isReducedMotion\(\)\)\s*return;/);
  assert.match(engine, /\.form-summary-actions/);
  assert.match(engine, /if\s*\(interactive\s*&&\s*summary\.contains\(interactive\)\)\s*return;/);
  assert.doesNotMatch(engine, /details\.open\s*=\s*false;[\s\S]{0,120}\}\s*,\s*true\s*\);/);
});

test('CASE-NERV-1531: console-wide dynamic height animation covers all screens, prevents nested/stale height locks, and wires GWT/JS interactions', () => {
  const engine = fs.readFileSync(panelEnginePath, 'utf8');
  const routing = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/05-core-routing-nav.js'), 'utf8');
  const boot = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  const workJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const dashJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-dashboard.js'), 'utf8');
  const drawerJs = fs.readFileSync(inboxDrawerPath, 'utf8');
  const hostJava = fs.readFileSync(path.join(uiRoot, 'nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java'), 'utf8');
  const costJava = fs.readFileSync(path.join(uiRoot, 'cost-ui/src/main/java/dev/sayaya/nerv/cost/Cost.java'), 'utf8');
  const caseDetailJava = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java'), 'utf8');

  for (const sel of [
    '.flow-panel', '.card', '.subcard', '.cost-section', '.cost-results',
    '.work-list', '.case-detail-section', '.case-detail-sidebar',
    '.rel-card', '.inbox-card', '.inbox-drawer-body', '.agents-results', '.hub-list', '.settings-section'
  ]) {
    assert.ok(engine.includes(sel), `SECTION_HEIGHT_SELECTOR must include ${sel}`);
  }
  assert.match(engine, /function captureSectionHeights\(/);
  assert.match(engine, /function hasAnimatingHeightAncestor\(/);
  assert.match(engine, /function clearHeightAnimations\(/);
  assert.match(engine, /clearHeightAnimations\(\);/, 'runPageCleanups must clear in-flight height animations');
  assert.match(routing, /captureSectionHeights\(\$\("nerv-view"\),\s*panelPrevHeights\)/, 'drawSnapshot must snapshot section heights before live updates');
  assert.match(boot, /animateHeightChange:\s*\(el,\s*mutate\)\s*=>/, 'NervConsole must expose animateHeightChange for GWT screens');
  assert.match(hostJava, /public static native void animateHeightChange\(/);
  assert.match(costJava, /gateway\.animateHeightChange\(resultsHost,\s*\(\)\s*->\s*renderFilteredSections\(resultsHost,\s*lastPayload\)\)/);
  assert.match(caseDetailJava, /Cases\.currentGateway\.animateHeightChange\(detailCard,\s*applyTabPanels::run\)/);
  assert.match(workJs, /motion\.animateHeightChange\(card,\s*toggleRuns/);
  assert.match(workJs, /motion\.animateHeight\(curWrap,\s*prevWrapH,\s*nextWrapH\)/);
  assert.match(dashJs, /NervSectionMotion\.animateHeight\(nextDeck,\s*prevDeckH,\s*nextDeckH,\s*\{\s*durationMs:\s*220\s*\}\)/);
  assert.match(drawerJs, /NervSectionMotion\.animateHeight\(body,\s*prevBodyH,\s*nextBodyH/);
});
