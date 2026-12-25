const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-683: /releases removes duplicate ReleaseValueStream panel while preserving /cases active release workbench bar', () => {
  const vsPath = path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseValueStream.java');
  const relJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.equal(fs.existsSync(vsPath), false, 'ReleaseValueStream.java should be removed');
  assert.doesNotMatch(relJava, /ReleaseValueStream\.render/, 'Releases.java must not mount duplicate ReleaseValueStream');
  assert.match(casesJava, /id\s*=\s*"cases-release-workbench-bar"/, 'Cases.java must render #cases-release-workbench-bar linking to active releases');
  assert.doesNotMatch(cssPart, /\.vs-columns\s*\{/, '18-domain-hubs-and-drawers.css must not keep removed .vs-columns grid');
  assert.doesNotMatch(consoleCss, /\.delivery-value-stream\s*\{/, 'assembled console.css must not include removed .delivery-value-stream styles');
  assert.ok(consoleCss.includes('.cases-release-workbench-bar'), 'assembled console.css must keep .cases-release-workbench-bar styles');
});
