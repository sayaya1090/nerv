'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('console.css removes legacy checkbox .scanline-switch::after dot and aligns theme/scanline controls', () => {
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.doesNotMatch(css, /\.scanline-switch::after/, 'legacy .scanline-switch::after dot must be removed');
  assert.doesNotMatch(css, /\.scanline-switch:checked/, 'legacy .scanline-switch:checked rules must be removed');
  assert.match(css, /\.theme-control-box\s*\{[^}]*display:\s*flex;[^}]*align-items:\s*center;[^}]*min-height:\s*56px;/s);
});

test('Settings.java and shell-ui sync #theme icon after panel mounts into live DOM', () => {
  const settings = fs.readFileSync(path.join(uiRoot, 'settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java'), 'utf8');
  assert.match(
    settings,
    /panel\("settings-display",[^\n]+\);\s*Host\.syncPreferenceControls\(\);/,
    'Settings.java must call Host.syncPreferenceControls() after settings-display panel mounts into the live DOM'
  );
  const bootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');
  assert.match(
    bootJs,
    /syncPreferenceControls:\s*\(\)\s*=>\s*\{\s*applyStaticLabels\(\);\s*queueMicrotask\(applyStaticLabels\);\s*\}/,
    'syncPreferenceControls must also defer via queueMicrotask so staged panels receive theme toggle SVG icons'
  );
});
