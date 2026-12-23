'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('Cases.java distinguishes auto_pr and assessment outputs from agent execution turns', () => {
  const src = readModuleJava(uiRoot, "cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java");
  for (const token of [
    '"auto_pr".equals(mode)',
    '"assessment".equals(mode)',
    'item.setAttribute("data-output-kind"',
    'Labels.t("cases.autoPrActor"',
    'Labels.t("cases.autoPrBadge"',
    'Labels.t("cases.assessmentActor"',
    'Labels.t("cases.assessmentBadge"',
    'if (!isAutoPR && !isAssessment)'
  ]) {
    assert.ok(src.includes(token), `Cases.java must include ${token}`);
  }
});

test('console.css styles auto_pr and assessment output items distinctly', () => {
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.agent-output-item\[data-output-kind="auto_pr"\]/);
  assert.match(css, /\.agent-output-item\[data-output-kind="assessment"\]/);
});
