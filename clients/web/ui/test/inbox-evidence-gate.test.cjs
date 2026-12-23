const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('Inbox opens high-risk evidence-gate by default, keeps approval enabled, and auto-mints evtok on click', () => {
  const src = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");

  // 1. Evidence gate defaults to open unless explicitly collapsed by the operator.
  assert.match(src, /boolean defaultOpen = !(?:host\.)?collapsedEvidenceGates\.contains\(cardKey\);/);
  assert.match(src, /if \(defaultOpen\) evGate\.open = true;/);
  assert.match(src, /evGate\.className = "doc-reader evidence-gate";/);

  // 2. High-risk approval buttons are NOT disabled on initial render.
  assert.doesNotMatch(src, /if \(!tokenReady\[0\]\)\s*\{\s*btn\.setAttribute\("disabled", ""\);/);

  // 3. Clicking high-risk approval auto-mints evidence_token and opens confirm dialog with evidence summary.
  assert.match(src, /String confirmLabel = buildHighRiskConfirmLabel\(label, str\(row, "ref_id"\), evItems\);/);
  assert.match(src, /requestTokenAndThen\.accept\(openConfirm\);/);
  assert.match(src, /Host\.inspectEvidence\(caseId, id, tok -> \{/);
  assert.match(src, /reissueBtn\.className = "reissue-token";/);
});
