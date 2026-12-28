'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('CASE-NERV-1057: dock pending messages and renderLiveActivityStream patch in-place without full DOM replacement', () => {
  const dockRender = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/48-agent-dock-render.js'), 'utf8');
  const dockCore = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  const dockBoot = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  const dockCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/40-agent-dock.css'), 'utf8');

  assert.match(dockRender, /function patchTurnProgressBar\(bar, turnState\)/);
  assert.match(dockRender, /function reconcileLiveStreamChildren\(container, nextNodes\)/);
  assert.match(dockRender, /function patchPendingDockMessageInPlace\(prevRow, msg\)/);
  assert.match(dockRender, /contentHost\.className = "dock-live-content";/);
  assert.match(dockRender, /if \(patchPendingDockMessageInPlace\(prev, msg\)\)/);
  assert.match(dockRender, /lastDockMetaSyncSig/);

  // Coalesced single-rAF live tail processing and single-rAF scrollDockToBottom
  assert.match(dockCore, /dockPendingLiveTails/);
  assert.match(dockCore, /dockLiveTailRaf/);
  assert.match(dockCore, /if \(!dockScrollRaf\)/);
  assert.match(dockBoot, /withDockScrollGuard\(\(\) => \{/);
  assert.match(dockCss, /overflow-anchor:\s*none;/);
});

test('CASE-NERV-1057: main-screen renderPanel swaps atomically via DocumentFragment and suppresses .nerv-card-updated blink on live streams', () => {
  const panelEngine = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/02-core-panel-engine.js'), 'utf8');
  const consoleJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.js'), 'utf8');

  assert.match(panelEngine, /function isLiveStreamPanelKey\(key\)/);
  assert.match(panelEngine, /const frag = document\.createDocumentFragment\(\);/);
  assert.match(panelEngine, /before\.replaceWith\(frag\);/);
  assert.match(panelEngine, /if \(isLiveStreamPanelKey\(key\)\) continue;/);
  assert.match(panelEngine, /!el\.querySelector\?\.\("\.nerv-live-activity"\)/);
  assert.ok(consoleJs.includes('function patchPendingDockMessageInPlace('), 'assembled console.js must include patchPendingDockMessageInPlace');
  assert.ok(consoleJs.includes('function isLiveStreamPanelKey('), 'assembled console.js must include isLiveStreamPanelKey');
});
