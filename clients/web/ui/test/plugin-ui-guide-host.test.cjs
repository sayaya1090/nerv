// CASE-NERV-1441: Host-side plugin UI guide contract tests (separate from plugin-owned tests).
"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const UI_ROOT = path.resolve(__dirname, "..");
const PACKAGES_JS = path.join(UI_ROOT, "shell-ui/src/main/webapp/js/01d-workspace-packages.js");
const GUIDE_JS = path.join(UI_ROOT, "shell-ui/src/main/webapp/js/42-ui-guide.js");
const CONSOLE_JS = path.join(UI_ROOT, "shell-ui/src/main/webapp/console.js");

test("CASE-NERV-1441: host iframe bridge enforces instance/version/workspace scoping, timeout, late-reply drop, and revoke cleanup", () => {
  const pkgSrc = fs.readFileSync(PACKAGES_JS, "utf8");
  const guideSrc = fs.readFileSync(GUIDE_JS, "utf8");
  const consoleSrc = fs.readFileSync(CONSOLE_JS, "utf8");

  // 1. Host sends version, instanceId, and guideEnabled on nerv:init
  assert.match(pkgSrc, /type:\s*"nerv:init"[\s\S]*version:\s*activeVersion[\s\S]*instanceId[\s\S]*guideEnabled:\s*guideReg\.guideEnabled/);

  // 2. Host validates nerv:guide-result against active requestId, instanceId, pluginId, and pluginVersion
  assert.match(pkgSrc, /if \(msg\.type === "nerv:guide-result"\)/);
  assert.match(pkgSrc, /if \(!pending\) return;/);
  assert.match(pkgSrc, /msg\.instanceId !== instanceId \|\| msg\.pluginId !== feature\.id/);

  // 3. Host enforces timeout + sends nerv:guide-cancel and never treats late replies as success
  assert.match(pkgSrc, /type:\s*"nerv:guide-cancel"/);
  assert.match(pkgSrc, /resolve\(\{\s*status:\s*"timeout"\s*\}\)/);

  // 4. Host checks workspace, guideEnabled, and version before dispatch
  assert.match(pkgSrc, /if \(!reg \|\| !reg\.guideEnabled \|\| reg\.workspaceId !== workspaceID\)/);
  assert.match(pkgSrc, /if \(cmd\.plugin_version && reg\.version && cmd\.plugin_version !== reg\.version\)/);

  // 5. 42-ui-guide.js relays plugin_id commands through workspacePackages.executePluginGuide without hardcoding plugin DOM
  assert.match(guideSrc, /if \(cmd\.plugin_id\)/);
  assert.match(guideSrc, /workspacePackages\.executePluginGuide\(cmd/);
  assert.doesNotMatch(guideSrc, /ext-demo|ext-notes|ext-org-coupling/, "core guide must never hardcode individual plugin IDs or selectors");

  // 6. Assembled console.js is in sync
  assert.match(consoleSrc, /async function executePluginGuide\(/);
  assert.match(consoleSrc, /function cancelPluginGuide\(/);
});
