const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const webappDir = path.resolve(__dirname, "..", "shell-ui", "src", "main", "webapp");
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
