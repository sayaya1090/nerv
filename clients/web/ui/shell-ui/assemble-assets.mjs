#!/usr/bin/env node
/**
 * Deterministically concatenates modular shell-ui sources:
 *   src/main/webapp/js/*.js   -> src/main/webapp/console.js
 *   src/main/webapp/css/*.css -> src/main/webapp/console.css
 *
 * Usage:
 *   node assemble-assets.mjs          # rebuild console.js and console.css
 *   node assemble-assets.mjs --check  # verify console.js and console.css match modular sources
 */
if (!process.argv.includes("--shell-only")) await import("./guide-actions.mjs");
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webappDir = path.join(__dirname, "src", "main", "webapp");
const demoDir = path.join(__dirname, "..", "demo");
const checkOnly = process.argv.includes("--check");

function assembleDir(dir, ext, target, label) {
  const parts = fs
    .readdirSync(dir)
    .filter((f) => f.endsWith(ext))
    .sort();
  if (parts.length === 0) {
    throw new Error(`No *${ext} source parts found in ${dir}`);
  }
  const combined = parts
    .map((f) => fs.readFileSync(path.join(dir, f), "utf8"))
    .join("");
  if (checkOnly) {
    const current = fs.existsSync(target) ? fs.readFileSync(target, "utf8") : "";
    if (current !== combined) {
      throw new Error(
        `${label} is out of sync with ${path.relative(path.join(__dirname, ".."), dir)}/*${ext}. Run: node clients/web/ui/shell-ui/assemble-assets.mjs`
      );
    }
    return { outFile: label, parts: parts.length, bytes: Buffer.byteLength(combined, "utf8") };
  }
  fs.writeFileSync(target, combined, "utf8");
  return { outFile: label, parts: parts.length, bytes: Buffer.byteLength(combined, "utf8") };
}

function assemble(subDir, ext, outFile) {
  return assembleDir(path.join(webappDir, subDir), ext, path.join(webappDir, outFile), outFile);
}

const jsInfo = assemble("js", ".js", "console.js");
const cssInfo = assemble("css", ".css", "console.css");
const demoMockDir = path.join(demoDir, "mock");
const demoInfo = fs.existsSync(demoMockDir)
  ? assembleDir(demoMockDir, ".js", path.join(demoDir, "demo-mock.js"), "demo-mock.js")
  : null;
if (checkOnly) {
  const demoSuffix = demoInfo ? ` & ${demoInfo.outFile} (${demoInfo.parts} parts)` : "";
  console.log(`OK: ${jsInfo.outFile} (${jsInfo.parts} parts) & ${cssInfo.outFile} (${cssInfo.parts} parts)${demoSuffix} in sync`);
} else {
  const demoSuffix = demoInfo ? ` & ${demoInfo.outFile} (${demoInfo.parts} parts, ${demoInfo.bytes}B)` : "";
  console.log(`Assembled ${jsInfo.outFile} (${jsInfo.parts} parts, ${jsInfo.bytes}B) & ${cssInfo.outFile} (${cssInfo.parts} parts, ${cssInfo.bytes}B)${demoSuffix}`);
}
