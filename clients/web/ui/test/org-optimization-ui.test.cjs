const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

// CASE-NERV-1559: Organization optimization diagnosis UI/calls moved out of core Seats/Shell into ext-org-analysis plugin.
// Core Inbox keeps org_proposals history, approval, defer/reject, and provisioning.
test("CASE-NERV-1559: core Seats.java and shell omit org-optimization diagnosis UI and dedicated calls", () => {
  const seats = readModuleJava(uiRoot, "seats-ui/src/main/java/dev/sayaya/nerv/seats/Seats.java");
  assert.doesNotMatch(seats, /diagnose-org-opt-btn/);
  assert.doesNotMatch(seats, /diagnoseOrgOptimization/);
  assert.doesNotMatch(seats, /org-opt-propose-btn/);
  assert.match(seats, /diagnose-role-gaps-btn/, "Core judge role-gap diagnosis must be preserved");

  const js = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.js"), "utf8");
  assert.doesNotMatch(js, /\/api\/org-optimization\/diagnose/);
  assert.doesNotMatch(js, /function diagnoseOrgOptimization\(/);
});

test("Inbox.java renders global org_proposals with bound approve/defer/reject actions", () => {
  const inbox = readModuleJava(uiRoot, "inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  for (const key of ["workspace_ids", "repo_id", "archetype_id", "start_dir", "allowed_namespaces", "reference_artifacts", "delegate", "model"]) assert.ok(inbox.includes('"' + key + '"'));
  assert.match(inbox, /org-proposal-spec-grid/);
  assert.match(inbox, /values\(payload,\s*"org_proposals"\)/);
  assert.match(inbox, /can_approve_org_proposals/);
  assert.match(inbox, /data-org-proposal-id/);
  assert.match(inbox, /org-proposal-edit-form/);
  assert.match(inbox, /org-proposal-save-edit-btn/);
  assert.match(inbox, /org-proposal-approve-btn/);
  assert.match(inbox, /org-proposal-defer-btn/);
  assert.match(inbox, /org-proposal-reject-btn/);
  assert.match(inbox, /expected_version/);
  assert.match(inbox, /expected_config_hash/);
  assert.match(inbox, /Host\.decideOrgProposal/);
});

test("console.js and console.css preserve core org proposal endpoints and Inbox card styles", () => {
  const js = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.js"), "utf8");
  const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.css"), "utf8");
  assert.match(js, /\/api\/org-optimization\/proposals/);
  assert.match(css, /\.org-opt-alts\s*\{/);
  assert.match(css, /\.org-role-delta\s*\{/);
});
