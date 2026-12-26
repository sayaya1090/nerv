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
  const wsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/10-workspace-projects.js"), "utf8");

  assert.match(indexHtml, /<md-outlined-select id="active-workspace"/);
  assert.match(coreJs, /createElement\("md-select-option"\)/);
  assert.match(authJs, /createElement\("md-outlined-select"\)/);
  assert.match(authJs, /\$\("keep-secret"\)\.selected/);
  assert.match(wsJs, /add\(searchWrap,\s*"md-outlined-text-field"/);
  assert.match(wsJs, /add\(row,\s*"md-outlined-select"/);
  assert.match(wsJs, /add\(row,\s*"md-outlined-text-field"/);
});

test("CASE-NERV-856: workload matrix, carousel, issue triage, and setup wizard use MD3 chips/buttons and semantic color tokens", () => {
  const workloadJava = fs.readFileSync(path.join(uiRoot, "agents-ui/src/main/java/dev/sayaya/nerv/agents/AgentsWorkloadMatrix.java"), "utf8");
  const carouselJava = fs.readFileSync(path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java"), "utf8");
  const triageJava = fs.readFileSync(path.join(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/IssueTriagePanel.java"), "utf8");
  const wizardStepsJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/25-setup-wizard-steps.js"), "utf8");
  const wizardReviewJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/26-setup-wizard-review.js"), "utf8");
  const mobileCss = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css"), "utf8");

  assert.match(workloadJava, /add\(head,\s*"md-chip-set"/);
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
