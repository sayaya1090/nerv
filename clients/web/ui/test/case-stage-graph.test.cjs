'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1507: CaseStageGraph renders readable vertical timeline, highlights current/failed steps, groups handoffs, preserves editor & SVG disclosure', () => {
  const java = fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseStageGraph.java'), 'utf8');
  assert.match(java, /"CASE PROGRESS GRAPH"/);
  assert.match(java, /case-stage-timeline/);
  assert.match(java, /aria-current", "step"/);
  assert.match(java, /is-compact/);
  assert.match(java, /case-stage-handoff-card/);
  assert.match(java, /case-stage-svg-disclosure/);
  assert.match(java, /details\.className|editor\.className = "case-steps-editor"/);
  assert.match(java, /#case-steps-textarea|ta\.id = "case-steps-textarea"/);
  assert.match(java, /save-case-steps-btn/);

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/32-cases-detail-and-projects.css'), 'utf8');
  assert.match(css, /\.case-stage-timeline\s*\{/);
  assert.match(css, /\.case-stage-step\.is-current \.case-stage-body\s*\{/);
  assert.match(css, /\.case-stage-step\.is-compact \.case-stage-body\s*\{/);
  assert.match(css, /\.case-stage-handoffs\s*\{/);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'cases-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['cases.stageProgressCount', 'cases.stageStepDetails', 'cases.stageGraphSvgToggle', 'cases.stageHandoffOpen']) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }
});
