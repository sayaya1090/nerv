const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readAllConsoleCss } = require("./read-all-css.cjs");

const uiRoot = path.resolve(__dirname, '..');

function readText(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CaseCreateForm exposes target release dropdown and MD3 md-switch auto-merge toggle in a unified group', () => {
  const formSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  assert.match(formSrc, /className = "case-release-options-group form-span-full"/);
  assert.match(formSrc, /id = "new-case-target-release"/);
  assert.match(formSrc, /add\(autoMergeWrap, "md-switch", ""\)/);
  assert.match(formSrc, /id = "new-case-auto-merge"/);
  assert.match(formSrc, /autoMergeSwitch\.setAttribute\("icons", ""\)/);
  assert.doesNotMatch(formSrc, /type = "checkbox"/, 'CaseCreateForm must not use native checkbox');
  assert.match(formSrc, /values\(payload, "active_releases"\)/);
  assert.match(formSrc, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.createCase\([^\n]+chosenRel, !chosenRel\.isEmpty\(\) && isSwitchSelected\(autoMergeSwitch\)\)/);
});

test('CaseDetailPanel renders target release badge, auto-merge badge, and inline MD3 md-switch options editor', () => {
  const detailSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java') + '\n' + readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java');
  assert.match(detailSrc, /id = "case-target-release-badge"/);
  assert.match(detailSrc, /id = "case-auto-merge-badge"/);
  assert.match(detailSrc, /id = "case-release-options-box"/);
  assert.match(detailSrc, /id = "case-target-release-select"/);
  assert.match(detailSrc, /add\(amWrap, "md-switch", ""\)/);
  assert.match(detailSrc, /id = "case-auto-merge-checkbox"/);
  assert.match(detailSrc, /amSwitch\.setAttribute\("icons", ""\)/);
  assert.doesNotMatch(detailSrc, /type = "checkbox"/, 'CaseDetailPanel must not use native checkbox');
  assert.match(detailSrc, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.updateCaseReleaseOptions\(/);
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

test('CASE-NERV-537: auto-merge switch is disabled and guarded when target release is unassigned across create, detail, and inbox forms', () => {
  const createSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  const detailSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java') + '\n' + readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java');
  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java') + '\n' + readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');
  const css = readText('shell-ui/src/main/webapp/css/01b-base-controls.css');

  const rxBindingsSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java');
  assert.match(rxBindingsSrc, /if \(!hasRel\)\s*\{\s*if \(Boolean\.TRUE\.equals\(autoMerge\$\.getValue\(\)\)\) autoMerge\$\.next\(false\);\s*setSelected\(autoMergeSwitch, false\);/, 'clearing the release resets both the model and switch');
  assert.match(rxBindingsSrc, /autoMergeSwitch\.setAttribute\("disabled", ""\)/);
  assert.match(createSrc, /RxBindings\.bindReleaseAutoMergeGuard\(\s*targetReleaseSelect, autoMergeSwitch/, 'CaseCreateForm must guard auto-merge switch on target release selection');
  assert.match(createSrc, /cases\.autoMergeRequiresReleaseHint/);

  assert.match(detailSrc, /RxBindings\.bindReleaseAutoMergeGuard\(\s*relSelect, amSwitch/, 'CaseDetailPanel must guard auto-merge switch on target release selection');
  assert.match(detailSrc, /!chosenRel\.isEmpty\(\) && CaseCreateForm\.isSwitchSelected\(amSwitch\)/);

  assert.match(inboxSrc, /RxBindings\.bindReleaseAutoMergeGuard\(\s*relSel, autoMergeSwitch/, 'InboxDecisionCard must guard auto-merge switch on target release selection');
  assert.match(inboxSrc, /inbox\.caseProp\.autoMergeRequiresReleaseHint/);

  assert.match(css, /\.case-auto-merge-toggle\.is-disabled\s*\{[^}]*cursor:\s*not-allowed;/s);

  const casesKo = JSON.parse(readText('cases-ui/src/main/i18n/language.ko.json'));
  const casesEn = JSON.parse(readText('cases-ui/src/main/i18n/language.en.json'));
  assert.ok(casesKo['cases.autoMergeRequiresReleaseHint'] && casesEn['cases.autoMergeRequiresReleaseHint']);

  const inboxKo = JSON.parse(readText('inbox-ui/src/main/i18n/language.ko.json'));
  const inboxEn = JSON.parse(readText('inbox-ui/src/main/i18n/language.en.json'));
  assert.ok(inboxKo['inbox.caseProp.autoMergeRequiresReleaseHint'] && inboxEn['inbox.caseProp.autoMergeRequiresReleaseHint']);
});

test('CASE-NERV-561: auto-merge toggle hides redundant enabled subtitle and wraps disabled hint without right-edge clipping', () => {
  const createSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java') + '\n' + readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');
  const css = readText('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const consoleCss = readAllConsoleCss(path.resolve(__dirname, '..'));

  const rxBindingsSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java');
  assert.doesNotMatch(createSrc, /cases\.autoMergeOnVerifyHint/, 'CaseCreateForm must not show redundant enabled auto-merge subtitle');
  assert.match(rxBindingsSrc, /autoMergeHint\.setAttribute\("hidden", ""\);/, 'RxBindings.bindReleaseAutoMergeGuard must hide autoMergeHint when target release is selected');
  assert.doesNotMatch(inboxSrc, /inbox\.caseProp\.autoMergeHint/, 'InboxDecisionCard must not show redundant enabled auto-merge subtitle');

  assert.match(css, /\.case-auto-merge-copy small\s*\{[^}]*white-space:\s*normal;[^}]*overflow-wrap:\s*anywhere;/s);
  assert.match(css, /\.case-auto-merge-toggle\s*\{[^}]*min-width:\s*0;[^}]*max-width:\s*100%;/s);
  assert.ok(consoleCss.includes('.case-auto-merge-copy small[hidden]'), 'assembled console.css must include hidden hint rule');
});

test('CASE-NERV-583: defaults to earliest active release and enables auto-merge ON when release is assigned', () => {
  const createSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java') + '\n' + readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');

  const rxBindingsSrc = readText('ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java');
  // 1. Shared RxBindings.bindReleaseAutoMergeGuard turns auto-merge ON on empty -> assigned transition
  assert.match(rxBindingsSrc, /if \(prevRel\[0\]\.isEmpty\(\) && !nextRel\.isEmpty\(\)\) autoMerge\$\.next\(true\);/);

  // 2. CaseCreateForm defaults to first active release + auto-merge ON
  assert.match(createSrc, /String firstActiveReleaseId = "";/);
  assert.match(createSrc, /appendSelectOption\(targetReleaseSelect, rid, label, rid\.equals\(firstActiveReleaseId\)\);/);
  assert.match(createSrc, /BehaviorSubject<Boolean> autoMerge\$ = BehaviorSubject\.behavior\(!firstActiveReleaseId\.isEmpty\(\)\);/);

  // 3. InboxDecisionCard / InboxProposalEditor uses server proposal_drafts defaults (or firstActiveRelId fallback) + auto-merge ON and submits defaults on approve
  assert.match(inboxSrc, /base\.defaultRelease = !base\.origRelease(?:\.trim\(\))?\.isEmpty\(\)\s*\?\s*base\.origRelease(?:\.trim\(\))?\s*:\s*firstActiveRelId;/s);
  assert.match(inboxSrc, /base\.defaultAutoMerge = !base\.defaultRelease\.isEmpty\(\)\s*&&\s*\(base\.origRelease(?:\.trim\(\))?\.isEmpty\(\) \|\| base\.origAutoMerge\);/s);
  assert.match(inboxSrc, /String rel = \(host\.draftProposalReleases\.containsKey\(cardKey\)\s*\?\s*host\.draftProposalReleases\.get\(cardKey\)\s*:\s*base\.defaultRelease\)\.trim\(\);/s);
});

test('CASE-NERV-593: syncs md-outlined-select initial value before auto-merge guard and renders release/auto-merge summary chips in inbox', () => {
  const createSrc = readText('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseCreateForm.java');
  const inboxSrc = readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java') + '\n' + readText('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxProposalEditor.java');
  const css = readText('shell-ui/src/main/webapp/css/01-shell-layout.css') + '\n' + readText('shell-ui/src/main/webapp/css/01b-base-controls.css');
  const consoleCss = readAllConsoleCss(path.resolve(__dirname, '..'));

  // 1. Both forms must call setFieldValue on the target release select before running initial auto-merge guard
  assert.match(createSrc, /setFieldValue\(targetReleaseSelect, firstActiveReleaseId\);/);
  assert.match(inboxSrc, /setFieldValue\(relSel, curRelease\);/);

  // 2. InboxDecisionCard replaces generic '수정됨' badge with real release/auto-merge summary chips (omitting goal)
  assert.doesNotMatch(inboxSrc, /inbox\.caseProp\.editedBadge/, 'InboxDecisionCard must not render generic editedBadge');
  assert.match(inboxSrc, /className = "case-proposal-summary"/);
  assert.match(inboxSrc, /inbox\.caseProp\.summaryAutoMergeOn/);
  assert.match(inboxSrc, /inbox\.caseProp\.summaryAutoMergeOff/);
  assert.match(inboxSrc, /inbox\.caseProp\.summaryReleaseNone/);

  // 3. CSS supports 2-row left-aligned wrapping summary chips with readable typography (CASE-NERV-677)
  assert.match(css, /\.case-proposal-summary\s*\{[^}]*flex-wrap:\s*wrap;/s);
  assert.match(css, /\.case-proposal-summary\s*\{[^}]*flex-basis:\s*100%;/s);
  assert.match(css, /\.case-proposal-summary\s*\{[^}]*margin-left:\s*0;/s);
  assert.match(css, /\.case-proposal-summary\s*\{[^}]*justify-content:\s*flex-start;/s);
  assert.match(css, /\.case-proposal-summary-chip\s*\{[^}]*font-size:\s*var\(--md-sys-typescale-body-small-size\);/s);
  assert.match(css, /\.case-proposal-summary-chip\s*\{[^}]*padding:\s*3px 9px;/s);
  assert.ok(consoleCss.includes('.case-proposal-summary-chip'), 'assembled console.css must include .case-proposal-summary-chip');

  // 4. KO/EN i18n symmetry
  const inboxKo = JSON.parse(readText('inbox-ui/src/main/i18n/language.ko.json'));
  const inboxEn = JSON.parse(readText('inbox-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'inbox.caseProp.summaryReleaseNone',
    'inbox.caseProp.summaryAutoMergeOn',
    'inbox.caseProp.summaryAutoMergeOff',
    'inbox.caseProp.summaryMinutesUnit',
  ]) {
    assert.ok(inboxKo[key], `missing ko key: ${key}`);
    assert.ok(inboxEn[key], `missing en key: ${key}`);
  }
});

test('CASE-NERV-1459: .case-release-options-group and .case-auto-merge-toggle live in core console.css (not projects lazy bundle) with mobile <=720px spacing', () => {
  const coreCss = readText('shell-ui/src/main/webapp/console.css');
  const projectsCss = readText('shell-ui/src/main/webapp/css/50-workspace-projects.css');
  for (const sel of [
    '.case-release-options-group',
    '.case-auto-merge-toggle',
    '.case-auto-merge-toggle.is-active',
    '.case-auto-merge-toggle.is-disabled',
    '.case-auto-merge-toggle.is-compact',
    '.case-auto-merge-lead',
    '.case-auto-merge-copy',
  ]) {
    assert.ok(coreCss.includes(sel), `core console.css must include ${sel} for /inbox and #inbox-drawer cold start`);
    assert.equal(projectsCss.includes(sel), false, `50-workspace-projects.css must not duplicate ${sel}`);
  }
  assert.match(coreCss, /@media \(max-width: 720px\)\s*\{[\s\S]*?\.case-release-options-group\s*\{[^}]*margin-block:\s*4px;[\s\S]*?\.case-auto-merge-toggle\.is-compact\s*\{[^}]*margin-block:\s*2px;/);
});
