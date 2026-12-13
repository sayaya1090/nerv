const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('mobile agent dock expands to full-screen 100dvh sheet with slide-up/down transitions and keeps collapsed FAB', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );
  assert.match(css, /@keyframes dock-sheet-slide-up\s*\{[\s\S]*?translateY\(100%\)/);
  assert.match(css, /@keyframes dock-sheet-slide-down\s*\{[\s\S]*?translateY\(100%\)/);
  assert.match(css, /\.agent-dock:not\(\.collapsed\),\s*\.agent-dock\.pos-right:not\(\.collapsed\)\s*\{[\s\S]*?inset:\s*0;[\s\S]*?height:\s*100dvh;/);
  assert.match(css, /\.agent-dock:not\(\.collapsed\)\.is-opening,\s*\.agent-dock\.pos-right:not\(\.collapsed\)\.is-opening\s*\{[^}]*dock-sheet-slide-up 340ms/);
  assert.match(css, /\.agent-dock:not\(\.collapsed\)\.is-closing,\s*\.agent-dock\.pos-right:not\(\.collapsed\)\.is-closing\s*\{[^}]*dock-sheet-slide-down 260ms/);
  assert.match(css, /\.agent-dock\.collapsed,\s*\.agent-dock\.pos-right\.collapsed\s*\{[\s\S]*?right:\s*14px;/);
  assert.match(css, /#dock-expand,\s*#dock-position\s*\{\s*display:\s*none;\s*\}/);
});
