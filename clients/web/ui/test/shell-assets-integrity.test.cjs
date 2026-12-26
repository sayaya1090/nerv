const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

const uiRoot = path.resolve(__dirname, "..");
const webappDir = path.join(uiRoot, "shell-ui/src/main/webapp");

function concatParts(subDir, ext) {
  const dir = path.join(webappDir, subDir);
  const files = fs.readdirSync(dir).filter((f) => f.endsWith(ext)).sort();
  assert.ok(files.length >= 4, `expected modular ${subDir}/*${ext} files, found ${files.length}`);
  return {
    files,
    combined: files.map((f) => fs.readFileSync(path.join(dir, f), "utf8")).join(""),
  };
}

test("console.js matches concatenated shell-ui/src/main/webapp/js/*.js modules and passes node --check", () => {
  const { combined } = concatParts("js", ".js");
  const bundle = fs.readFileSync(path.join(webappDir, "console.js"), "utf8");
  assert.equal(bundle, combined, "console.js is out of sync with js/*.js; run node shell-ui/assemble-assets.mjs");
  execFileSync(process.execPath, ["--check", path.join(webappDir, "console.js")]);
});

test("console.css matches concatenated shell-ui/src/main/webapp/css/*.css modules with balanced braces", () => {
  const { files, combined } = concatParts("css", ".css");
  const bundle = fs.readFileSync(path.join(webappDir, "console.css"), "utf8");
  assert.equal(bundle, combined, "console.css is out of sync with css/*.css; run node shell-ui/assemble-assets.mjs");
  for (const f of files) {
    const src = fs.readFileSync(path.join(webappDir, "css", f), "utf8");
    const opens = (src.match(/\{/g) || []).length;
    const closes = (src.match(/\}/g) || []).length;
    assert.equal(opens, closes, `CSS module ${f} has unbalanced braces (${opens} '{' vs ${closes} '}')`);
  }
});

test("CASE-NERV-821: console.css declares @layer base, components, drawers, responsive and wraps all css modules in declared layers", () => {
  const { files } = concatParts("css", ".css");
  const bundle = fs.readFileSync(path.join(webappDir, "console.css"), "utf8");
  assert.match(
    bundle,
    /^\s*@layer\s+base,\s*components,\s*drawers,\s*responsive;/,
    "console.css must declare '@layer base, components, drawers, responsive;' at the top"
  );

  const allowedLayers = new Set(["base", "components", "drawers", "responsive"]);
  for (const f of files) {
    const src = fs.readFileSync(path.join(webappDir, "css", f), "utf8");
    // Strip the top-level layer order statement if present
    const stripped = src.replace(/^\s*@layer\s+base,\s*components,\s*drawers,\s*responsive;\s*/, "");
    // Verify every top-level block opens a declared @layer
    let depth = 0;
    let inComment = false;
    let quote = null;
    let prelude = "";
    for (let i = 0; i < stripped.length; i++) {
      const ch = stripped[i];
      const next = stripped[i + 1];
      if (inComment) {
        if (ch === "*" && next === "/") { inComment = false; i++; }
        continue;
      }
      if (quote) {
        if (ch === "\\") { i++; continue; }
        if (ch === quote) quote = null;
        continue;
      }
      if (ch === "/" && next === "*") { inComment = true; i++; continue; }
      if (ch === '"' || ch === "'") { quote = ch; continue; }
      if (ch === "{") {
        if (depth === 0) {
          const m = prelude.trim().match(/^@layer\s+([a-z]+)$/);
          assert.ok(m && allowedLayers.has(m[1]), `${f}: top-level CSS block must be wrapped in a declared @layer, found "${prelude.trim().slice(0, 60)}"`);
          prelude = "";
        }
        depth++;
        continue;
      }
      if (ch === "}") {
        depth--;
        continue;
      }
      if (depth === 0) prelude += ch;
    }
    assert.equal(depth, 0, `${f}: unbalanced braces`);
    assert.equal(prelude.trim(), "", `${f}: unexpected trailing unlayered tokens: "${prelude.trim().slice(0, 60)}"`);
  }
});
