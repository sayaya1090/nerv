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

function createShortcutHarness(platform = 'MacIntel') {
  const kbJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/45-keyboard-and-palette.js'), 'utf8');
  const docListeners = new Map();
  const winListeners = new Map();
  const elementsById = new Map();
  const timers = [];
  const navigated = [];
  let dockToggleCount = 0;
  let nextTimerId = 1;

  function makeEl(tag, id = '', attrs = {}) {
    const classes = new Set();
    const children = [];
    const el = {
      tagName: tag.toUpperCase(),
      id,
      hidden: false,
      isConnected: true,
      style: {},
      textContent: '',
      className: '',
      children,
      classList: {
        add: c => classes.add(c),
        remove: c => classes.delete(c),
        contains: c => classes.has(c),
      },
      getAttribute: k => (k in attrs ? attrs[k] : null),
      setAttribute: (k, v) => { attrs[k] = String(v); },
      getBoundingClientRect: () => ({ left: 12, top: 20, width: 48, height: 32 }),
      appendChild: child => {
        children.push(child);
        if (child.id) elementsById.set(child.id, child);
        return child;
      },
      append: (...nodes) => { for (const n of nodes) el.appendChild(n); },
      replaceChildren: () => { children.length = 0; },
      addEventListener: () => {},
      focus: () => {},
    };
    if (id) elementsById.set(id, el);
    return el;
  }

  const inboxLink = makeEl('md-navigation-rail-item', '', { href: '/inbox?ws=nerv' });
  const casesLink = makeEl('md-navigation-rail-item', '', { href: '/cases?ws=nerv' });
  const settingsBtn = makeEl('md-navigation-rail-item', 'open-settings', {});
  const wsEl = makeEl('md-outlined-select', 'active-workspace', {});
  const dockBtn = makeEl('button', 'dock-toggle', {});
  const body = makeEl('body');

  const fakeDoc = {
    hidden: false,
    body,
    createElement: tag => makeEl(tag),
    querySelectorAll: sel => (sel.includes('#railNav') ? [inboxLink, casesLink] : []),
    querySelector: () => null,
    addEventListener: (type, fn) => {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
  };
  const fakeWin = {
    innerWidth: 1440,
    addEventListener: (type, fn) => {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
  };

  const sandbox = {
    document: fakeDoc,
    window: fakeWin,
    navigator: { platform, userAgent: platform },
    $: id => elementsById.get(id) || null,
    t: (_k, fb) => fb,
    zone: 'secure',
    dockOpen: false,
    setDockDrawerOpen: next => { sandbox.dockOpen = next; dockToggleCount++; },
    closeConfirm: () => {},
    go: dest => navigated.push(dest),
    menus: [],
    cache: {},
    dockSeats: [],
    mountedOutput: null,
    mountedReleases: null,
    setTimeout: (fn, ms) => {
      const id = nextTimerId++;
      timers.push({ id, fn, ms, cleared: false });
      return id;
    },
    clearTimeout: id => {
      const entry = timers.find(item => item.id === id);
      if (entry) entry.cleared = true;
    },
  };

  vm.runInNewContext(kbJs, sandbox);

  const fireDoc = (type, evt) => {
    for (const fn of (docListeners.get(type) || [])) fn(evt);
  };

  return {
    sandbox,
    elementsById,
    timers,
    navigated,
    getDockToggleCount: () => dockToggleCount,
    fireDoc,
    settingsBtn,
    wsEl,
    dockBtn,
  };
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
  h.push('nerv:seat-1', 'first msg');
  h.push('nerv:seat-1', 'second msg');
  assert.deepEqual(Array.from(h.list('nerv:seat-1')), ['first msg', 'second msg']);

  assert.equal(h.navigate('nerv:seat-1', 'up', 'line1\nline2\nline3', 8, 8), null);
  assert.equal(h.navigate('nerv:seat-1', 'down', 'line1\nline2\nline3', 8, 8), null);

  assert.equal(h.navigate('nerv:seat-1', 'up', 'my draft', 0, 0), 'second msg');
  assert.equal(h.navigate('nerv:seat-1', 'up', 'second msg', 0, 0), 'first msg');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'first msg', 9, 9), 'second msg');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'second msg', 10, 10), 'my draft');
  assert.equal(h.navigate('nerv:seat-1', 'down', 'my draft', 8, 8), null);

  for (let i = 0; i < 60; i++) h.push('nerv:seat-cap', `msg-${i}`);
  const capped = h.list('nerv:seat-cap');
  assert.equal(capped.length, 50);
  assert.equal(capped[0], 'msg-10');
  assert.equal(capped[49], 'msg-59');
});

