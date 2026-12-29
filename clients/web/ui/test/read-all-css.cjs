'use strict';

const fs = require('node:fs');
const path = require('node:path');

/**
 * CASE-NERV-1288: Reads core console.css plus all lazy-loaded feature packages/*\/bundle.css
 * for static style-contract tests that verify CSS rules across core and split feature bundles.
 */
function readAllConsoleCss(uiRoot) {
  const webapp = path.join(uiRoot, 'shell-ui/src/main/webapp');
  const parts = [fs.readFileSync(path.join(webapp, 'console.css'), 'utf8')];
  const pkgDir = path.join(webapp, 'packages');
  if (fs.existsSync(pkgDir)) {
    for (const id of fs.readdirSync(pkgDir).sort()) {
      const cssFile = path.join(pkgDir, id, 'bundle.css');
      if (fs.existsSync(cssFile)) parts.push(fs.readFileSync(cssFile, 'utf8'));
    }
  }
  return parts.join('\n');
}

module.exports = { readAllConsoleCss };
