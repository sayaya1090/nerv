const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { readAllConsoleCss } = require("./read-all-css.cjs");

const consoleJs = fs.readFileSync(
  path.join(__dirname, "..", "shell-ui/src/main/webapp/console.js"),
  "utf8"
);
const consoleCss = fs.readFileSync(
  path.join(__dirname, "..", "shell-ui/src/main/webapp/console.css"),
  "utf8"
);

test("settings OIDC, membership, and user actions surface errors with is-error class and toast", () => {
  // OIDC submit + load toggle is-error and call showToast
  assert.match(consoleJs, /oidcStatus\.classList\.remove\("is-error"\)/);
  assert.match(consoleJs, /oidcStatus\.textContent=msg;oidcStatus\.classList\.add\("is-error"\);\s*\}\s*showToast\(msg\)/);
  assert.match(consoleJs, /\$\("oidc-status"\)\.classList\.remove\("is-error"\)/);
  assert.match(consoleJs, /\$\("oidc-status"\)\.textContent=msg;\$\("oidc-status"\)\.classList\.add\("is-error"\);\s*\}\s*showToast\(msg\)/);

  // Workspace membership submit toggles is-error and calls showToast
  assert.match(consoleJs, /if\(output\)output\.classList\.remove\("is-error"\)/);
  assert.match(consoleJs, /output\.textContent=msg;output\.classList\.add\("is-error"\);\s*\}\s*showToast\(msg\)/);

  // User list action buttons and user form submit call showToast alongside #user-error
  const userErrorToastMatches = consoleJs.match(/if\(\$\("user-error"\)\)\$\("user-error"\)\.textContent=msg;\s*showToast\(msg\);/g) || [];
  assert.ok(userErrorToastMatches.length >= 2, `expected >=2 #user-error + showToast handlers, found ${userErrorToastMatches.length}`);
});

test("console.css styles #oidc-status.is-error and #membership-status.is-error with error color", () => {
  const allCss = readAllConsoleCss(path.resolve(__dirname, ".."));
  assert.match(
    allCss,
    /#oidc-status\.is-error,\s*#membership-status\.is-error\s*\{[^}]*color:\s*var\(--md-sys-color-error\)/
  );
});
