const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

test("CASE-NERV-307: releases-ui removes deploy_case_id input (#new-rel-deploy-case) and case_id coupling", () => {
  const planForm = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePlanForm.java");
  const releasesJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
  const kanbanJava = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/MilestoneKanban.java");
  const graphJava = read("releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java");
  const wsJs = read("shell-ui/src/main/webapp/js/10-workspace-and-releases.js");

  assert.doesNotMatch(planForm, /new-rel-deploy-case/);
  assert.doesNotMatch(planForm, /deploy_case_id/);
  assert.doesNotMatch(releasesJava, /new-rel-deploy-case/);
  assert.doesNotMatch(releasesJava, /req-deploy-case/);
  assert.match(releasesJava, /Host\.requestReleaseDeploy\(relId, "", fieldValue\(dSha\)\.trim\(\)\)/);
  assert.doesNotMatch(kanbanJava, /releases\.s069/);
  assert.match(kanbanJava, /Host\.requestMilestoneWaive\(relId, msId, "", rsn\)/);
  assert.match(graphJava, /Host\.requestReleaseDeploy\(arId, "", reqSha\)/);
  assert.match(wsJs, /\.\.\.\(cleanCase \? \{case_id: cleanCase\} : \{\}\)/);
});

test("CASE-NERV-307: Inbox.java renders release-scoped deploy_approve and milestone_waive cards without case_id", () => {
  const inboxJava = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");

  assert.match(inboxJava, /String refId = str\(row, "ref_id"\)\.trim\(\)/);
  assert.match(inboxJava, /"deploy_approve"\.equals\(kind\) \|\| "milestone_waive"\.equals\(kind\)/);
  assert.match(inboxJava, /"\?milestone=" \+ URL\.encodeQueryString\(/);
  assert.match(inboxJava, /Host\.go\(relRoute\)/);
});
