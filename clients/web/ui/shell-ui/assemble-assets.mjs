#!/usr/bin/env node
/**
 * Deterministically concatenates modular shell-ui sources and splits per-feature lazy bundles:
 *   src/main/webapp/js/*.js   -> src/main/webapp/console.js (core) + packages/<id>/bundle.js (lazy)
 *   src/main/webapp/css/*.css -> src/main/webapp/console.css (core) + packages/<id>/bundle.css (lazy)
 *   src/main/webapp/packages/manifest.json -> content hashes & byte sizes for lazy loader
 *
 * Usage:
 *   node assemble-assets.mjs          # rebuild console.js, console.css, and packages/*
 *   node assemble-assets.mjs --check  # verify all assembled outputs match modular sources
 */
const shellOnly = process.argv.includes("--shell-only");
if (!shellOnly) await import("./guide-actions.mjs");
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webappDir = path.join(__dirname, "src", "main", "webapp");
const demoDir = path.join(__dirname, "..", "demo");
const packagesDir = path.join(webappDir, "packages");
const checkOnly = process.argv.includes("--check");

// CASE-NERV-1288: Feature-level lazy CSS & JS bundle split map.
// Only self-contained feature assets are split out of initial console.js / console.css.
const FEATURE_PACKAGES = {
  releases: {
    css: ["30-releases.css"],
    js: []
  },
  cases: {
    css: ["23-work.css", "32-cases-detail-and-projects.css", "35-cases-and-issues.css"],
    js: []
  },
  settings: {
    css: ["20-settings-core.css"],
    js: ["20b-settings-capabilities-model.js", "20c-settings-capabilities-view.js"]
  },
  projects: {
    css: ["50-workspace-projects.css"],
    js: []
  },
  onboarding: {
    css: ["55-setup-provisioning.css"],
    js: ["24b-onboarding-capabilities-model.js"]
  }
};

// CASE-NERV-1309: Optional built-in feature ESM packages (repo, connector, releases, stages).
const OPTIONAL_ESM_PACKAGES = ["repo", "connector", "releases", "stages"];

const SPLIT_JS_SET = new Set(Object.values(FEATURE_PACKAGES).flatMap((p) => p.js));
const SPLIT_CSS_SET = new Set(Object.values(FEATURE_PACKAGES).flatMap((p) => p.css));

function sha256Short(text) {
  return crypto.createHash("sha256").update(text, "utf8").digest("hex").slice(0, 12);
}

function writeOrCheck(target, content, label) {
  if (checkOnly) {
    const current = fs.existsSync(target) ? fs.readFileSync(target, "utf8") : "";
    if (current !== content) {
      throw new Error(
        `${label} is out of sync with modular sources. Run: node clients/web/ui/shell-ui/assemble-assets.mjs`
      );
    }
    return { outFile: label, bytes: Buffer.byteLength(content, "utf8") };
  }
  fs.mkdirSync(path.dirname(target), { recursive: true });
  fs.writeFileSync(target, content, "utf8");
  return { outFile: label, bytes: Buffer.byteLength(content, "utf8") };
}

function assembleDir(dir, ext, target, label, excludeSet = null) {
  const parts = fs
    .readdirSync(dir)
    .filter((f) => f.endsWith(ext) && (!excludeSet || !excludeSet.has(f)))
    .sort();
  if (parts.length === 0) {
    throw new Error(`No *${ext} source parts found in ${dir}`);
  }
  const combined = parts
    .map((f) => fs.readFileSync(path.join(dir, f), "utf8"))
    .join("");
  const res = writeOrCheck(target, combined, label);
  return { ...res, parts: parts.length };
}

function wrapFeatureJsBundle(featureId, body) {
  return (
    `// CASE-NERV-1288: Lazy-loaded feature bundle (${featureId})\n` +
    `(function(__nervBridge) {\n` +
    `  "use strict";\n` +
    `  const request = __nervBridge && __nervBridge.request;\n` +
    `  const t = (__nervBridge && __nervBridge.t) || ((_k, fb) => fb || _k);\n` +
    `  const showToast = __nervBridge && __nervBridge.showToast;\n` +
    `  const zone = __nervBridge && typeof __nervBridge.getZone === "function" ? __nervBridge.getZone() : "";\n` +
    `  const workspaceID = __nervBridge && typeof __nervBridge.getWorkspaceId === "function" ? __nervBridge.getWorkspaceId() : "";\n` +
    body +
    `\n})(typeof window !== "undefined" ? (window.__nervPackageBridge || {}) : {});\n`
  );
}

