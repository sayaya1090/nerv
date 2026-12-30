"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const RELEASES_DIR = path.resolve(__dirname, "../releases-ui/src/main/java/dev/sayaya/nerv/releases");
const I18N_DIR = path.resolve(__dirname, "../releases-ui/src/main/i18n");
const CSS_PATH = path.resolve(__dirname, "../shell-ui/src/main/webapp/css/30-releases.css");

const bmPanel = fs.readFileSync(path.join(RELEASES_DIR, "ReleaseBackmergePanel.java"), "utf8");
const detailCard = fs.readFileSync(path.join(RELEASES_DIR, "ReleaseDetailCard.java"), "utf8");
const scopeBar = fs.readFileSync(path.join(RELEASES_DIR, "ReleaseScopeBar.java"), "utf8");
const releasesJava = fs.readFileSync(path.join(RELEASES_DIR, "Releases.java"), "utf8");
const css = fs.readFileSync(CSS_PATH, "utf8");
const ko = JSON.parse(fs.readFileSync(path.join(I18N_DIR, "language.ko.json"), "utf8"));
const en = JSON.parse(fs.readFileSync(path.join(I18N_DIR, "language.en.json"), "utf8"));

test("CASE-NERV-1339: back-merge action, countdown and feedback labels exist in both languages", () => {
  for (const name of ["observe", "retryAction", "observing", "retrying", "remaining", "manual",
    "cooldown", "contacting", "due", "rateLimit", "stale", "actionError", "retried", "checked"]) {
    const key = "releases.backMerge." + name;
    assert.ok(ko[key] && en[key], key);
    assert.ok(bmPanel.includes('"' + key + '"'), key);
    if (name === "remaining" || name === "cooldown") {
      for (const labels of [ko, en]) assert.match(labels[key], /\{0\}/, key);
    }
  }
  assert.equal(ko["releases.backMerge.observe"], "지금 상태 확인");
  assert.equal(ko["releases.backMerge.retryAction"], "역병합 재시도");
});

test("CASE-NERV-1182: ReleaseBackmergePanel maps all 8 statuses including ci_running and exposes tracking controls", () => {
  for (const status of ["checking", "waiting", "ci_running", "resolving", "retry", "blocked", "merged", "skipped"]) {
    assert.match(bmPanel, new RegExp(`case "${status}"`), `missing status case: ${status}`);
  }
  assert.match(bmPanel, /rel-backmerge-panel/);
  assert.match(bmPanel, /rel-bm-stepper/);
  assert.match(bmPanel, /rel-bm-reason/);
  assert.match(bmPanel, /rel-bm-next-action/);
  assert.match(bmPanel, /rel-backmerge-history/);
  assert.match(bmPanel, /rel-backmerge-included-mismatch/);
  assert.match(bmPanel, /appendCopyChip/);
  assert.match(bmPanel, /role", "alert"/);
  assert.match(bmPanel, /appendExternalLinkChip\([\s\S]*?"pr"\);/);
  assert.match(bmPanel, /appendExternalLinkChip\([\s\S]*?"ci"\);/);
  assert.match(bmPanel, /appendExternalLinkChip\([\s\S]*?"workflow"\);/);
  assert.match(bmPanel, /data-bm-link", "case"/);
});

test("CASE-NERV-1182: back_merging visibility is wired in Releases, ReleaseScopeBar, and ReleaseDetailCard", () => {
  assert.match(releasesJava, /case "back_merging":/);
  assert.match(scopeBar, /"back_merging"\.equals\(state\)/);
  assert.match(scopeBar, /data-state", "back_merging"/);
  assert.match(detailCard, /ReleaseBackmergePanel\.appendLineageNode/);
  assert.match(detailCard, /ReleaseBackmergePanel\.render\(c, row, relState == ReleaseState\.BACK_MERGING\)/);
  assert.doesNotMatch(detailCard, /private static void renderMergeStatus/);
  assert.doesNotMatch(detailCard, /private static void actionGate/);
});

test("CASE-NERV-1182: KO/EN i18n keys are symmetric and 30-releases.css styles back-merge panel with MD3 tokens", () => {
  const keys = [
    "releases.backMerge.inProgress",
    "releases.backMerge.ciRunning",
    "releases.backMerge.skippedLabel",
    "releases.backMerge.attempt",
    "releases.backMerge.nextRetry",
    "releases.backMerge.prLink",
    "releases.backMerge.ciLink",
    "releases.backMerge.workflowLink",
    "releases.backMerge.caseLink",
    "releases.backMerge.reasonLabel",
    "releases.backMerge.nextActionLabel",
    "releases.backMerge.headSha",
    "releases.backMerge.baseSha",
    "releases.backMerge.historySummary",
    "releases.backMerge.includedMismatchSummary",
    "releases.backMerge.stepPrepare",
    "releases.backMerge.stepCi",
    "releases.backMerge.stepResolve",
    "releases.backMerge.stepMerged",
    "releases.backMerge.stepperAria"
  ];
  for (const k of keys) {
    assert.ok(typeof ko[k] === "string" && ko[k].length > 0, `missing ko key: ${k}`);
    assert.ok(typeof en[k] === "string" && en[k].length > 0, `missing en key: ${k}`);
  }
  assert.match(css, /\.rel-backmerge-panel\s*\{/);
  assert.match(css, /\.rel-bm-stepper\s*\{/);
  assert.match(css, /\.rel-backmerge-history/);
  assert.match(css, /\.rel-backmerge-included-mismatch/);
  assert.match(css, /prefers-reduced-motion:\s*reduce/);
});

test("CASE-NERV-1340: release plan, project editor and saved policy expose the verification boundary", () => {
  const form = fs.readFileSync(path.join(RELEASES_DIR, "ReleaseStageForm.java"), "utf8");
  const plan = fs.readFileSync(path.join(RELEASES_DIR, "ReleasePlanForm.java"), "utf8");
  assert.match(form, /verification.isEmpty\(\) \? "github" : verification/);
  assert.match(form, /backFields.put\("back_merge_verification", verificationSelect\)/);
  assert.match(plan, /verificationSummary\(snapshotPolicy == null \? selectedProj : snapshotPolicy\)/);
  assert.match(bmPanel, /verificationSummary\(policy\)/);
  for (const labels of [ko, en]) {
    assert.ok(labels["releases.bm.github"]);
    assert.ok(labels["releases.bm.nerv"]);
    assert.match(labels["releases.bm.warning"], /강제 push|force pushes/);
    assert.match(labels["releases.bm.warning"], /수동 병합|manual merges/);
    assert.match(labels["releases.bm.dependencies"], /BACK_MERGE_TOKEN/);
  }
});
