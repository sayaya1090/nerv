'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-1601: ReleasePRAndCIPanel filters incomplete/unknown cases, honors explicit case_completed:false, and avoids false all-merged badge', () => {
  const panel = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePRAndCIPanel.java');
  const card = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');

  assert.ok(panel.includes('static boolean isPRCaseCompleted(JSONObject pr, Map<String, JSONObject> caseById)'),
    'ReleasePRAndCIPanel must define isPRCaseCompleted helper');
  assert.ok(panel.includes('pr.containsKey("case_completed")') && panel.includes('isBoolean().booleanValue()'),
    'explicit server case_completed boolean must take precedence over stale UI case list');
  assert.ok(panel.includes('bool(c, "aborted")') && panel.includes('"verified".equals(st) || "closed".equals(st)'),
    'fallback must reuse canonical completed judgment (!aborted && (verified || closed))');
  assert.ok(panel.includes('if (visiblePRs.isEmpty())') && panel.includes('releases.prNoCompletedTargets') && panel.includes('release-pr-empty-note'),
    'empty visible PR list must not be mislabeled as all merged');
  assert.ok(panel.includes('visibleOpenCount > 0 && visibleConflictCount == 0'),
    'batch merge button must match visible completed PR counts only');
  assert.ok(card.includes('prAndCIPanel.renderReleasePRGate(root(), relId, state, canManage, prReport, cases)'),
    'ReleaseDetailCard must pass cases into renderReleasePRGate');
  assert.ok(card.includes('prCaseStatesSig.toString()'),
    'ReleaseDetailCard must include PR case state signature in panelAt deps so transitions re-render');
});

test('CASE-NERV-1601: rel-pr-case-link has default underline in source and assembled console.css within budget and symmetric KO/EN i18n', () => {
  const srcCss = read('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const coreCss = read('shell-ui/src/main/webapp/console.css');

  const ruleRe = /a\.nerv-entity-link\.rel-pr-case-link\s*\{[^}]*text-decoration:\s*underline;[^}]*\}/;
  assert.match(srcCss, ruleRe, '01b-base-controls.css must set default text-decoration: underline on a.nerv-entity-link.rel-pr-case-link');
  assert.match(coreCss, ruleRe, 'assembled console.css must include default underline on a.nerv-entity-link.rel-pr-case-link');
  assert.doesNotMatch(srcCss, /a\.nerv-entity-link\.rel-pr-case-link\s*\{[^}]*text-decoration:\s*none/,
    '01b-base-controls.css must not suppress underline on a.nerv-entity-link.rel-pr-case-link');
  assert.ok(Buffer.byteLength(coreCss, 'utf8') <= 400000,
    `console.css must stay <= 400,000B (#1596 budget), got ${Buffer.byteLength(coreCss, 'utf8')}B`);

  const ko = JSON.parse(read('releases-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('releases-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'releases.prCompletedMerged',
    'releases.prHiddenIncompleteCount',
    'releases.prIncompleteHiddenHint',
    'releases.prNoCompletedTargets',
  ]) {
    assert.ok(typeof ko[key] === 'string' && ko[key].length > 0, `missing ko key ${key}`);
    assert.ok(typeof en[key] === 'string' && en[key].length > 0, `missing en key ${key}`);
  }
});