function assembleFeaturePackages() {
  const manifest = { contract_version: 1, packages: {} };
  let totalCssBytes = 0;
  let totalJsBytes = 0;
  for (const [id, spec] of Object.entries(shellOnly ? {} : FEATURE_PACKAGES)) {
    const entry = {};
    if (spec.css.length > 0) {
      const cssContent = spec.css
        .map((f) => fs.readFileSync(path.join(webappDir, "css", f), "utf8"))
        .join("");
      const outPath = path.join(packagesDir, id, "bundle.css");
      const info = writeOrCheck(outPath, cssContent, `packages/${id}/bundle.css`);
      entry.css_path = `/packages/${id}/bundle.css`;
      entry.css_hash = sha256Short(cssContent);
      entry.css_bytes = info.bytes;
      totalCssBytes += info.bytes;
    }
    if (spec.js.length > 0) {
      const rawJs = spec.js
        .map((f) => fs.readFileSync(path.join(webappDir, "js", f), "utf8"))
        .join("\n");
      const wrapped = wrapFeatureJsBundle(id, rawJs);
      const outPath = path.join(packagesDir, id, "bundle.js");
      const info = writeOrCheck(outPath, wrapped, `packages/${id}/bundle.js`);
      entry.bundle_path = `/packages/${id}/bundle.js`;
      entry.js_hash = sha256Short(wrapped);
      entry.js_bytes = info.bytes;
      totalJsBytes += info.bytes;
    }
    manifest.packages[id] = entry;
  }
  const optionalPkgRoot = path.join(__dirname, "..", "packages");
  for (const id of OPTIONAL_ESM_PACKAGES) {
    const srcPath = path.join(optionalPkgRoot, id, "bundle.mjs");
    if (shellOnly && !fs.existsSync(srcPath)) continue;
    const esmContent = fs.readFileSync(srcPath, "utf8");
    const outPath = path.join(packagesDir, id, "bundle.mjs");
    const info = writeOrCheck(outPath, esmContent, `packages/${id}/bundle.mjs`);
    manifest.packages[id] = {
      ...(manifest.packages[id] || {}),
      esm_path: `/packages/${id}/bundle.mjs`,
      esm_hash: sha256Short(esmContent),
      esm_bytes: info.bytes
    };
  }
  if (shellOnly && !Object.keys(manifest.packages).length) return { count: 0, totalCssBytes, totalJsBytes };
  const manifestJson = JSON.stringify(manifest, null, 2) + "\n";
  writeOrCheck(path.join(packagesDir, "manifest.json"), manifestJson, "packages/manifest.json");
  return { count: Object.keys(manifest.packages).length, totalCssBytes, totalJsBytes };
}

const jsInfo = assembleDir(path.join(webappDir, "js"), ".js", path.join(webappDir, "console.js"), "console.js", SPLIT_JS_SET);
const cssInfo = assembleDir(path.join(webappDir, "css"), ".css", path.join(webappDir, "console.css"), "console.css", SPLIT_CSS_SET);
const pkgInfo = assembleFeaturePackages();
const demoMockDir = path.join(demoDir, "mock");
const demoInfo = fs.existsSync(demoMockDir)
  ? assembleDir(demoMockDir, ".js", path.join(demoDir, "demo-mock.js"), "demo-mock.js")
  : null;

if (checkOnly) {
  const demoSuffix = demoInfo ? ` & ${demoInfo.outFile} (${demoInfo.parts} parts)` : "";
  console.log(
    `OK: ${jsInfo.outFile} (${jsInfo.parts} parts) & ${cssInfo.outFile} (${cssInfo.parts} parts) & ${pkgInfo.count} lazy packages${demoSuffix} in sync`
  );
} else {
  const demoSuffix = demoInfo ? ` & ${demoInfo.outFile} (${demoInfo.parts} parts, ${demoInfo.bytes}B)` : "";
  console.log(
    `Assembled ${jsInfo.outFile} (${jsInfo.parts} parts, ${jsInfo.bytes}B) & ${cssInfo.outFile} (${cssInfo.parts} parts, ${cssInfo.bytes}B) & ${pkgInfo.count} lazy packages (css=${pkgInfo.totalCssBytes}B, js=${pkgInfo.totalJsBytes}B)${demoSuffix}`
  );
}
