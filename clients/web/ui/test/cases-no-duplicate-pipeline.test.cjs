const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

test('CASE-NERV-680: /cases omits redundant dynamicCasePipeline while retaining SquadMatrix and kanbanBoard', () => {
  const casesJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/Cases.java');
  const demoSmoke = read('demo/demo-smoke.cjs');
  const consoleE2E = read('test/console.cjs');

  assert.doesNotMatch(casesJava, /dynamicCasePipeline\s*\(/, 'Cases.java must not render duplicate dynamicCasePipeline');
  assert.doesNotMatch(casesJava, /panel\("pipeline"/, 'Cases.java must not register redundant pipeline panel');
  assert.match(casesJava, /panel\("squads",\s*\(\)\s*->\s*SquadMatrix\.render\(/, 'Cases.java must retain SquadMatrix panel');
  assert.match(casesJava, /kanbanBoard\(/, 'Cases.java must retain kanbanBoard');
  assert.doesNotMatch(demoSmoke, /\.stage-pipeline\s+\.pipeline-chip/, 'demo-smoke.cjs must not wait for removed .stage-pipeline');
  assert.doesNotMatch(consoleE2E, /\.stage-pipeline\s+\.pipeline-chip/, 'console.cjs must not wait for removed .stage-pipeline');
});
