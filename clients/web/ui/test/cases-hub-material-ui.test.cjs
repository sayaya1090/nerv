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
  const hub = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/Hub.java"), "utf8");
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
