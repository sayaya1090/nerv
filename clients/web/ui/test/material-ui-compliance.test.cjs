"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

test("cases-ui replaces native checkboxes and filter buttons with md-checkbox and md-filter-chip", () => {
  const filters = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueFilters.java"), "utf8");
  const triage = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java"), "utf8");
  const cases = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
  const adv = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseAdvancedOpsPanel.java"), "utf8");

  assert.match(filters, /add\(controls,\s*"md-chip-set"/);
  assert.match(filters, /add\(activeBar,\s*"md-filter-chip"/);
  assert.match(filters, /add\(chipWrap,\s*"md-filter-chip"/);
  assert.match(filters, /add\(chips,\s*"md-filter-chip"/);
  assert.match(filters, /add\(activeBar,\s*"md-text-button"/);
  assert.doesNotMatch(filters, /add\([^,]+,\s*"button"/);

  assert.match(triage, /add\(head,\s*"md-checkbox"/);
  assert.match(triage, /add\(swRow,\s*"md-checkbox"/);
  assert.doesNotMatch(triage, /createElement\("input"\)/);

  assert.match(cases, /add\(pinRow,\s*"md-checkbox"/);
  assert.doesNotMatch(cases, /pinCb\.type = "checkbox"/);

  assert.match(adv, /add\(protLabel,\s*"md-checkbox"/);
  assert.doesNotMatch(adv, /protCb\.type = "checkbox"/);
});

test("hub-ui uses md-outlined-text-field, md-outlined-select version switcher, md-outlined-button, and connected-only lineage graph without double border CSS", () => {
  const hub = readModuleJava(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java");
  const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.css"), "utf8");
  assert.match(hub, /add\(searchWrap,\s*"md-outlined-text-field"/);
  assert.match(hub, /searchInput\.id = "hub-wiki-search";/);
  assert.match(hub, /add\(tools,\s*"md-outlined-select"/);
  assert.match(hub, /verSelect\.id = "hub-version-select";/);
  assert.match(hub, /add\(verSelect,\s*"md-select-option"/);
  assert.match(hub, /add\(tools,\s*"md-outlined-button"/);
  assert.match(hub, /rawToggleBtn\.className = "doc-reader-toggle hub-wiki-raw-btn";/);
  assert.match(hub, /collectFocusedLineage/);
  assert.match(hub, /hub-lineage-fold/);
  assert.match(hub, /hub-lineage-scope-toggle/);
  assert.match(hub, /hub-lineage-releases-toggle/);
  assert.match(hub, /showReleaseLineage/);
  assert.match(hub, /isReleaseOnlyEdge/);
  assert.match(hub, /derivedByMap/);
  assert.match(hub, /hub\.wikiLineageUpstream/);
  assert.match(hub, /hub\.wikiLineageDownstream/);
  assert.doesNotMatch(hub, /createElement\("input"\)/);
  assert.doesNotMatch(hub, /hub-wiki-ver-pill/);
  assert.doesNotMatch(css, /\.hub-wiki-ver-pill\b/, "legacy double-border .hub-wiki-ver-pill rule must be removed from console.css");
  assert.match(css, /#hub-version-select\b/);
  assert.match(css, /\.hub-lineage-fold\b/);
  assert.match(css, /\.hub-wiki-lineage-group\b/);
});

test("MilestoneDetailModal uses md-dialog, md-outlined-text-field, md-outlined-select, md-filter-chip, and md-checkbox", () => {
  const src = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java"), "utf8");
  assert.match(src, /createElement\("md-dialog"\)/);
  assert.match(src, /add\(parent,\s*"md-outlined-text-field"/);
  assert.match(src, /add\(metaGrid,\s*"md-outlined-select"/);
  assert.match(src, /add\(chipSet,\s*"md-filter-chip"/);
  assert.match(src, /add\(row,\s*"md-checkbox"/);
  assert.match(src, /add\(head,\s*"md-icon-button"/);
  assert.doesNotMatch(src, /createElement\("select"\)/);
  assert.doesNotMatch(src, /cb\.type = "checkbox"/);
});

test("MilestoneKanban, ReleaseProjects, ReleaseProposal, and ReleasePipelineGraph use Material controls", () => {
  const kanban = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java"), "utf8");
  const projects = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProjects.java"), "utf8")
    + "\n" + fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java"), "utf8")
    + "\n" + fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/StageMilestoneEditor.java"), "utf8");
  const proposal = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseProposal.java"), "utf8");
  const graph = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java"), "utf8");

  assert.match(kanban, /MilestoneDetailModal\.mdTextField\(/);
  assert.doesNotMatch(kanban, /createElement\("input"\)/);

  assert.match(projects, /add\(chipSet,\s*"md-filter-chip"/);
  assert.match(projects, /MilestoneDetailModal\.mdTextField\(/);
  assert.doesNotMatch(projects, /createElement\("input"\)/);

  assert.match(proposal, /createElement\("md-outlined-select"\)/);
  assert.match(proposal, /MilestoneDetailModal\.mdTextField\(/);
  assert.match(proposal, /add\(itemRow,\s*"md-icon-button"/);
  assert.doesNotMatch(proposal, /createElement\("select"\)/);

  assert.doesNotMatch(graph, /add\(strip,\s*"md-outlined-select"/);
  assert.doesNotMatch(graph, /createElement\("select"\)/);
});

test("Release Material text/select fields reset legacy fixed height and hydrate initial value attribute", () => {
  const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.css"), "utf8");
  assert.match(
    css,
    /md-outlined-text-field\.ms-owner-input,[\s\S]*?md-outlined-text-field\.proj-chk-edit,[\s\S]*?md-outlined-select\.rel-step-stage\s*\{[^}]*height:\s*auto;/
  );
  assert.match(
    css,
    /md-outlined-text-field\.ms-owner-input,\s*md-outlined-text-field\.ms-chk-add,\s*md-outlined-text-field\.proj-chk-edit\s*\{[^}]*--md-outlined-text-field-top-space:\s*8px;[^}]*--md-outlined-text-field-bottom-space:\s*8px;/
  );

  const modal = fs.readFileSync(path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneDetailModal.java"), "utf8");
  assert.match(modal, /tf\.setAttribute\("value",\s*value\);\s*setFieldValue\(tf,\s*value\);/);
});

test("Settings.java uses Material Web components for user, membership, OIDC keep-secret, and scanline controls", () => {
  const settings = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settings, /HTMLElement provider = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement subj = add\(form,\s*"md-outlined-text-field"/);
  assert.match(settings, /HTMLElement role = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement typeSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement subjInput = add\(form,\s*"md-outlined-text-field"/);
  assert.match(settings, /HTMLElement roleSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement scopeSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement keepInput = add\(keepLabel,\s*"md-switch"/);
  assert.match(settings, /HTMLElement scanlineToggle = add\(scanlineWrap,\s*"md-switch"/);
  assert.doesNotMatch(settings, /add\(formActions,\s*"button"/);
  assert.doesNotMatch(settings, /add\(actions,\s*"button"/);
  assert.doesNotMatch(settings, /add\(wsActions,\s*"button"/);
});

test("shell-ui uses md-outlined-select for #active-workspace and workspace role/resource controls", () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/index.html"), "utf8");
  const coreJs = ["00-core-api-cache.js", "01-domain-stores.js", "02-core-panel-engine.js", "05-core-routing-nav.js", "06-mobile-context-and-workspace.js"]
    .map(f => fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js", f), "utf8")).join("\n");
  const authJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/20-settings-auth.js"), "utf8");
  const stageFormJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java");

  assert.match(indexHtml, /<md-outlined-select id="active-workspace"/);
  assert.match(coreJs, /createElement\("md-select-option"\)/);
  assert.match(authJs, /createElement\("md-outlined-select"\)/);
  assert.match(authJs, /\$\("keep-secret"\)\.selected/);
  assert.match(stageFormJava, /selectField\(/);
  assert.match(stageFormJava, /textField\(/);
  assert.equal(fs.existsSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/10-workspace-projects.js")), false);
});

test("CASE-NERV-855: shell, dock, inbox drawer, and modal controls use MD3 MWC components instead of raw checkboxes/icon buttons", () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/index.html"), "utf8");
  const drawerJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/07-inbox-drawer.js"), "utf8");
  const modalsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/40-modals.js"), "utf8")
    + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/40b-mermaid-modal.js"), "utf8")
    + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/41-dock-activity-format.js"), "utf8");
  const paletteJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/45-keyboard-and-palette.js"), "utf8");
  const dockRenderJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/48-agent-dock-render.js"), "utf8");

  assert.match(indexHtml, /<md-checkbox id="confirm-guard-check"/);
  assert.doesNotMatch(indexHtml, /<input type="checkbox" id="confirm-guard-check"/);
  assert.match(indexHtml, /<md-icon-button id="page-help-tour"/);
  assert.match(indexHtml, /<md-icon-button type="button" id="dock-position"/);
  assert.match(indexHtml, /<md-icon-button type="button" id="dock-expand"/);
  assert.match(indexHtml, /<md-icon-button type="button" id="dock-clear"/);
  assert.match(indexHtml, /<md-icon-button type="button" id="dock-collapse"/);
  assert.match(indexHtml, /<md-icon-button type="button" id="inbox-drawer-close"/);
  assert.match(indexHtml, /<md-text-button type="button" id="inbox-drawer-open-full"/);

  assert.match(drawerJs, /createElement\(isApprove \? "md-filled-tonal-button" : "md-outlined-button"\)/);
  assert.match(drawerJs, /createElement\("md-text-button"\)/);
  assert.match(modalsJs, /createElement\("md-checkbox"\)/);
  assert.match(modalsJs, /createElement\("md-icon-button"\)/);
  assert.match(paletteJs, /createElement\("md-outlined-text-field"\)/);
  assert.match(dockRenderJs, /createElement\("md-icon-button"\)/);
});

test("CASE-NERV-856: workload matrix, carousel, issue triage, and setup wizard use MD3 chips/buttons and semantic color tokens", () => {
  const workloadJava = fs.readFileSync(path.join(uiRoot, "agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java"), "utf8");
  const carouselJava = fs.readFileSync(path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java"), "utf8");
  const triageJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java"), "utf8");
  const wizardStepsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/25-setup-wizard-steps.js"), "utf8")
    + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/25b-setup-wizard-integrations.js"), "utf8");
  const wizardReviewJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/26-setup-wizard-review.js"), "utf8");
  const mobileCss = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css"), "utf8");

  assert.match(workloadJava, /add\(headControls,\s*"md-chip-set"/);
  assert.match(workloadJava, /add\(rangeGroup,\s*"md-filter-chip"/);
  assert.match(workloadJava, /add\(sec,\s*"md-chip-set"/);
  assert.match(workloadJava, /add\(mobileFilterBar,\s*"md-filter-chip"/);
  assert.match(carouselJava, /add\(pager,\s*"md-icon-button"/);
  assert.match(carouselJava, /add\(nav,\s*"md-outlined-button"/);
  assert.match(triageJava, /add\(handlingChips,\s*"md-filter-chip"/);
  assert.match(triageJava, /add\(modeBar,\s*"md-filter-chip"/);
  assert.match(triageJava, /add\(headRow,\s*"md-text-button"/);
  assert.match(wizardStepsJs, /createElement\("md-text-button"\)/);
  assert.match(wizardReviewJs, /createElement\(r\.selected \? "md-text-button" : "md-outlined-button"\)/);
  assert.doesNotMatch(mobileCss, /#f59e0b|#d97706|#22c55e|#16a34a/);
});
