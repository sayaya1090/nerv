"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

test("CASE-NERV-709: /inbox renders type filter chips (all/case_propose/deploy_approve/handoff/protected_paths/other) and batch triage toolbar", () => {
  const inboxJava = read("inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  const cardJava = read("inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java");
  const hostJava = read("nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  const cssPart = read("shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css");

  assert.match(inboxJava, /bar\.id = "inbox-triage-toolbar";/);
  assert.match(inboxJava, /add\(chipSet, "md-filter-chip", ""\)/);
  for (const key of ["all", "case_propose", "deploy_approve", "handoff", "protected_paths", "other"]) {
    assert.ok(inboxJava.includes(`"${key}"`), `Inbox.java must handle filter category ${key}`);
  }
  assert.match(inboxJava, /approveBtn\.id = "inbox-batch-approve-btn";/);
  assert.match(inboxJava, /deferBtn\.id = "inbox-batch-defer-btn";/);
  assert.match(inboxJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.resolveBatch\(payloadJson, "approve"\)/);
  assert.match(inboxJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.resolveBatch\(payloadJson, "defer"\)/);

  assert.match(cardJava, /if \(!compactDrawer && isBatchApproveEligible\(row\)\)/, "only low-risk eligible cards on /inbox page get batch checkboxes");
  assert.match(cardJava, /selWrap\.className = "inbox-batch-select";/);
  assert.match(hostJava, /public static native void resolveBatch\(String itemsJson, String mode\);/);
  assert.match(cssPart, /\.inbox-triage-toolbar\s*\{/);
  assert.match(cssPart, /\.inbox-batch-bar\s*\{/);
});

test("CASE-NERV-709: high-risk and restricted decision kinds are blocked from batch approval in both Java and shell-ui", () => {
  const inboxJava = read("inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  const actionsJs = read("shell-ui/src/main/webapp/js/09-manager-actions.js");
  const bootJs = read("shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const consoleJs = read("shell-ui/src/main/webapp/console.js");

  for (const [kind, enumConst] of [
    ["declassify", "DecisionKind.DECLASSIFY"],
    ["deploy_approve", "DecisionKind.DEPLOY_APPROVE"],
    ["protected_paths", "DecisionKind.PROTECTED_PATHS"],
  ]) {
    assert.ok(
      inboxJava.includes(enumConst) || inboxJava.includes(`case "${kind}":`),
      `Inbox.java must block ${kind} from batch approve`
    );
    assert.ok(actionsJs.includes(`"${kind}"`), `09-manager-actions.js must block ${kind} from batch approve`);
  }
  assert.match(inboxJava, /if \(RiskTier\.HIGH\.matches\(riskTier\)\) return false;/);
  assert.match(bootJs, /\bresolveBatch\b/);
  assert.ok(consoleJs.includes("async function resolveBatch("));

  // Behavioral check of shell-ui's isBatchApproveAllowedItem guard
  const start = actionsJs.indexOf("  const BATCH_APPROVE_BLOCKED_KINDS = new Set([");
  const end = actionsJs.indexOf("  async function resolveBatch(", start);
  assert.ok(start >= 0 && end > start, "batch guard helpers not found in 09-manager-actions.js");
  const enumsStart = consoleJs.indexOf("  const NERV_ENUMS = ");
  const enumsEnd = consoleJs.indexOf("  });", enumsStart);
  assert.ok(enumsStart >= 0 && enumsEnd > enumsStart, "NERV_ENUMS not found in console.js");
  const guardFn = new Function(consoleJs.slice(enumsStart, enumsEnd + 5) + "\n" + actionsJs.slice(start, end) + "\nreturn isBatchApproveAllowedItem;")();

  assert.equal(guardFn({ kind: "case_propose", risk_tier: "low" }), true, "low-risk case_propose must be batch-eligible");
  assert.equal(guardFn({ kind: "case_propose", risk_tier: "medium" }), true, "medium-risk non-restricted decision must be batch-eligible");
  assert.equal(guardFn({ kind: "case_propose", risk_tier: "high" }), false, "high risk_tier must be blocked from batch approve");
  assert.equal(guardFn({ kind: "declassify", risk_tier: "low" }), false, "declassify must be blocked even if risk_tier is low");
  assert.equal(guardFn({ kind: "deploy_approve", risk_tier: "medium" }), false, "deploy_approve must be blocked from batch approve");
  assert.equal(guardFn({ kind: "protected_paths", risk_tier: "low" }), false, "protected_paths must be blocked from batch approve");
});

test("CASE-NERV-833: resolveBatch chains next_snapshot_token across sequential resolves and retries once on 409", () => {
  const actionsJs = read("shell-ui/src/main/webapp/js/09-manager-actions.js");
  const coreJs = read("shell-ui/src/main/webapp/js/00-core-api-cache.js");
  assert.match(coreJs, /err\.snapshot_token\s*=\s*body\.snapshot_token\s*\|\|\s*""/);
  assert.match(actionsJs, /res\?\.next_snapshot_token\s*\|\|\s*res\?\.snapshot_token/);
  assert.match(actionsJs, /err\.status === 409/);
  assert.match(actionsJs, /refreshInboxSnapshot/);
});
