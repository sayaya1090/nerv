const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.css defines card enter/leave/update/FLIP animations with prefers-reduced-motion guard', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /@keyframes nerv-card-enter\s*\{/);
  assert.match(css, /@keyframes nerv-card-leave\s*\{/);
  assert.match(css, /@keyframes nerv-card-update-pulse\s*\{/);
  assert.match(css, /\.nerv-card-entering\s*\{[^}]*nerv-card-enter/);
  assert.match(css, /\.nerv-card-leaving-ghost\s*\{[^}]*position:\s*fixed;/);
  assert.match(css, /\.nerv-card-leaving\s*\{[^}]*nerv-card-leave/);
  assert.match(css, /\.nerv-card-updated\s*\{[^}]*nerv-card-update-pulse/);
  assert.match(css, /\.nerv-card-flip\s*\{[^}]*transition:\s*transform 240ms/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.nerv-card-entering,[\s\S]*?\.nerv-card-flip/);
});

test('console.js and View.java wire panel enter/leave/updated lifecycle and Kanban FLIP transitions', () => {
  const js = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'),
    'utf8'
  );
  assert.match(js, /livePanelMotion = panels\.size > 0 && !isReducedMotion\(\)/);
  assert.match(js, /cancelLeavingPanel\(key\)/);
  assert.match(js, /ghost\.className = "nerv-card-leaving-ghost nerv-card-leaving"/);
  assert.match(js, /ghost\.inert = true;/);
  assert.match(js, /function stripGhostIdentity\(root\)/);
  assert.match(js, /name === "id" \|\| name === "name" \|\| name\.startsWith\("data-"\)/);
  assert.match(js, /stripGhostIdentity\(clone\);/);
  assert.match(js, /document\.body\.append\(ghost\)/);
  assert.match(js, /applyTransientClass\(el, "nerv-card-entering", 220\)/);
  assert.match(js, /applyTransientClass\(el, "nerv-card-updated", 650\)/);
  assert.match(js, /el\.classList\.add\("nerv-card-flip"\)/);

  const viewJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'),
    'utf8'
  );
  assert.match(viewJava, /mounted\.setAttribute\("data-panel-key", key\)/);
  assert.match(viewJava, /c\.setAttribute\("data-card-id", id\)/);
});

test('CASE-NERV-624: empty-state motion and Kanban/SquadMatrix card transitions are wired without unchanged-refresh flicker', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /@keyframes nerv-empty-enter\s*\{/);
  assert.match(css, /\.nerv-empty-entering\s*\{[^}]*nerv-empty-enter/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.nerv-empty-entering/);

  const viewJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'),
    'utf8'
  );
  assert.match(viewJava, /emptyEl\.className = "lane-empty nerv-empty-entering"/);

  const taskKanbanJava = fs.readFileSync(
    path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseAdvancedOpsPanel.java'),
    'utf8'
  );
  assert.match(taskKanbanJava, /lastTaskLanes/);
  assert.match(taskKanbanJava, /lastTaskLaneCounts/);
  assert.match(taskKanbanJava, /item\.classList\.add\("nerv-card-entering"\)/);
  assert.match(taskKanbanJava, /emptyEl\.classList\.add\("nerv-empty-entering"\)/);

  const milestoneKanbanJava = fs.readFileSync(
    path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java'),
    'utf8'
  );
  assert.match(milestoneKanbanJava, /card\.classList\.add\("nerv-card-flip"\)/);
  assert.match(milestoneKanbanJava, /card\.classList\.add\("nerv-card-entering"\)/);
  assert.match(milestoneKanbanJava, /el\.classList\.add\("nerv-card-leaving"\)/);

  const squadMatrixJava = fs.readFileSync(
    path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/SquadMatrix.java'),
    'utf8'
  );
  assert.match(squadMatrixJava, /lastCellSignatures/);
  assert.match(squadMatrixJava, /pill\.classList\.add\("nerv-card-entering"\)/);
  assert.match(squadMatrixJava, /idle\.classList\.add\("nerv-empty-entering"\)/);
});
