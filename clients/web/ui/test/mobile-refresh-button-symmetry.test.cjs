"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const cssPath = path.join(uiRoot, "shell-ui/src/main/webapp/console.css");
const indexPath = path.join(uiRoot, "shell-ui/src/main/webapp/index.html");

test("CASE-NERV-560: #refresh is an icon button matching #page-help-tour with symmetric desktop/mobile dimensions and i18n accessibility labels", () => {
  const html = fs.readFileSync(indexPath, "utf8");
  const css = fs.readFileSync(cssPath, "utf8");

  assert.match(
    html,
    /<md-icon-button id="refresh" class="page-icon-btn"[^>]*data-i18n-aria-label="shell\.refresh"[^>]*data-i18n-title="shell\.refresh"/,
    "#refresh must be an md-icon-button with shell.refresh aria-label and title i18n bindings"
  );
  assert.doesNotMatch(
    html,
    /<md-outlined-button id="refresh"/,
    "#refresh must no longer render as a text md-outlined-button"
  );

  const desktopMatch = css.match(/#refresh\.page-icon-btn\s*\{([\s\S]*?)\}/);
  assert.ok(desktopMatch, "expected #refresh.page-icon-btn rule in console.css");
  assert.match(desktopMatch[1], /width:\s*36px\b/, "desktop #refresh should match 36px .page-help-btn width");
  assert.match(desktopMatch[1], /height:\s*36px\b/, "desktop #refresh should match 36px .page-help-btn height");

  const mobileMatch = css.match(/@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?#refresh\s*\{([\s\S]*?)\}/);
  assert.ok(mobileMatch, "expected @media (max-width: 720px) #refresh rule in console.css");
  assert.match(mobileMatch[1], /width:\s*40px\b/, "mobile #refresh should have symmetric 40px width");
  assert.match(mobileMatch[1], /height:\s*40px\b/, "mobile #refresh should have symmetric 40px height");
});

test("CASE-NERV-560: standalone p.panel-sub gets bottom margin and #workspace-form groups shared vs local sections cleanly", () => {
  const css = fs.readFileSync(cssPath, "utf8");
  const panelJava = fs.readFileSync(
    path.join(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/SettingsNodeConfigPanel.java"),
    "utf8"
  );

  assert.match(css, /p\.panel-sub\s*\{[^}]*margin:\s*0 0 var\(--nerv-gap-md,\s*14px\);/s, "standalone p.panel-sub must have bottom margin");
  assert.match(css, /\.panel-head p\.panel-sub\s*\{[^}]*margin-bottom:\s*0;/s, "p.panel-sub inside .panel-head must not add extra bottom margin");

  assert.match(panelJava, /ws-scope-group is-shared/, "SettingsNodeConfigPanel must group cluster-shared fields");
  assert.match(panelJava, /ws-scope-group is-local/, "SettingsNodeConfigPanel must group node-local fields");
  assert.equal(
    (panelJava.match(/appendScopeBadge\(/g) || []).length,
    3,
    "SettingsNodeConfigPanel should call appendScopeBadge once per section group (2 calls + 1 definition)"
  );
  assert.ok(css.includes(".ws-scope-group-grid"), "assembled console.css must include .ws-scope-group-grid styles");
});
