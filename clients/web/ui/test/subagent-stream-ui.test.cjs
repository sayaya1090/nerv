const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.js and console.css wire subagent stream blocks and status badges', () => {
  const js = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(js, /\[subagent:start\]/);
  assert.match(js, /\[subagent:done\]/);
  assert.match(js, /\[subagent:fail\]/);
  assert.match(js, /dock-subagent-row/);
  assert.match(js, /dock-subagent-badge/);
  assert.match(js, /t\("dock\.subagentRunning"/);
  assert.match(js, /t\("dock\.subagentDone"/);
  assert.match(js, /t\("dock\.subagentFail"/);
  assert.match(css, /\.dock-subagent-row\s*\{/);
  assert.match(css, /\.dock-subagent-badge\s*\{/);
});

test('View.java and i18n JSON declare symmetric subagent labels', () => {
  const viewJava = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/View.java'), 'utf8');
  assert.match(viewJava, /\[subagent:start\]/);
  assert.match(viewJava, /\[subagent:done\]/);
  assert.match(viewJava, /\[subagent:fail\]/);

  for (const [dir, keys] of [
    ['shell-ui/src/main/i18n', ['dock.subagentRunning', 'dock.subagentDone', 'dock.subagentFail']],
    ['ui-components/src/main/i18n', ['cases.subagentRunning', 'cases.subagentDone', 'cases.subagentFail']],
  ]) {
    const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, dir, 'language.ko.json'), 'utf8'));
    const en = JSON.parse(fs.readFileSync(path.join(uiRoot, dir, 'language.en.json'), 'utf8'));
    for (const k of keys) {
      assert.ok(typeof ko[k] === 'string' && ko[k].length > 0, `missing ko key ${k} in ${dir}`);
      assert.ok(typeof en[k] === 'string' && en[k].length > 0, `missing en key ${k} in ${dir}`);
    }
  }
});
