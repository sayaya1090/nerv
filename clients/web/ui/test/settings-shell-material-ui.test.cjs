const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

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
  const coreJs = ["00-core-api-cache.js", "01-domain-stores.js", "02-core-panel-engine.js", "05-core-routing-nav.js", "06-mobile-context-and-workspace.js"].map(f => fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js", f), "utf8")).join("\n");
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
  const modalsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/40-modals.js"), "utf8") + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/40b-mermaid-modal.js"), "utf8") + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/41-dock-activity-format.js"), "utf8");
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
  const wizardStepsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/25-setup-wizard-steps.js"), "utf8") + "\n" + fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/25b-setup-wizard-integrations.js"), "utf8");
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
