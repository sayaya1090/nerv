"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const consolePath = path.resolve(__dirname, "../shell-ui/src/main/webapp/console.js");
const src = fs.readFileSync(consolePath, "utf8");

function extractFunction(name) {
  const sig = `  function ${name}(`;
  const start = src.indexOf(sig);
  assert(start > 0, `function ${name} not found in console.js`);
  let depth = 0;
  let inBrace = false;
  for (let i = start; i < src.length; i++) {
    const ch = src[i];
    if (ch === "{") {
      depth++;
      inBrace = true;
    } else if (ch === "}") {
      depth--;
      if (inBrace && depth === 0) {
        return src.slice(start, i + 1);
      }
    }
  }
  throw new Error(`unterminated function ${name}`);
}

test("fillFieldPriority orders #proj-repo and #new-rel-project before form fields that would be wiped on rerender", () => {
  const fnSrc = extractFunction("fillFieldPriority");
  const fillFieldPriority = new Function(`${fnSrc}\nreturn fillFieldPriority;`)();

  const inputOrder = [
    "#proj-id",
    "#proj-name",
    "#proj-env",
    "#proj-strategy",
    "#proj-repo",
    "#proj-milestones"
  ];
  const sorted = [...inputOrder].sort((a, b) => fillFieldPriority(a) - fillFieldPriority(b));
  assert.equal(sorted[0], "#proj-repo", "expected #proj-repo to run first (priority 0)");
  assert.ok(sorted.indexOf("#proj-repo") < sorted.indexOf("#proj-id"));
  assert.ok(sorted.indexOf("#proj-repo") < sorted.indexOf("#proj-env"));
  assert.equal(fillFieldPriority("#new-rel-project"), 0);
});

test("refresh defers both livePulse and silent refreshes when guide-filled form is active even if panels.size > 0", async () => {
  const protSrc = extractFunction("isGuideFormProtected");
  const refStart = src.indexOf("  async function refresh(opts = {}) {");
  assert(refStart > 0, "async function refresh not found");
  const refEnd = src.indexOf("  if (rx && dockLiveRefreshRequests$)", refStart);
  assert(refEnd > refStart, "refresh end not found");
  const refSrc = src.slice(refStart, refEnd);

  let zone = "secure";
  let epoch = 1;
  let refreshTimer = undefined;
  let dockGuideExecuting = false;
  let dockFilledPath = "/releases/stages/new";
  let currentPath = "/releases/stages/new";
  let submitting = false;
  const managerActionQueue = [];
  const panels = new Map([["stage-form", {}]]); // panels.size > 0 (GWT view!)
  let lastMenuId = "releases";
  let queuedDelays = [];
  let renderCalls = 0;

  const harness = new Function(
    "state",
    `
    let zone = state.zone;
    let epoch = state.epoch;
    let refreshTimer = undefined;
    let syncPulseTimer = undefined;
    let submitting = false;
    const managerActionQueue = [];
    const panels = state.panels;
    let lastMenuId = "releases";
    const clearTimeout = () => {};
    const setTimeout = () => 1;
    const cancelQueuedRefresh = () => {};
    const normalizeGuideNavPath = p => String(p || "").replace(/\\/+$/, "") || "/";
    const appPath = () => state.currentPath;
    const hasActiveFormInteractionInView = () => isGuideFormProtected();
    const queueRefresh = ms => state.queuedDelays.push(ms);
    const request = async () => ({menus: []});
    const applyMenu = () => {};
    const refreshDockSeats = () => {};
    const drawMenu = () => {};
    const render = async () => { state.renderCalls++; };
    const fail = err => { throw err; };
    const $ = () => ({ classList: { contains: () => false }, textContent: "" });
    const t = (_k, fb) => fb;
    let dockGuideExecuting = false;
    let dockFilledPath = state.dockFilledPath;
    ${protSrc}
    ${refSrc}
    return {
      refresh,
      setDockFilledPath: v => { dockFilledPath = v; },
      getDockFilledPath: () => dockFilledPath,
      setDockGuideExecuting: v => { dockGuideExecuting = v; }
    };
    `
  );

  const state = { zone, epoch, panels, currentPath, dockFilledPath, queuedDelays, renderCalls };
  const api = harness(state);

  // 1. livePulse refresh on guide-filled /releases/stages/new must be deferred even though panels.size === 1.
  await api.refresh({ silent: true, livePulse: true });
  assert.equal(state.renderCalls, 0, "livePulse must not rerender guide-filled form");
  assert.equal(state.queuedDelays.length, 1);

  // 2. silent refresh (e.g., ask completion changeSummary refresh) must ALSO be deferred and keep dockFilledPath!
  await api.refresh({ silent: true });
  assert.equal(state.renderCalls, 0, "silent refresh must not wipe guide-filled form");
  assert.equal(api.getDockFilledPath(), "/releases/stages/new");
  assert.equal(state.queuedDelays.length, 2);

  // 3. After navigating away to /releases, livePulse resumes normally.
  state.currentPath = "/releases";
  await api.refresh({ silent: true, livePulse: true });
  assert.equal(state.renderCalls, 1, "refresh should run after leaving guide-filled route");

  // 4. Explicit non-silent refresh on the form route clears dockFilledPath and renders.
  state.currentPath = "/releases/stages/new";
  api.setDockFilledPath("/releases/stages/new");
  await api.refresh({ silent: false });
  assert.equal(api.getDockFilledPath(), "");
  assert.equal(state.renderCalls, 2);
});
