"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

test("CASE-NERV-714: domain HUD components use NERV angular corners, semantic theme tokens, tokenized drawer top, and remove legacy vanilla drawer CSS", () => {
  const domainCss = read("shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css");
  const chipsCss = read("shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css");
  const consoleCss = read("shell-ui/src/main/webapp/console.css");

  // 1. No dark-only hardcoded Material purple/surface/white-alpha colors in 18-domain-hubs-and-drawers.css
  const forbiddenColors = [
    /#d0bcff/i,
    /#2b2930/i,
    /#211f26/i,
    /#1d1b20/i,
    /#36343b/i,
    /#e6e0e9/i,
    /#cac4d0/i,
    /#79747e/i,
    /rgba\(\s*255\s*,\s*255\s*,\s*255/i
  ];
  for (const re of forbiddenColors) {
    assert.doesNotMatch(domainCss, re, `18-domain-hubs-and-drawers.css must not hardcode dark-only color ${re}`);
  }
  assert.doesNotMatch(chipsCss, /#d0bcff/i, "15-chips-markdown-overlays.css must not hardcode Material purple #d0bcff");

  // 2. Angular HUD geometry (no pill 999px border-radius on HUD bars/toggles/chips)
  assert.doesNotMatch(domainCss, /border-radius:\s*999px/, "18-domain-hubs-and-drawers.css must use angular HUD corners instead of 999px pills");
  assert.match(domainCss, /border-radius:\s*var\(--md-sys-shape-corner-small,\s*4px\)/);

  // 3. Tokenized #inbox-drawer top offset
  assert.match(domainCss, /\.inbox-drawer\s*\{[\s\S]*top:\s*calc\(var\(--nerv-top-offset,\s*0px\)\s*\+\s*var\(--nerv-toolbar-h,\s*56px\)\);/s);
  assert.ok(consoleCss.includes("top: calc(var(--nerv-top-offset, 0px) + var(--nerv-toolbar-h, 56px));"));

  // 4. Legacy vanilla drawer card CSS removed
  assert.doesNotMatch(domainCss, /\.inbox-drawer-card\s*\{/, "legacy .inbox-drawer-card CSS must be removed");
  assert.doesNotMatch(domainCss, /\.inbox-drawer-act-btn\s*\{/, "legacy .inbox-drawer-act-btn CSS must be removed");
});
