"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const cssPath = path.join(
  __dirname,
  "..",
  "shell-ui",
  "src",
  "main",
  "webapp",
  "console.css"
);

test("mobile #refresh icon button uses symmetric leading/trailing icon padding and zero gap", () => {
  const css = fs.readFileSync(cssPath, "utf8");
  const mobileBlockRe =
    /@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?#refresh\s*\{([\s\S]*?)\}/;
  const match = css.match(mobileBlockRe);
  assert.ok(match, "expected @media (max-width: 720px) #refresh rule in console.css");
  const body = match[1];

  const lead = body.match(/--md-outlined-button-with-leading-icon-leading-space:\s*([^;]+);/);
  const trail = body.match(/--md-outlined-button-with-leading-icon-trailing-space:\s*([^;]+);/);
  assert.ok(lead, "expected --md-outlined-button-with-leading-icon-leading-space on mobile #refresh");
  assert.ok(trail, "expected --md-outlined-button-with-leading-icon-trailing-space on mobile #refresh");
  assert.equal(
    lead[1].trim(),
    trail[1].trim(),
    "mobile #refresh leading and trailing icon spaces must match"
  );
  assert.match(body, /gap:\s*0\b/, "mobile #refresh must zero out icon-to-label gap");
  assert.match(body, /width:\s*40px\b/, "mobile #refresh should have symmetric 40px width");
  assert.match(body, /height:\s*40px\b/, "mobile #refresh should have symmetric 40px height");
});
