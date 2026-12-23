'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readModuleJava } = require("./_java_module_reader.cjs");

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-398: /releases provides one-click copy buttons for candidate SHA and target branch/tag with execCommand fallback', () => {
  const relJava = readModuleJava(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java");
  assert.match(relJava, /appendCopyChip\([\s\S]*?"rel-branch-copy"/, 'Releases.java must render .rel-branch-copy chip');
  assert.match(relJava, /appendCopyChip\([\s\S]*?"rel-sha-copy"/, 'Releases.java must render .rel-sha-copy chip');
  assert.match(relJava, /navigator\.clipboard\.writeText/, 'copyToClipboard must use navigator.clipboard.writeText');
  assert.match(relJava, /execCommand\("copy"\)/, 'copyToClipboard must include execCommand("copy") fallback');
  assert.match(relJava, /releases\.copied/, 'copy button must show localized copied feedback');

  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.rel-branch-copy/);
  assert.match(css, /\.rel-copy-chip\.is-copied/);

  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'releases-ui/src/main/i18n/language.en.json'), 'utf8'));
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
  for (const k of ['releases.copied', 'releases.copyShaTip', 'releases.copyBranchTip']) {
    assert.ok(ko[k] && en[k], `missing symmetric releases i18n key ${k}`);
  }
});