test('CASE-NERV-478 / CASE-NERV-626: global keyboard shortcuts wire resolveShortcutKey, G-sequence, Alt+1..6, OS labels, and hold-to-peek', () => {
  const kbJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/45-keyboard-and-palette.js'), 'utf8');
  const kbCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/45-keyboard-and-palette.css'), 'utf8');
  const dockBootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');

  assert.match(dockBootJs, /dockInputHistory\.push\(dockHistoryKey\(\), question\)/, 'dock submit must push to dockInputHistory');
  assert.match(dockBootJs, /dockInputHistory\.navigate\(/, 'dock keydown must navigate dockInputHistory');

  assert.match(kbJs, /function isMacPlatform\(/, 'must detect macOS vs Windows/Linux');
  assert.match(kbJs, /function formatShortcut\(/, 'must format shortcuts per OS');
  assert.match(kbJs, /function resolveShortcutKey\(/, 'must resolve physical e.code for IME & macOS Option');
  assert.match(kbJs, /function isEditableShortcutTarget\(/, 'must guard editable targets from single-key shortcuts');
  assert.match(kbJs, /MD-OUTLINED-TEXT-FIELD/, 'focus guard must include Material text fields');
  assert.match(kbJs, /resolvedKey === "k"/, 'must bind Cmd/Ctrl+K for command palette');
  assert.match(kbJs, /resolvedKey === "j"/, 'must bind Cmd/Ctrl+J for agent dock toggle');
  assert.match(kbJs, /SHORTCUT_GO_MAP\s*=\s*\{[\s\S]*?i:\s*"\/inbox"[\s\S]*?s:\s*"\/settings"/, 'must define G sequence map');
  assert.match(kbJs, /SHORTCUT_ALT_NAV_ROUTES/, 'must define Alt+1..6 navigation routes');
  assert.match(kbJs, /resolvedKey === "\?"/, 'must bind ? for shortcut cheatsheet');

  assert.match(kbJs, /PEEK_HOLD_MS\s*=\s*250/, 'hold-to-peek must debounce 250ms');
  assert.match(kbJs, /addEventListener\("keyup"[\s\S]*?isPeekHoldKeyEvent\(e\)/, 'Control/Alt keyup must hide peek overlay');
  assert.match(kbJs, /addEventListener\("blur"/, 'window blur must hide peek overlay');
  assert.match(kbJs, /addEventListener\("visibilitychange"/, 'visibilitychange must hide peek overlay');
  assert.match(kbJs, /shortcut-peek-overlay/, 'must render #shortcut-peek-overlay');
  assert.match(kbJs, /shortcut-hint-target/, 'must highlight targets with .shortcut-hint-target');

  assert.match(kbJs, /id = "command-palette"/, 'must render #command-palette');
  assert.match(kbJs, /function buildCommandPaletteItems\(/, 'must build searchable command palette items');
  assert.match(kbCss, /\.command-palette-card[\s\S]*?backdrop-filter:\s*blur/, 'command palette must use glassmorphism blur');
  assert.match(kbCss, /\.shortcut-hint-target/, 'CSS must style .shortcut-hint-target highlight ring');
  assert.match(kbCss, /\.shortcut-peek-overlay\s*\{[^}]*z-index:\s*1450;/s);
  assert.match(kbCss, /\.shortcut-peek-legend\s*\{[^}]*bottom:\s*max\(22px,\s*calc\(var\(--nerv-dock-clearance,\s*0px\)\s*\+\s*16px\)\);/s);
});

test('CASE-NERV-626: Korean IME G->I/C/R/H/A/S, Cmd/Ctrl+K/J, ?, and Control hold immediate execution work reliably', () => {
  const h = createShortcutHarness('MacIntel');

  // 1. Korean IME G -> I (e.key="ㅎ"/code="KeyG" -> e.key="ㅑ"/code="KeyI", with isComposing=true on non-editable body)
  h.fireDoc('keydown', { key: 'ㅎ', code: 'KeyG', isComposing: true, repeat: false, metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  h.fireDoc('keydown', { key: 'ㅑ', code: 'KeyI', isComposing: true, repeat: false, metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  assert.deepEqual(h.navigated, ['/inbox'], 'Korean IME KeyG -> KeyI must navigate to /inbox');

  // 2. Korean IME Cmd+K (e.key="ㅏ", code="KeyK") opens command palette
  h.fireDoc('keydown', { key: 'ㅏ', code: 'KeyK', isComposing: true, repeat: false, metaKey: true, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  const palette = h.elementsById.get('command-palette');
  assert.ok(palette && palette.hidden === false, 'Korean IME Cmd+K must open command palette');
  h.fireDoc('keydown', { key: 'Escape', preventDefault() {} });
  assert.equal(palette.hidden, true);

  // 3. Korean IME Cmd+J (e.key="ㅓ", code="KeyJ") toggles agent dock
  h.fireDoc('keydown', { key: 'ㅓ', code: 'KeyJ', isComposing: true, repeat: false, metaKey: true, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  assert.equal(h.getDockToggleCount(), 1, 'Korean IME Cmd+J must toggle agent dock');

  // 4. Control hold-to-peek (including Korean IME Process/ControlLeft) + immediate navigation on Control+C while peekActive
  const prevTimers = h.timers.length;
  h.fireDoc('keydown', { key: 'Process', code: 'ControlLeft', repeat: false, metaKey: false, ctrlKey: true, altKey: false, shiftKey: false });
  assert.equal(h.timers.length, prevTimers + 1);
  h.fireDoc('keydown', { key: 'Process', code: 'ControlLeft', repeat: true, metaKey: false, ctrlKey: true, altKey: false, shiftKey: false });
  assert.equal(h.timers[h.timers.length - 1].cleared, false);
  h.timers[h.timers.length - 1].fn();
  const ov = h.elementsById.get('shortcut-peek-overlay');
  assert.ok(ov && ov.hidden === false, 'Control hold must open #shortcut-peek-overlay');

  // Press C while still holding Control (peekActive) -> immediately navigates to /cases and hides overlay!
  h.fireDoc('keydown', { key: 'ㅊ', code: 'KeyC', repeat: false, metaKey: false, ctrlKey: true, altKey: false, shiftKey: false, preventDefault() {} });
  assert.equal(ov.hidden, true, 'Control+C while peeking must close peek overlay');
  assert.deepEqual(h.navigated, ['/inbox', '/cases'], 'Control+C while peeking must immediately navigate to /cases');

  // Press ? (Shift+Slash) while holding Control (peekActive) -> opens cheatsheet!
  h.fireDoc('keydown', { key: 'Control', code: 'ControlLeft', repeat: false, metaKey: false, ctrlKey: true, altKey: false, shiftKey: false });
  h.timers[h.timers.length - 1].fn();
  assert.equal(ov.hidden, false);
  h.fireDoc('keydown', { key: '?', code: 'Slash', repeat: false, metaKey: false, ctrlKey: true, altKey: false, shiftKey: true, preventDefault() {} });
  const sheet = h.elementsById.get('shortcut-cheatsheet');
  assert.ok(sheet && sheet.hidden === false, 'Control+? while peeking must open shortcut cheatsheet');
  assert.equal(ov.hidden, true);
  h.fireDoc('keydown', { key: 'Escape', preventDefault() {} });

  // Control keyup hides active overlay
  h.fireDoc('keydown', { key: 'Control', code: 'ControlLeft', repeat: false, metaKey: false, ctrlKey: true, altKey: false, shiftKey: false });
  h.timers[h.timers.length - 1].fn();
  assert.equal(ov.hidden, false);
  h.fireDoc('keyup', { key: 'Control', code: 'ControlLeft' });
  assert.equal(ov.hidden, true);
});

test('CASE-NERV-626: Alt(⌥) hold + Alt+1..6/Alt+/ work with macOS Option chars and render OS-specific labels (macOS vs Windows)', () => {
  // macOS
  const mac = createShortcutHarness('MacIntel');
  mac.fireDoc('keydown', { key: 'Alt', code: 'AltLeft', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  mac.timers[0].fn();
  const macOv = mac.elementsById.get('shortcut-peek-overlay');
  assert.ok(macOv && macOv.hidden === false);
  const macBadges = macOv.children.filter(c => c.className === 'shortcut-peek-badge').map(c => c.textContent);
  assert.ok(macBadges.includes('⌥1'), `expected ⌥1 on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌥6'), `expected ⌥6 on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌘K'), `expected ⌘K on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌘J'), `expected ⌘J on macOS, got ${JSON.stringify(macBadges)}`);

  let prevented = false;
  mac.fireDoc('keydown', { key: '¡', code: 'Digit1', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  assert.equal(macOv.hidden, true);
  assert.deepEqual(mac.navigated, ['/inbox']);

  mac.fireDoc('keydown', { key: '÷', code: 'Slash', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false, preventDefault() {} });
  assert.equal(mac.elementsById.get('shortcut-cheatsheet')?.hidden, false);

  // Windows/Linux
  const win = createShortcutHarness('Win32');
  win.fireDoc('keydown', { key: 'Alt', code: 'AltLeft', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  win.timers[0].fn();
  const winOv = win.elementsById.get('shortcut-peek-overlay');
  const winBadges = winOv.children.filter(c => c.className === 'shortcut-peek-badge').map(c => c.textContent);
  assert.ok(winBadges.includes('Alt+1'), `expected Alt+1 on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Alt+6'), `expected Alt+6 on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Ctrl+K'), `expected Ctrl+K on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Ctrl+J'), `expected Ctrl+J on Windows, got ${JSON.stringify(winBadges)}`);
});

test('CASE-NERV-582 / CASE-NERV-626: demo-smoke.cjs verifies Control hold-to-peek overlay in real Chromium', () => {
  const smoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.match(smoke, /keyboard\.down\(['"]Control['"]\)/, 'demo-smoke.cjs must hold Control in Chromium');
  assert.match(smoke, /#shortcut-peek-overlay:not\(\[hidden\]\)/, 'demo-smoke.cjs must wait for visible #shortcut-peek-overlay');
  assert.match(smoke, /keyboard\.up\(['"]Control['"]\)/, 'demo-smoke.cjs must release Control and verify overlay hides');
});
