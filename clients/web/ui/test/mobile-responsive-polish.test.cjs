"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

test("CASE-NERV-713: mobile (360~720px) toolbar, #bg-ops-popover, /inbox option stack, tab scroll, sticky matrix first column, and 1-line chip bars", () => {
  const baseCss = read("shell-ui/src/main/webapp/css/01-shell-layout.css") + "\n" + read("shell-ui/src/main/webapp/css/01b-base-controls.css");
  const drawerCss = read("shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css");
  const mobileCss = read("shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css");
  const consoleCss = read("shell-ui/src/main/webapp/console.css");

  // 1. Mobile toolbar compactness & fixed #bg-ops-popover
  assert.match(drawerCss, /@media\s*\(max-width:\s*720px\)[\s\S]*\.bg-ops-toggle-label\s*\{\s*display:\s*none;/s);
  assert.match(drawerCss, /#bg-ops-popover,\s*\.bg-ops-popover\s*\{[\s\S]*position:\s*fixed;[\s\S]*left:\s*12px;[\s\S]*right:\s*12px;[\s\S]*width:\s*auto;/s);

  // 2. /inbox .inbox-option-row 1-column stack at <= 640px
  assert.match(baseCss, /@media\s*\(max-width:\s*640px\)\s*\{\s*\.inbox-option-row\s*\{\s*grid-template-columns:\s*minmax\(0,\s*1fr\);/s);

  // 3. Multi-tab bar horizontal scroll on mobile
  assert.match(mobileCss, /#companion-subtabs,\s*\.companion-subtabs,\s*\.seat-hub-tabs,\s*\.case-detail-tabs\s*\{[\s\S]*overflow-x:\s*auto;[\s\S]*white-space:\s*nowrap;/s);

  // 4. Non-workload matrix tables sticky first column; workload matrix stacks as mobile cards (#848)
  assert.match(
    mobileCss,
    /table\.matrix-table:not\(\.workload-matrix-table\) th:first-child,\s*table\.matrix-table:not\(\.workload-matrix-table\) td:first-child\s*\{[\s\S]*position:\s*sticky;[\s\S]*left:\s*0;[\s\S]*z-index:\s*2;[\s\S]*background:\s*var\(--md-sys-color-surface-container-low\);/s
  );
  assert.match(mobileCss, /#companion-workloads-panel \.workload-mobile-filters\s*\{[\s\S]*display:\s*flex;/s);
  assert.match(mobileCss, /table\.workload-matrix-table tr\.workload-matrix-row\s*\{[\s\S]*display:\s*flex;[\s\S]*flex-direction:\s*column;/s);

  // 5. Context chip bars single-line horizontal swipe at <= 720px
  assert.match(
    drawerCss,
    /\.lineage-bar,\s*\.cluster-topology-bar,\s*#cases-release-workbench-bar,\s*\.cases-release-workbench-bar\s*\{[\s\S]*flex-wrap:\s*nowrap;[\s\S]*overflow-x:\s*auto;[\s\S]*scrollbar-width:\s*none;/s
  );

  // Assembled console.css contains all 5 rules
  assert.ok(consoleCss.includes(".bg-ops-toggle-label"));
  assert.ok(consoleCss.includes("table.workload-matrix-table tr.workload-matrix-row"));
  assert.ok(consoleCss.includes("#cases-release-workbench-bar"));
});
