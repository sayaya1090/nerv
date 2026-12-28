"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const webappDir = path.join(uiRoot, "shell-ui/src/main/webapp");
const css = fs.readFileSync(path.join(webappDir, "console.css"), "utf8");
const js = fs.readFileSync(path.join(webappDir, "console.js"), "utf8");

test("console.css defines expand/collapse animations for bottom, right-docked, and mobile agent dock", () => {
  assert.match(css, /@keyframes dock-drawer-expand-up\s*\{/);
  assert.match(css, /@keyframes dock-drawer-collapse-down\s*\{/);
  assert.match(css, /@keyframes dock-panel-expand-left\s*\{/);
  assert.match(css, /@keyframes dock-panel-collapse-right\s*\{/);
  assert.match(css, /\.dock-drawer\.is-opening\s*\{[\s\S]*?animation:\s*dock-drawer-expand-up/);
  assert.match(css, /\.dock-drawer\.is-closing\s*\{[\s\S]*?animation:\s*dock-drawer-collapse-down/);
  assert.match(css, /\.agent-dock\.pos-right:not\(\.collapsed\)\.is-opening\s*\{[\s\S]*?animation:\s*dock-panel-expand-left/);
  assert.match(css, /\.agent-dock\.pos-right:not\(\.collapsed\)\.is-closing\s*\{[\s\S]*?animation:\s*dock-panel-collapse-right/);
  assert.match(css, /@keyframes dock-sheet-slide-up\s*\{/);
  assert.match(css, /@keyframes dock-sheet-slide-down\s*\{/);
  assert.match(css, /\.agent-dock:not\(\.collapsed\)\.is-opening,\s*\.agent-dock\.pos-right:not\(\.collapsed\)\.is-opening\s*\{[\s\S]*?animation:\s*dock-sheet-slide-up/);
});

test("console.css disables dock transitions/animations during resize drag and under prefers-reduced-motion", () => {
  assert.match(css, /\.dock-drawer\.resizing\s*\{[\s\S]*?transition:\s*none !important;[\s\S]*?animation:\s*none !important;/);
  assert.match(css, /\.agent-dock\.resizing\s*\{[\s\S]*?transition:\s*none !important;[\s\S]*?animation:\s*none !important;/);
  assert.match(css, /body\.dock-resizing \.desk\s*\{[\s\S]*?transition:\s*none !important;/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{[\s\S]*?\.dock-drawer\.is-opening,[\s\S]*?transition:\s*none !important;[\s\S]*?animation:\s*none !important;/);
});

test("console.js manages is-opening/is-closing lifecycle, reduced-motion bypass, and resize drag classes", () => {
  assert.match(js, /function dockPrefersReducedMotion\(\)/);
  assert.match(js, /function clearDockAnimState\(dock, drawer\)/);
  assert.match(js, /dock\.classList\.add\("is-opening"\)/);
  assert.match(js, /drawer\.classList\.add\("is-opening"\)/);
  assert.match(js, /dock\.classList\.add\("is-closing"\)/);
  assert.match(js, /drawer\.classList\.add\("is-closing"\)/);
  assert.match(js, /if \(dockEl\) dockEl\.classList\.add\("resizing"\);/);
  assert.match(js, /document\.body\.classList\.add\("dock-resizing"\);/);
  assert.match(js, /if \(dockEl\) dockEl\.classList\.remove\("resizing"\);/);
  assert.match(js, /document\.body\.classList\.remove\("dock-resizing"\);/);
});

test("console.js auto-collapses overlay/mobile dock before UI guide and restores after info-only tours", () => {
  assert.match(js, /function isDockOverlayCoveringViewport\(\)/);
  assert.match(js, /async function collapseOverlayDockForGuide\(\)/);
  assert.match(js, /setDockDrawerOpen\(false\)/);
  assert.match(js, /DOCK_CLOSE_ANIM_MS \+ 20/);
  assert.match(js, /function restoreDockAfterGuide\(\)/);
  assert.match(js, /dockAutoCollapsed = await collapseOverlayDockForGuide\(\);/);
  assert.match(js, /if \(dockAutoCollapsed && !hasFillCmd && totalFilled === 0\)\s*\{\s*restoreDockAfterGuide\(\);/);
});

test("30-agent-dock-core.js isolates reply_operator and in_flight_chat bubbles from active liveRunId stream and maps unconfirmed steering status", () => {
  const dockCore = fs.readFileSync(path.join(webappDir, "js/30-agent-dock-core.js"), "utf8");
  const dockBoot = fs.readFileSync(path.join(webappDir, "js/50-agent-dock-ui-and-boot.js"), "utf8");
  assert.match(dockCore, /inq\.source === "reply_operator"/, "must handle reply_operator source");
  assert.match(dockCore, /inq\.source === "in_flight_chat"/, "must handle in_flight_chat source");
  assert.match(dockCore, /inq\.source === "steering_queued"/, "must handle steering_queued source");
  assert.match(dockCore, /!isMidTurnReply && inq\.run_id && m\.liveRunId === inq\.run_id/, "must not overwrite active liveRunId bubble on mid-turn replies");
  assert.match(dockBoot, /case "unconfirmed": return t\("dock\.unconfirmed", "수신 미확인"\);/);
  assert.match(js, /case "unconfirmed": return t\("dock\.unconfirmed", "수신 미확인"\);/);
});

test("CASE-NERV-820: mobile agent dock fullscreen sheet is verified in real Chromium Playwright E2E", () => {
  const e2e = fs.readFileSync(path.join(uiRoot, "test/e2e-console-regressions.cjs"), "utf8");
  assert.match(e2e, /mobile open dock must fill viewport/);
  assert.match(e2e, /#dock-expand must be hidden on mobile/);
  assert.match(e2e, /#dock-position must be hidden on mobile/);
});

test("dock-bar and dock-form use fixed border-radius and flex-end alignment for multiline dock-input", () => {
  const rightForm = css.match(/\.agent-dock\.pos-right:not\(\.collapsed\)\s+\.dock-form\s*\{[^}]*\}/);
  assert.ok(rightForm, "right-docked .dock-form rule must exist");
  assert.match(rightForm[0], /border-radius:\s*22px;/);
  assert.doesNotMatch(rightForm[0], /corner-full|999/);

  const dockBar = css.match(/\n\.dock-bar\s*\{[^}]*\}/);
  assert.ok(dockBar, ".dock-bar rule must exist");
  assert.match(dockBar[0], /border-radius:\s*26px;/);
  assert.match(dockBar[0], /align-items:\s*flex-end;/);
  assert.match(dockBar[0], /flex-wrap:\s*wrap;/);
  assert.match(dockBar[0], /row-gap:\s*6px;/);
  assert.doesNotMatch(dockBar[0], /overflow:\s*hidden;/);
  assert.doesNotMatch(dockBar[0], /corner-full|999/);

  const dockForm = css.match(/\n\.dock-form\s*\{[^}]*\}/);
  assert.ok(dockForm, ".dock-form rule must exist");
  assert.match(dockForm[0], /align-items:\s*flex-end;/);
  assert.match(dockForm[0], /min-width:\s*0;/);

  const dockInput = css.match(/\n\.dock-input\s*\{[^}]*\}/);
  assert.ok(dockInput, ".dock-input rule must exist");
  assert.match(dockInput[0], /flex:\s*1 1 0;/);
  assert.match(dockInput[0], /min-width:\s*0;/);
});

test("CASE-NERV-1057: dock pending messages and main-screen renderPanel patch atomically without blink or scroll oscillation", () => {
  const dockRender = fs.readFileSync(path.join(webappDir, "js/48-agent-dock-render.js"), "utf8");
  const dockCore = fs.readFileSync(path.join(webappDir, "js/30-agent-dock-core.js"), "utf8");
  const dockBoot = fs.readFileSync(path.join(webappDir, "js/50-agent-dock-ui-and-boot.js"), "utf8");
  const dockCss = fs.readFileSync(path.join(webappDir, "css/40-agent-dock.css"), "utf8");
  const panelEngine = fs.readFileSync(path.join(webappDir, "js/02-core-panel-engine.js"), "utf8");

  assert.match(dockRender, /function patchTurnProgressBar\(bar, turnState\)/);
  assert.match(dockRender, /function reconcileLiveStreamChildren\(container, nextNodes\)/);
  assert.match(dockRender, /function patchPendingDockMessageInPlace\(prevRow, msg\)/);
  assert.match(dockRender, /contentHost\.className = "dock-live-content";/);
  assert.match(dockRender, /if \(patchPendingDockMessageInPlace\(prev, msg\)\)/);
  assert.match(dockRender, /lastDockMetaSyncSig/);

  assert.match(dockCore, /dockPendingLiveTails/);
  assert.match(dockCore, /dockLiveTailRaf/);
  assert.match(dockCore, /if \(!dockScrollRaf\)/);
  assert.match(dockBoot, /withDockScrollGuard\(\(\) => \{/);
  assert.match(dockCss, /overflow-anchor:\s*none;/);

  assert.match(panelEngine, /function isLiveStreamPanelKey\(key\)/);
  assert.match(panelEngine, /const frag = document\.createDocumentFragment\(\);/);
  assert.match(panelEngine, /before\.replaceWith\(frag\);/);
  assert.match(panelEngine, /if \(isLiveStreamPanelKey\(key\)\) continue;/);
  assert.match(panelEngine, /!el\.querySelector\?\.\("\.nerv-live-activity"\)/);
  assert.ok(js.includes("function patchPendingDockMessageInPlace("), "assembled console.js must include patchPendingDockMessageInPlace");
  assert.ok(js.includes("function isLiveStreamPanelKey("), "assembled console.js must include isLiveStreamPanelKey");
});
