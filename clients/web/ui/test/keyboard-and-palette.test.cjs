'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

function loadDockHistoryFactory() {
  const src = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/30-agent-dock-core.js'), 'utf8');
  const start = src.indexOf('function createDockInputHistory(');
  const end = src.indexOf('const dockInputHistory =', start);
  assert.ok(start > 0 && end > start, 'createDockInputHistory must exist in 30-agent-dock-core.js');
  const snippet = src.slice(start, end) + '\nmodule.exports = { createDockInputHistory };';
  const mod = { exports: {} };
  vm.runInNewContext(snippet, { module: mod, exports: mod.exports });
  return mod.exports.createDockInputHistory;
}

test('CASE-NERV-478: createDockInputHistory preserves draft, deduplicates, caps at 50, and protects multiline mid-line editing', () => {
  const createDockInputHistory = loadDockHistoryFactory();
  const storeMap = new Map();
  const memStorage = {
    getItem: k => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => storeMap.set(k, String(v)),
  };
  const h = createDockInputHistory(memStorage, 50);
  h.push('nerv:seat-1', 'first msg');
  h.push('nerv:seat-1', 'first msg'); // consecutive duplicate ignored
  h.push('nerv:seat-1', 'second msg');
  assert.deepEqual(Array.from(h.list('nerv:seat-1')), ['first msg', 'second msg']);

  // Multiline middle-line cursor must NOT hijack ArrowUp/ArrowDown
  assert.equal(h.navigate('nerv:seat-1', 'up', 'line1\nline2\nline3', 8, 8), null);
  assert.equal(h.navigate('nerv:seat-1', 'down', 'line1\nline2\nline3', 8, 8), null);

  // Starting from draft on first line walks backward and restores draft on ArrowDown
  assert.equal(h.navigate('nerv:seat-1', 'up', 'my draft', 0, 0), 'second msg');
  assert.equal(h.navigate('nerv:seat-1', 'up', 'second msg', 0, 0), 'first msg');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'first msg', 9, 9), 'second msg');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'second msg', 10, 10), 'my draft');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'my draft', 8, 8), null);

  // Cap at 50 entries
  for (let i = 0; i < 60; i++) h.push('nerv:seat-cap', `msg-${i}`);
  const capped = h.list('nerv:seat-cap');
  assert.equal(capped.length, 50);
  assert.equal(capped[0], 'msg-10');
  assert.equal(capped[49], 'msg-59');
});

test('CASE-NERV-478: global keyboard shortcuts, focus guard, Control hold-to-peek overlay, and glassmorphism command palette', () => {
  const kbJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/45-keyboard-and-palette.js'), 'utf8');
  const kbCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/45-keyboard-and-palette.css'), 'utf8');
  const dockBootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');

  // Dock history wired to keydown & submit
  assert.match(dockBootJs, /dockInputHistory\.push\(dockHistoryKey\(\), question\)/, 'dock submit must push to dockInputHistory');
  assert.match(dockBootJs, /dockInputHistory\.navigate\(/, 'dock keydown must navigate dockInputHistory');

  // Global shortcut mappings & focus guard
  assert.match(kbJs, /function isEditableShortcutTarget\(/, 'must guard editable targets from single-key shortcuts');
  assert.match(kbJs, /MD-OUTLINED-TEXT-FIELD/, 'focus guard must include Material text fields');
  assert.match(kbJs, /lowerKey === "k"/, 'must bind Cmd/Ctrl+K for command palette');
  assert.match(kbJs, /lowerKey === "j"/, 'must bind Cmd/Ctrl+J for agent dock toggle');
  assert.match(kbJs, /SHORTCUT_GO_MAP\s*=\s*\{[\s\S]*?i:\s*"\/inbox"[\s\S]*?s:\s*"\/settings"/, 'must define G sequence map');
  assert.match(kbJs, /e\.key === "\?"/, 'must bind ? for shortcut cheatsheet');

  // Control hold-to-peek overlay (250ms debounce, combo cancel, keyup/blur/visibility cleanup)
  assert.match(kbJs, /PEEK_HOLD_MS\s*=\s*250/, 'Control hold-to-peek must debounce 250ms');
  assert.match(kbJs, /if \(peekHoldTimer \|\| peekActive\) hideShortcutPeekOverlay\(\);/, 'combo keys must cancel peek overlay immediately');
  assert.match(kbJs, /addEventListener\("keyup"[\s\S]*?e\.key === "Control"/, 'Control keyup must hide peek overlay');
  assert.match(kbJs, /addEventListener\("blur"/, 'window blur must hide peek overlay');
  assert.match(kbJs, /addEventListener\("visibilitychange"/, 'visibilitychange must hide peek overlay');
  assert.match(kbJs, /shortcut-peek-overlay/, 'must render #shortcut-peek-overlay');
  assert.match(kbJs, /shortcut-hint-target/, 'must highlight targets with .shortcut-hint-target');

  // Glassmorphism command palette
  assert.match(kbJs, /id = "command-palette"/, 'must render #command-palette');
  assert.match(kbJs, /function buildCommandPaletteItems\(/, 'must build searchable command palette items');
  assert.match(kbCss, /\.command-palette-card[\s\S]*?backdrop-filter:\s*blur/, 'command palette must use glassmorphism blur');
  assert.match(kbCss, /\.shortcut-hint-target/, 'CSS must style .shortcut-hint-target highlight ring');
});
