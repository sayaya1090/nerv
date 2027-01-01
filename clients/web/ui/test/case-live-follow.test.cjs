'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

const outputJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseOutputRenderer.java');
const pkgJson = JSON.parse(read('test/package.json'));

test('CASE-NERV-1568: CaseOutputRenderer pauses auto-follow on user scroll and preserves manual-off state', () => {
  assert.match(outputJava, /private boolean followManuallyDisabled = false;/);
  assert.match(outputJava, /data-log-follow-state/);
  assert.match(outputJava, /addEventListener\("scroll",\s*followScrollListener/);
  assert.match(outputJava, /addEventListener\("wheel",\s*followWheelListener/);
  assert.match(outputJava, /addEventListener\("touchstart",\s*followTouchStartListener/);
  assert.match(outputJava, /addEventListener\("touchmove",\s*followTouchMoveListener/);
  assert.match(outputJava, /addEventListener\("keydown",\s*followKeyDownListener/);
  assert.match(outputJava, /onPageCleanup\(this::unbindFollowListeners\)/);
  assert.match(outputJava, /scrollLiveToBottom\(liveEl\)/);
  assert.match(outputJava, /else if \(!followManuallyDisabled\)/);
});

test('CASE-NERV-1568: case-live-follow-browser.cjs is registered in both test and test:e2e scripts', () => {
  assert.match(pkgJson.scripts.test, /\bnode case-live-follow-browser\.cjs\b/);
  assert.match(pkgJson.scripts['test:e2e'], /\bnode case-live-follow-browser\.cjs\b/);
});
