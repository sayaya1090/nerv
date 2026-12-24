const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-683: /releases leads with ReleasePipelineGraph without redundant ReleaseValueStream, while /cases keeps release quick-switch bar', () => {
  const vsPath = path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseValueStream.java');
  const relJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const cssPart = read('shell-ui/src/main/webapp/css/15-chips-markdown-overlays.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.equal(fs.existsSync(vsPath), false, 'unused ReleaseValueStream.java must be removed');
  assert.doesNotMatch(relJava, /ReleaseValueStream\.render/, 'Releases.java must not mount redundant ReleaseValueStream');
  assert.match(relJava, /syncGraphSelectionFromUrl\(trimmedDetail, releases\);\s*if \(!releases\.isEmpty\(\) \|\| !projects\.isEmpty\(\)\)\s*\{\s*pipelineGraph\.renderReleaseGraph\(/s,
    'Releases.java must start with pipelineGraph.renderReleaseGraph at the top of /releases');
  assert.match(casesJava, /id\s*=\s*"cases-release-workbench-bar"/, 'Cases.java must keep #cases-release-workbench-bar linking to active releases');
  assert.doesNotMatch(cssPart, /\.delivery-value-stream\s*\{/, 'unused .delivery-value-stream CSS must be removed');
  assert.doesNotMatch(cssPart, /\.vs-columns\s*\{/, 'unused .vs-columns CSS must be removed');
  assert.ok(consoleCss.includes('.cases-release-workbench-bar'), 'assembled console.css must keep .cases-release-workbench-bar styles');
});
