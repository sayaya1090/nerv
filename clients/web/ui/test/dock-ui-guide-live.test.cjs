"use strict";

const fs = require("fs");
const path = require("path");
const assert = require("assert");

const consolePath = path.resolve(__dirname, "../shell-ui/src/main/webapp/console.js");
const src = fs.readFileSync(consolePath, "utf8");
const start = src.indexOf("  function recordDockGuideKey(key) {");
const end = src.indexOf("  async function executeDockUICommands(", start);
assert(start > 0 && end > start, "dock ui guide live functions not found in console.js");
const snippet = src.slice(start, end);

async function main() {
  const executedBatches = [];
  let workspaceID = "nerv";
  let dockSeatId = "agy";
  let dockPrivateSession = "";
  const dockSessionBySeat = { agy: "ws-nerv-agy" };
  const executedDockGuideKeys = new Set();
  const executedDockGuideCounts = new Map();
  let dockGuideLiveChain = Promise.resolve();
  let currentPath = "/inbox";

  const threads = {
    agy: [
      { role: "assistant", requestId: "req-1", inquiryId: "", pending: true }
    ]
  };
  const getDockMessages = (id) => threads[id] || [];
  const normalizeGuideNavPath = (p) => String(p || "").trim();
  const appPath = () => currentPath;
  const executeDockUICommands = async (cmds) => {
    executedBatches.push(cmds);
  };

  const factory = new Function(
    "getWorkspaceID", "getDockSeatId", "getDockPrivateSession", "dockSessionBySeat",
    "executedDockGuideKeys", "executedDockGuideCounts", "getChain", "setChain",
    "getDockMessages", "normalizeGuideNavPath", "appPath", "executeDockUICommands",
    snippet
      .replace(/\bworkspaceID\b/g, "getWorkspaceID()")
      .replace(/\bdockSeatId\b/g, "getDockSeatId()")
      .replace(/\bdockPrivateSession\b/g, "getDockPrivateSession()")
      .replace(/dockGuideLiveChain = dockGuideLiveChain/g, "setChain(getChain()")
      .replace(/\.catch\(\(\) => \{\}\);/g, ".catch(() => {}));") +
    "\nreturn { receiveDockUIGuide, maybeExecuteDockUICommands };"
  );

  const { receiveDockUIGuide, maybeExecuteDockUICommands } = factory(
    () => workspaceID,
    () => dockSeatId,
    () => dockPrivateSession,
    dockSessionBySeat,
    executedDockGuideKeys,
    executedDockGuideCounts,
    () => dockGuideLiveChain,
    (p) => { dockGuideLiveChain = p; },
    getDockMessages,
    normalizeGuideNavPath,
    appPath,
    executeDockUICommands
  );

  // 1. Live push batch 1 executes immediately while pending.
  const b1 = [{ type: "navigate", path: "/cases" }, { type: "fill", selector: "#new-case-goal", value: "demo" }];
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-1", inquiry_id: "inq-1", guide_seq: 1, commands: b1
  }), true, "batch 1 should execute immediately");

  // 2. Duplicate delivery of batch 1 is ignored.
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-1", inquiry_id: "inq-1", guide_seq: 1, commands: b1
  }), false, "duplicate batch 1 must be ignored");

  // 3. Cross-workspace event is rejected.
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "other", seat_id: "agy", session_id: "ws-other-agy",
    request_id: "req-1", inquiry_id: "inq-1", guide_seq: 2, commands: [{ type: "attention", selector: "#x" }]
  }), false, "other workspace event must be rejected");

  // 4. Final ask response arrives with batch 1 + missed batch 2 -> executes ONLY missed batch 2!
  const b2 = [{ type: "attention", selector: "#submit-new-case", message: "click" }];
  const finalMsg = { requestId: "req-1", inquiryId: "inq-1", uiCommands: [...b1, ...b2] };
  assert.strictEqual(maybeExecuteDockUICommands(finalMsg, "/inbox"), true, "missed batch 2 should execute on final response");

  // 5. Repeat call (e.g. hydrateDockSeatHistory) does nothing.
  assert.strictEqual(maybeExecuteDockUICommands(finalMsg, "/inbox"), false, "repeat call must be deduped");

  await dockGuideLiveChain;
  assert.strictEqual(executedBatches.length, 2, "expected exactly 2 executed batches (live b1 + missed b2)");
  assert.deepStrictEqual(executedBatches[0], b1);
  assert.deepStrictEqual(executedBatches[1], b2);

  // 6. Full live delivery (all commands received over WS) -> final response skips completely!
  threads.agy = [{ role: "assistant", requestId: "req-2", inquiryId: "", pending: true }];
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-2", inquiry_id: "inq-2", guide_seq: 1, commands: b1
  }), true);
  assert.strictEqual(maybeExecuteDockUICommands({ requestId: "req-2", inquiryId: "inq-2", uiCommands: b1 }, "/inbox"), false, "fully live-executed turn must not re-run on final response");

  await dockGuideLiveChain;
  assert.strictEqual(executedBatches.length, 3);

  // 7. Hidden/background tab ignores live guides and does not queue delayed replay.
  global.document = { hidden: true, visibilityState: "hidden" };
  threads.agy = [{ role: "assistant", requestId: "req-bg", inquiryId: "", pending: true }];
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-bg", inquiry_id: "inq-bg", guide_seq: 1, commands: b1
  }), false, "hidden tab must drop live guide without queuing");
  assert.strictEqual(maybeExecuteDockUICommands({ requestId: "req-bg", inquiryId: "inq-bg", uiCommands: b1 }, "/inbox"), false, "hidden tab must not replay dropped guide on final response");

  // 8. Visible tab drops stale events (>60s old).
  global.document = { hidden: false, visibilityState: "visible" };
  threads.agy = [{ role: "assistant", requestId: "req-stale", inquiryId: "", pending: true }];
  const oldTs = new Date(Date.now() - 120000).toISOString();
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-stale", inquiry_id: "inq-stale", guide_seq: 1, ts: oldTs, commands: b1
  }), false, "stale guide event must be ignored");

  // 9. Another tab already claimed the same guide anchor in localStorage -> skipped.
  const store = new Map();
  global.localStorage = {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, String(v)); }
  };
  store.set("nerv.ui_guide.claim.inq-claimed", JSON.stringify({ tabId: "other-tab", ts: Date.now() }));
  threads.agy = [{ role: "assistant", requestId: "req-claimed", inquiryId: "", pending: true }];
  assert.strictEqual(receiveDockUIGuide({
    workspace_id: "nerv", seat_id: "agy", session_id: "ws-nerv-agy",
    request_id: "req-claimed", inquiry_id: "inq-claimed", guide_seq: 1, commands: b1
  }), false, "guide already claimed by another tab must be skipped");

  delete global.document;
  delete global.localStorage;
  await dockGuideLiveChain;
  assert.strictEqual(executedBatches.length, 3, "dropped/stale/claimed guides must not execute");

  // 10. CASE-NERV-1453: multi-step spotlight reuses overlay/hole DOM, avoids 0x0 initial expansion, and honors prefers-reduced-motion
  const guideJs = fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/webapp/js/42-ui-guide.js"), "utf8");
  const dockCss = fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/webapp/css/40-agent-dock.css"), "utf8");
  const consoleCss = fs.readFileSync(path.resolve(__dirname, "../shell-ui/src/main/webapp/console.css"), "utf8");
  assert.match(guideJs, /let guideOverlaySession = null;/, "42-ui-guide.js must maintain guideOverlaySession for DOM reuse");
  assert.match(guideJs, /hole\.className = "guide-spotlight-hole is-initial";/, "initial step must seed .is-initial to avoid 0x0 expansion");
  assert.match(guideJs, /if \(isSeq && !isLast\)\s*\{\s*detachStep\("next"\);\s*finish\("next"\);/s, "advanceStep must keep overlay DOM alive across multi-step transitions");
  assert.match(guideJs, /const retreatStep = \(\) => \{\s*if \(isSeq && stepIndex > 1\)\s*\{\s*detachStep\("prev"\);\s*finish\("prev"\);/s, "retreatStep must keep overlay DOM alive on previous-step transition");
  assert.match(guideJs, /className = "guide-coachmark-prev"/, "42-ui-guide.js must render previous-step button when allowPrev is enabled");
  assert.match(guideJs, /if \(outcome === "prev"\)/, "executeScreenHelpTour must handle prev step navigation");
  assert.match(guideJs, /prefers-reduced-motion:\s*reduce/, "42-ui-guide.js must check prefers-reduced-motion");
  assert.match(dockCss, /\.guide-spotlight-hole\.is-initial\s*\{\s*transition:\s*opacity/s, "40-agent-dock.css must limit initial transition to opacity");
  assert.match(dockCss, /\.guide-coachmark\.is-repositioned\s*\{[^}]*transition:[^}]*left/s, "40-agent-dock.css must smoothly reposition coachmark");
  assert.match(consoleCss, /@media \(prefers-reduced-motion:\s*reduce\)\s*\{[\s\S]*?\.guide-spotlight-hole[\s\S]*?transition:\s*none !important;/, "assembled console.css must disable spotlight transitions under reduced motion");

  console.log("dock-ui-guide-live.test.cjs: PASS");
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
