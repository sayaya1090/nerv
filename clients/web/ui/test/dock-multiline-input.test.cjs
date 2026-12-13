const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('dock-bar and dock-form use fixed border-radius and flex-end alignment for multiline dock-input', () => {
  const css = fs.readFileSync(
    path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'),
    'utf8'
  );

  const rightForm = css.match(/\.agent-dock\.pos-right:not\(\.collapsed\)\s+\.dock-form\s*\{[^}]*\}/);
  assert.ok(rightForm, 'right-docked .dock-form rule must exist');
  assert.match(rightForm[0], /border-radius:\s*22px;/);
  assert.doesNotMatch(rightForm[0], /corner-full|999/);

  const dockBar = css.match(/\n\.dock-bar\s*\{[^}]*\}/);
  assert.ok(dockBar, '.dock-bar rule must exist');
  assert.match(dockBar[0], /border-radius:\s*26px;/);
  assert.match(dockBar[0], /align-items:\s*flex-end;/);
  assert.doesNotMatch(dockBar[0], /corner-full|999/);

  const dockForm = css.match(/\n\.dock-form\s*\{[^}]*\}/);
  assert.ok(dockForm, '.dock-form rule must exist');
  assert.match(dockForm[0], /align-items:\s*flex-end;/);
});
