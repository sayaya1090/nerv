'use strict';

const fs = require('node:fs');
const path = require('node:path');

/**
 * Reads all Java source files in the same package directory as entryRelPath
 * (or the directory itself) and concatenates them so module-level UI assertions
 * stay resilient when large EntryPoint classes are split into collaborators.
 */
function readModuleJava(uiRoot, relPath) {
  const full = path.join(uiRoot, relPath);
  const dir = full.endsWith('.java') ? path.dirname(full) : full;
  const files = fs.readdirSync(dir).filter(f => f.endsWith('.java')).sort();
  return files.map(f => fs.readFileSync(path.join(dir, f), 'utf8')).join('\n');
}

module.exports = { readModuleJava };
