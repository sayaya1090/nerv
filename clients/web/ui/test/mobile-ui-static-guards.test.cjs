"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAllConsoleCss } = require("./read-all-css.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = rel => fs.readFileSync(path.join(uiRoot, rel), "utf8");
const consoleCss = readAllConsoleCss(path.resolve(__dirname, ".."));

function extractMaxWidthMediaBlocks(css) {
  const blocks = [];
  const re = /@media[^{]*max-width[^{]*\{/g;
  let m;
  while ((m = re.exec(css)) !== null) {
    let i = m.index + m[0].length;
    let depth = 1;
    while (i < css.length && depth > 0) {
      if (css[i] === "{") depth++;
      else if (css[i] === "}") depth--;
      i++;
    }
    blocks.push(css.slice(m.index, i));
  }
  return blocks.join("\n");
}

function extractRuleBody(source, selectorRegex) {
  const match = source.match(new RegExp(selectorRegex.source + "\\s*\\{([^}]*)\\}", "m"));
  assert.ok(match, `expected CSS rule matching ${selectorRegex}`);
  return match[1];
}

test("CASE-NERV-760 / CASE-NERV-713: mobile responsive CSS covers dock bars, inbox controls, hub home, modals, tabs, workload stack, and overflow-safe grids", () => {
  const mobileCss = extractMaxWidthMediaBlocks(consoleCss);
  const baseCss = read("shell-ui/src/main/webapp/css/01-shell-layout.css") + "\n" + read("shell-ui/src/main/webapp/css/01b-base-controls.css");
  const drawerCss = read("shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css");
  const mobileDeckCss = read("shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css");

  // 1. Agent dock top bars & touch target height
  assert.match(mobileCss, /\.dock-facts-bar\s*\{[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s);
  assert.match(mobileCss, /\.dock-session-controls\s+\.session-ctrl-btn[^}]*min-height:\s*32px;/s);
  assert.match(mobileCss, /\.nerv-stage-strip\s*\{/);
  assert.match(mobileCss, /\.nerv-turnbar\s*\{/);

  // 2. /inbox filter chips rail, compact batch bar, and 1-column option stack
  assert.match(mobileCss, /\.inbox-filter-chips\s*\{[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s);
  assert.match(mobileCss, /\.inbox-batch-select\s*\{[^}]*flex:\s*0\s+0\s+auto;[^}]*min-height:\s*32px;/s);
  assert.match(mobileCss, /\.inbox-batch-bar\s*>\s*button\s*\{[^}]*flex:\s*1\s+1\s+0;/s);
  assert.match(baseCss, /@media\s*\(max-width:\s*640px\)\s*\{\s*\.inbox-option-row\s*\{\s*grid-template-columns:\s*minmax\(0,\s*1fr\);/s);

  // 3. /hub wiki topbar, modals, #bg-ops-popover, tabs, workload stack, and single-line chip rails
  assert.match(mobileCss, /\.hub-wiki-topbar\s*\{[^}]*flex-direction:\s*column;/s);
  assert.match(mobileCss, /\.hub-home-doc-row\s*\{/);
  assert.match(mobileCss, /\.command-palette-backdrop,\s*\.shortcut-modal-backdrop\s*\{[^}]*padding:\s*12px\s+8px;/s);
  assert.match(mobileCss, /\.command-palette-card,\s*\.shortcut-modal-card\s*\{[^}]*max-height:\s*82dvh;/s);
  assert.match(mobileCss, /\.shortcut-modal-grid\s*\{[^}]*grid-template-columns:\s*1fr;/s);
  assert.match(drawerCss, /@media\s*\(max-width:\s*720px\)[\s\S]*\.bg-ops-toggle-label\s*\{\s*display:\s*none;/s);
  assert.match(drawerCss, /#bg-ops-popover,\s*\.bg-ops-popover\s*\{[\s\S]*position:\s*fixed;[\s\S]*left:\s*12px;[\s\S]*right:\s*12px;[\s\S]*width:\s*auto;/s);
  assert.match(drawerCss, /\.lineage-bar,\s*\.cluster-topology-bar,\s*#cases-release-workbench-bar,\s*\.cases-release-workbench-bar\s*\{[\s\S]*flex-wrap:\s*nowrap;[\s\S]*overflow-x:\s*auto;[\s\S]*scrollbar-width:\s*none;/s);
  assert.match(mobileDeckCss, /#companion-subtabs,\s*\.companion-subtabs,\s*\.seat-hub-tabs,\s*\.case-detail-tabs\s*\{[\s\S]*overflow-x:\s*auto;[\s\S]*white-space:\s*nowrap;/s);
  assert.match(mobileDeckCss, /#companion-workloads-panel \.workload-mobile-filters\s*\{[\s\S]*display:\s*flex;/s);
  assert.match(mobileDeckCss, /table\.workload-matrix-table tr\.workload-matrix-row\s*\{[\s\S]*display:\s*flex;[\s\S]*flex-direction:\s*column;/s);

  // 4. Overflow-safe auto-fit grids
  assert.match(consoleCss, /\.hub-home-grid\s*\{[^}]*minmax\(min\(100%,\s*300px\),\s*1fr\)/s);
  assert.match(consoleCss, /\.peer-pairing-panel\s+\.peer-section-grid\s*\{[^}]*minmax\(min\(100%,\s*280px\),\s*1fr\)/s);
  assert.match(consoleCss, /\.case-release-options-group\s*\{[^}]*minmax\(min\(100%,\s*260px\),\s*1fr\)/s);
  assert.match(consoleCss, /\.provision-review-summary\s*\{[^}]*minmax\(min\(100%,\s*260px\),\s*1fr\)/s);
  assert.match(consoleCss, /\.onboarding-zone-grid\s*\{[^}]*minmax\(min\(100%,\s*280px\),\s*1fr\)/s);
});

test("CASE-NERV-780 / CASE-NERV-813: #mobile-context-chip and #mobile-context-popover sync workspace/zone with mutual exclusion and E2E layout checks", () => {
  const html = read("shell-ui/src/main/webapp/index.html");
  const navJs = read("shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js");
  const inboxJs = read("shell-ui/src/main/webapp/js/07-inbox-drawer.js");
  const actionsJs = read("shell-ui/src/main/webapp/js/08-confirm-and-toast.js");
  const assembledJs = read("shell-ui/src/main/webapp/console.js");
  const e2e = read("test/e2e-console-regressions.cjs");

  for (const attr of [
    /id="active-workspace"/, /id="zone"/, /id="mobile-context-chip"/,
    /id="mobile-context-popover"/, /id="mobile-context-ws-list"/,
    /id="mobile-context-zone-list"/, /data-zone-value="secure"/, /data-zone-value="open"/,
  ]) {
    assert.match(html, attr);
  }
  assert.match(navJs, /function syncMobileContextChip\(data\)/);
  assert.match(navJs, /function openMobileContextPopover\(\)/);
  assert.match(navJs, /function closeMobileContextPopover\(\)/);
  assert.match(navJs, /closeBgOpsPopover\(\)/);
  assert.match(navJs, /closeInboxDrawer\(\{skipDockRestore:\s*true\}\)/);
  assert.match(navJs, /evt\.key === "Escape" && DrawerStore\.isMobileContextOpen\(\)/);
  assert.match(navJs, /setAttribute\("data-zone",\s*activeZone\)/);
  assert.match(navJs, /setAttribute\("data-workspace-id",/);
  assert.match(navJs, /setAttribute\("data-popover-state",\s*NERV_ENUMS\.POPOVER_STATE\.OPEN\)/);
  assert.match(navJs, /setAttribute\("data-popover-state",\s*NERV_ENUMS\.POPOVER_STATE\.CLOSED\)/);
  assert.match(inboxJs, /closeMobileContextPopover\(\)/);
  assert.match(actionsJs, /closeMobileContextPopover\(\)/);
  assert.match(assembledJs, /function syncMobileContextChip\(data\)/);
  assert.match(e2e, /getComputedStyle\(anchor\)\.display/);
  assert.match(e2e, /data-popover-state="open"/);
  assert.match(e2e, /assertNoHorizontalOverflow/);
});

test("CASE-NERV-560: #refresh icon button matches #page-help-tour dimensions and SettingsNodeConfigPanel groups shared vs local sections", () => {
  const html = read("shell-ui/src/main/webapp/index.html");
  const panelJava = read("settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java");

  assert.match(html, /<md-icon-button id="refresh" class="page-icon-btn"[^>]*data-i18n-aria-label="shell\.refresh"[^>]*data-i18n-title="shell\.refresh"/);
  assert.doesNotMatch(html, /<md-outlined-button id="refresh"/);

  const desktopMatch = consoleCss.match(/#refresh\.page-icon-btn\s*\{([\s\S]*?)\}/);
  assert.ok(desktopMatch, "expected #refresh.page-icon-btn rule in console.css");
  assert.match(desktopMatch[1], /width:\s*36px\b/);
  assert.match(desktopMatch[1], /height:\s*36px\b/);

  const mobileMatch = consoleCss.match(/@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?#refresh\.page-icon-btn,\s*#page-help-tour[\s\S]*?\{([\s\S]*?)\}/);
  assert.ok(mobileMatch, "expected unified @media (max-width: 720px) #refresh.page-icon-btn & #page-help-tour rule in console.css");
  assert.match(mobileMatch[1], /width:\s*var\(--nerv-touch-size\)/);
  assert.match(mobileMatch[1], /height:\s*var\(--nerv-touch-size\)/);

  assert.match(consoleCss, /p\.panel-sub\s*\{[^}]*margin:\s*0 0 var\(--nerv-gap-md,\s*14px\);/s);
  assert.match(consoleCss, /\.panel-head p\.panel-sub\s*\{[^}]*margin-bottom:\s*0;/s);
  assert.match(panelJava, /ws-scope-group is-shared/);
  assert.match(panelJava, /ws-scope-group is-local/);
  assert.equal((panelJava.match(/appendScopeBadge\(/g) || []).length, 3);
  assert.ok(consoleCss.includes(".ws-scope-group-grid"));
});

test("inline scrollable containers allow scroll chaining, mobile uncaps nested scroll traps, and overlay dock retains contain", () => {
  for (const sel of [
    /^\.lane-body/m,
    /^\.doc-reader-body/m,
    /^\.inquiry-box \.inquiry-thread,\s*\n#case-steering-thread/m,
    /^#seat-console-thread\.chat-viewport/m,
  ]) {
    const body = extractRuleBody(consoleCss, sel);
    assert.doesNotMatch(body, /overscroll-behavior\s*:\s*contain\b/);
    assert.match(body, /overscroll-behavior\s*:\s*auto\b/);
  }
  assert.match(consoleCss, /@media\s*\(max-width:\s*760px\)[\s\S]*?\.lane-body\s*\{[^}]*max-height:\s*none;[^}]*overflow-y:\s*visible;/);
  assert.match(consoleCss, /@media\s*\(max-width:\s*760px\)[\s\S]*?\.doc-reader-body\s*\{[^}]*max-height:\s*none;[^}]*overflow-y:\s*visible;/);
  const dockBody = extractRuleBody(consoleCss, /^\.dock-messages/m);
  assert.match(dockBody, /overscroll-behavior\s*:\s*contain\b/);
});
