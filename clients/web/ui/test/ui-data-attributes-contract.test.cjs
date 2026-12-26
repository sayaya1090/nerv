'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-813: all 5 core UI components emit standardized data-* Enum attributes', () => {
  // 1. Toolbar context chip & popover
  const navJs = read('shell-ui/src/main/webapp/js/05-core-routing-nav.js') + '\n' + read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  assert.match(navJs, /setAttribute\("data-zone"/);
  assert.match(navJs, /setAttribute\("data-workspace-id"/);
  assert.match(navJs, /setAttribute\("data-popover-state"/);

  // 2. Inbox decision card & options
  const inboxJava = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  assert.match(inboxJava, /setAttribute\("data-decision-kind"/);
  assert.match(inboxJava, /setAttribute\("data-risk-tier"/);
  assert.match(inboxJava, /setAttribute\("data-inbox-surface"/);
  assert.match(inboxJava, /setAttribute\("data-option-key"/);
  assert.match(inboxJava, /setAttribute\("data-option-variant"/);
  assert.match(inboxJava, /setAttribute\("data-recommended"/);

  // 3. Companion workload matrix columns & cards
  const agentsJava = read('agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java');
  assert.match(agentsJava, /setAttribute\("data-workload-col"/);
  assert.match(agentsJava, /setAttribute\("data-work-kind"/);
  assert.match(agentsJava, /setAttribute\("data-work-id"/);
  assert.match(agentsJava, /setAttribute\("data-work-bucket"/);
  assert.match(agentsJava, /setAttribute\("data-has-todo"/);

  // 4. Release pipeline stages & gate banners
  const relGraphJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java');
  const relDetailJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  assert.match(relGraphJava, /setAttribute\("data-stage-tone"/);
  assert.match(relGraphJava, /setAttribute\("data-selected"/);
  assert.match(relGraphJava, /setAttribute\("data-gate-state"/);
  assert.match(relDetailJava, /setAttribute\("data-gate-state",\s*"predecessor_gap"\)/);

  // 5. Agent dock state
  const dockCoreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
  const dockBootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.match(dockCoreJs, /setAttribute\("data-dock-state"/);
  assert.match(dockBootJs, /setAttribute\("data-dock-seat"/);
  assert.match(dockBootJs, /setAttribute\("data-dock-destination"/);
});

test('CASE-NERV-813: Playwright E2E scripts assert standardized data-* attributes in real Chromium', () => {
  const e2e = read('test/e2e-console-regressions.cjs');
  const inboxE2e = read('test/inbox-drawer-layout.cjs');
  assert.match(e2e, /data-stage-tone/);
  assert.match(e2e, /data-selected/);
  assert.match(e2e, /data-gate-state/);
  assert.match(e2e, /data-popover-state/);
  assert.match(e2e, /data-workload-col/);
  assert.match(e2e, /data-dock-state/);
  assert.match(e2e, /data-dock-seat/);
  assert.match(e2e, /data-dock-destination/);
  assert.match(inboxE2e, /data-inbox-surface/);
  assert.match(inboxE2e, /data-decision-kind/);
  assert.match(inboxE2e, /data-option-key/);
});
