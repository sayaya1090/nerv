'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-793: ReleaseDetailCard and shell-ui wire predecessor_gap banner and one-click mergePredecessorRelease action', () => {
  const detailJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseDetailCard.java');
  const hostJava = read('nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java');
  const actionsJs = read('shell-ui/src/main/webapp/js/08-confirm-and-actions.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(detailJava, /obj\(row,\s*"predecessor_gap"\)/, 'ReleaseDetailCard must read predecessor_gap from release row');
  assert.match(detailJava, /id\s*=\s*"release-predecessor-gap-banner"/, 'ReleaseDetailCard must render #release-predecessor-gap-banner');
  assert.match(detailJava, /id\s*=\s*"merge-predecessor-release-btn"/, 'ReleaseDetailCard must render #merge-predecessor-release-btn');
  assert.match(detailJava, /Host\.mergePredecessorRelease\(/, 'ReleaseDetailCard button must invoke Host.mergePredecessorRelease');
  assert.match(hostJava, /void mergePredecessorRelease\(/, 'Host.java must declare mergePredecessorRelease bridge method');
  assert.match(actionsJs, /function mergePredecessorRelease\(/, '08-confirm-and-actions.js must implement mergePredecessorRelease');
  assert.match(actionsJs, /\/merge-predecessor"/, 'mergePredecessorRelease must POST to /api/releases/{id}/merge-predecessor');
  assert.match(bootJs, /mergePredecessorRelease/, '50-agent-dock-ui-and-boot.js must export mergePredecessorRelease');
  assert.ok(consoleJs.includes('function mergePredecessorRelease('), 'assembled console.js must include mergePredecessorRelease');
});
