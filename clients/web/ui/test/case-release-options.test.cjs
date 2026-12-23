const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function readText(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CaseCreateForm exposes target release dropdown and auto-merge checkbox', () => {
  const formSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  assert.match(formSrc, /id = "new-case-target-release"/);
  assert.match(formSrc, /id = "new-case-auto-merge"/);
  assert.match(formSrc, /values\(payload, "active_releases"\)/);
  assert.match(formSrc, /Host\.createCase\([^\n]+fieldValue\(targetReleaseSelect\)\.trim\(\), autoMergeCb\.checked\)/);
});

test('CaseDetailPanel renders target release badge, auto-merge badge, and inline options editor', () => {
  const detailSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  assert.match(detailSrc, /id = "case-target-release-badge"/);
  assert.match(detailSrc, /id = "case-auto-merge-badge"/);
  assert.match(detailSrc, /id = "case-release-options-box"/);
  assert.match(detailSrc, /id = "case-target-release-select"/);
  assert.match(detailSrc, /id = "case-auto-merge-checkbox"/);
  assert.match(detailSrc, /Host\.updateCaseReleaseOptions\(/);
});

test('Host bridge and shell-ui wire target_release_id, auto_merge_on_verify, and updateCaseReleaseOptions', () => {
  const hostSrc = readText('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  assert.match(hostSrc, /createCase\([^)]*String targetReleaseId, boolean autoMergeOnVerify\)/);
  assert.match(hostSrc, /updateCaseReleaseOptions\(String caseId, String targetReleaseId, boolean autoMergeOnVerify\)/);

  const consoleJs = readText('shell-ui/src/main/webapp/console.js');
  assert.match(consoleJs, /target_release_id:\s*cleanTargetRel/);
  assert.match(consoleJs, /auto_merge_on_verify:\s*true/);
  assert.match(consoleJs, /function updateCaseReleaseOptions\(/);
  assert.match(consoleJs, /\/release-options/);
});

test('cases-ui and shell-ui i18n bundles define symmetric release-option keys in KO and EN', () => {
  const casesKo = JSON.parse(readText('cases-ui/src/main/i18n/language.ko.json'));
  const casesEn = JSON.parse(readText('cases-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'cases.targetReleaseLabel',
    'cases.targetReleaseNone',
    'cases.autoMergeOnVerifyLabel',
    'cases.autoMergeOnVerifyHint',
    'cases.targetReleaseBadge',
    'cases.autoMergeEnabledBadge',
    'cases.releaseOptionsSave',
  ]) {
    assert.ok(casesKo[key], `missing ko key: ${key}`);
    assert.ok(casesEn[key], `missing en key: ${key}`);
  }

  const shellKo = JSON.parse(readText('shell-ui/src/main/i18n/language.ko.json'));
  const shellEn = JSON.parse(readText('shell-ui/src/main/i18n/language.en.json'));
  assert.ok(shellKo['shell.done.case_release_options_updated']);
  assert.ok(shellEn['shell.done.case_release_options_updated']);
});
