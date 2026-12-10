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
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webappDir = path.join(__dirname, "src", "main", "webapp");
const checkOnly = process.argv.includes("--check");

function assemble(subDir, ext, outFile) {
  const dir = path.join(webappDir, subDir);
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
  const target = path.join(webappDir, outFile);
  if (checkOnly) {
    const current = fs.existsSync(target) ? fs.readFileSync(target, "utf8") : "";
    if (current !== combined) {
      throw new Error(
        `${outFile} is out of sync with ${subDir}/*${ext}. Run: node clients/web/ui/shell-ui/assemble-assets.mjs`
      );
    }
    return { outFile, parts: parts.length, bytes: Buffer.byteLength(combined, "utf8") };
  }
  fs.writeFileSync(target, combined, "utf8");
  return { outFile, parts: parts.length, bytes: Buffer.byteLength(combined, "utf8") };
}

const jsInfo = assemble("js", ".js", "console.js");
const cssInfo = assemble("css", ".css", "console.css");
if (checkOnly) {
  console.log(`OK: ${jsInfo.outFile} (${jsInfo.parts} parts) & ${cssInfo.outFile} (${cssInfo.parts} parts) in sync`);
} else {
  console.log(`Assembled ${jsInfo.outFile} (${jsInfo.parts} parts, ${jsInfo.bytes}B) & ${cssInfo.outFile} (${cssInfo.parts} parts, ${cssInfo.bytes}B)`);
}
