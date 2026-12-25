const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-653: ReleaseValueStream renders 3-column Backlog -> Cases/PR -> Gates workbench in /releases and links from /cases', () => {
  const vsJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleaseValueStream.java');
  const relJava = read('releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java');
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(vsJava, /id\s*=\s*"delivery-value-stream"/, 'ReleaseValueStream must render #delivery-value-stream');
  for (const col of ['vs-col-backlog', 'vs-col-cases', 'vs-col-gates']) {
    assert.ok(vsJava.includes(col), `ReleaseValueStream must include ${col}`);
  }
  assert.doesNotMatch(relJava, /ReleaseValueStream\.render/, 'CASE-NERV-778: Releases.java must not mount redundant ReleaseValueStream panel');
  assert.match(casesJava, /id\s*=\s*"cases-release-workbench-bar"/, 'Cases.java must render #cases-release-workbench-bar linking to active releases');
  assert.match(cssPart, /\.vs-columns\s*\{/, '15-chips-markdown-overlays.css must define .vs-columns grid');
  assert.ok(consoleCss.includes('.delivery-value-stream'), 'assembled console.css must include .delivery-value-stream styles');
});
