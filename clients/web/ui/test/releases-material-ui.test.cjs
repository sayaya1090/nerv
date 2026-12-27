const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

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
