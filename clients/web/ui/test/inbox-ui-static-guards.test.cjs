'use strict';

// Consolidated static source/CSS regression guards for /inbox UI.
// Consolidates:
//   - inbox-card-alignment.test.cjs
//   - inbox-context-brief.test.cjs
//   - inbox-evidence-gate.test.cjs

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");
const { readModuleJava } = require('./_java_module_reader.cjs');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-813: InboxDecisionCard emits standardized data-* attributes for cards and options', () => {
  const java = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  assert.match(java, /setAttribute\("data-decision-id"/);
  assert.match(java, /setAttribute\("data-decision-kind"/);
  assert.match(java, /setAttribute\("data-risk-tier"/);
  assert.match(java, /setAttribute\("data-inbox-surface"/);
  assert.match(java, /setAttribute\("data-option-key"/);
  assert.match(java, /setAttribute\("data-option-variant"/);
  assert.match(java, /setAttribute\("data-recommended"/);
});

test('CASE-NERV-784 / CASE-NERV-809 / CASE-NERV-813: inbox-drawer-layout.cjs verifies real Chromium button height, drawer field width, and /inbox narrow-width wrapping', () => {
  const e2e = read('test/inbox-drawer-layout.cjs');
  assert.match(e2e, /getBoundingClientRect\(\)/);
  assert.match(e2e, /getComputedStyle\(el\)/);
  assert.match(e2e, /data-inbox-surface="drawer"/);
  assert.match(e2e, /data-inbox-surface="page"/);
  assert.match(e2e, /desktop-1024-dock-open/);
  assert.match(e2e, /tablet-720/);
  assert.match(e2e, /mobile-375/);
});

test('Inbox renders self-contained decision_contexts brief with release, cases, todos, PRs, and CSS styling', () => {
  const src = readModuleJava(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  assert.match(src, /"decision_contexts"/);
  assert.match(src, /renderDecisionContextBrief\(c, obj\(decisionContextsMap, id\), kind\)/);
  assert.match(src, /brief\.className = "inbox-context-brief";/);
  assert.match(src, /values\(relObj, "stage_summaries"\)/);
  assert.match(src, /values\(relObj, "included_cases"\)/);
  assert.match(src, /values\(ctxObj, "todos"\)/);
  assert.match(src, /values\(ctxObj, "pull_requests"\)/);

  const css = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(css, /\.inbox-context-brief\s*\{/);
  assert.match(css, /\.inbox-ctx-stage-chip\.is-passed\s*\{/);
  assert.match(css, /\.inbox-ctx-path-chip\s*\{/);
});

test('Inbox opens high-risk evidence-gate by default, keeps approval enabled, and auto-mints evtok on click', () => {
  const src = readModuleJava(uiRoot, 'inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java');
  assert.match(src, /boolean defaultOpen = !(?:host\.)?collapsedEvidenceGates\.contains\(cardKey\);/);
  assert.match(src, /if \(defaultOpen\) evGate\.open = true;/);
  assert.match(src, /evGate\.className = "doc-reader evidence-gate";/);
  assert.doesNotMatch(src, /if \(!tokenReady\[0\]\)\s*\{\s*btn\.setAttribute\("disabled", ""\);/);
  assert.match(src, /String confirmLabel = buildHighRiskConfirmLabel\(label, str\(row, "ref_id"\), evItems\);/);
  assert.match(src, /requestTokenAndThen\.accept\(openConfirm\);/);
  assert.match(src, /(Host|RxHost)\.inspectEvidence\(caseId, id/);
  assert.match(src, /reissueBtn\.className = "reissue-token";/);
});
