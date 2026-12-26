const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, "..");

test("Settings.java uses Material Web components for user, membership, OIDC keep-secret, and scanline controls", () => {
  const settings = readModuleJava(uiRoot, "settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java");
  assert.match(settings, /HTMLElement provider = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement subj = add\(form,\s*"md-outlined-text-field"/);
  assert.match(settings, /HTMLElement role = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement typeSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement subjInput = add\(form,\s*"md-outlined-text-field"/);
  assert.match(settings, /HTMLElement roleSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement scopeSelect = add\(form,\s*"md-outlined-select"/);
  assert.match(settings, /HTMLElement keepInput = add\(keepLabel,\s*"md-switch"/);
  assert.match(settings, /HTMLElement scanlineToggle = add\(scanlineWrap,\s*"md-switch"/);
  assert.doesNotMatch(settings, /add\(formActions,\s*"button"/);
  assert.doesNotMatch(settings, /add\(actions,\s*"button"/);
  assert.doesNotMatch(settings, /add\(wsActions,\s*"button"/);
});

test("shell-ui uses md-outlined-select for #active-workspace and workspace role/resource controls", () => {
  const indexHtml = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/index.html"), "utf8");
  const coreJs = ["00-core-api-cache.js", "01-domain-stores.js", "02-core-panel-engine.js", "05-core-routing-nav.js", "06-mobile-context-and-workspace.js"].map(f => fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js", f), "utf8")).join("\n");
  const authJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/20-settings-auth.js"), "utf8");
  const stageFormJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseStageForm.java");

  assert.match(indexHtml, /<md-outlined-select id="active-workspace"/);
  assert.match(coreJs, /createElement\("md-select-option"\)/);
  assert.match(authJs, /createElement\("md-outlined-select"\)/);
  assert.match(authJs, /\$\("keep-secret"\)\.selected/);
  assert.match(stageFormJava, /selectField\(/);
  assert.match(stageFormJava, /textField\(/);
  assert.equal(fs.existsSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/10-workspace-projects.js")), false);
});
