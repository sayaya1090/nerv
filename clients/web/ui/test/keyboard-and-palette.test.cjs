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

test('CASE-NERV-478 / CASE-NERV-626: global keyboard shortcuts use Alt+event.code, OS-aware formatting, and glassmorphism palette', () => {
  const kbJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/45-keyboard-and-palette.js'), 'utf8');
  const kbCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/45-keyboard-and-palette.css'), 'utf8');
  const dockBootJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js'), 'utf8');

  // Dock history wired to keydown & submit
  assert.match(dockBootJs, /dockInputHistory\.push\(dockHistoryKey\(\), question\)/, 'dock submit must push to dockInputHistory');
  assert.match(dockBootJs, /dockInputHistory\.navigate\(/, 'dock keydown must navigate dockInputHistory');

  // Global shortcut mappings, OS formatter & physical key resolver
  assert.match(kbJs, /function isMacPlatform\(/, 'must detect macOS vs Windows/Linux');
  assert.match(kbJs, /function formatShortcut\(/, 'must format shortcuts per OS');
  assert.match(kbJs, /function resolveShortcutKey\(/, 'must resolve physical e.code for IME & macOS Option');
  assert.match(kbJs, /function isEditableShortcutTarget\(/, 'must guard editable targets from single-key shortcuts');
  assert.match(kbJs, /MD-OUTLINED-TEXT-FIELD/, 'focus guard must include Material text fields');
  assert.match(kbJs, /resolvedKey === "k"/, 'must bind Cmd/Ctrl+K for command palette');
  assert.match(kbJs, /resolvedKey === "j"/, 'must bind Cmd/Ctrl+J for agent dock toggle');
  assert.match(kbJs, /SHORTCUT_ALT_NAV_ROUTES/, 'must define Alt+1..6 navigation routes');
  assert.match(kbJs, /resolvedKey === "\?"/, 'must bind ? for shortcut cheatsheet');

  // Alt hold-to-peek overlay (250ms debounce, keyup/blur/visibility cleanup)
  assert.match(kbJs, /PEEK_HOLD_MS\s*=\s*250/, 'Alt hold-to-peek must debounce 250ms');
  assert.match(kbJs, /addEventListener\("keyup"[\s\S]*?isAltKeyEvent\(e\)/, 'Alt keyup must hide peek overlay');
  assert.match(kbJs, /addEventListener\("blur"/, 'window blur must hide peek overlay');
  assert.match(kbJs, /addEventListener\("visibilitychange"/, 'visibilitychange must hide peek overlay');
  assert.match(kbJs, /shortcut-peek-overlay/, 'must render #shortcut-peek-overlay');
  assert.match(kbJs, /shortcut-hint-target/, 'must highlight targets with .shortcut-hint-target');

  // Glassmorphism command palette
  assert.match(kbJs, /id = "command-palette"/, 'must render #command-palette');
  assert.match(kbJs, /function buildCommandPaletteItems\(/, 'must build searchable command palette items');
  assert.match(kbCss, /\.command-palette-card[\s\S]*?backdrop-filter:\s*blur/, 'command palette must use glassmorphism blur');
  assert.match(kbCss, /\.shortcut-hint-target/, 'CSS must style .shortcut-hint-target highlight ring');
  assert.match(kbCss, /\.shortcut-peek-overlay\s*\{[^}]*z-index:\s*1450;/s);
  assert.match(kbCss, /\.shortcut-peek-legend\s*\{[^}]*bottom:\s*max\(22px,\s*calc\(var\(--nerv-dock-clearance,\s*0px\)\s*\+\s*16px\)\);/s);
});

test('CASE-NERV-626: macOS renders ⌥/⌘ labels, Alt hold executes immediately on digit press, and Korean IME/Option chars work', () => {
  const h = createShortcutHarness('MacIntel');

  // 1. Initial Alt press schedules 250ms hold timer; repeats do not cancel it
  h.fireDoc('keydown', { key: 'Alt', code: 'AltLeft', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  assert.equal(h.timers.length, 1);
  assert.equal(h.timers[0].ms, 250);
  h.fireDoc('keydown', { key: 'Alt', code: 'AltLeft', repeat: true, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  assert.equal(h.timers[0].cleared, false);

  // 2. Fire timer -> overlay renders macOS ⌥1, ⌥2, ⌥6, ⌘K, ⌘J badges
  h.timers[0].fn();
  const ov = h.elementsById.get('shortcut-peek-overlay');
  assert.ok(ov && ov.hidden === false, '#shortcut-peek-overlay must be visible after Alt hold');
  const macBadges = ov.children.filter(c => c.className === 'shortcut-peek-badge').map(c => c.textContent);
  assert.ok(macBadges.includes('⌥1'), `expected ⌥1 on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌥2'), `expected ⌥2 on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌥6'), `expected ⌥6 for #open-settings on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌘K'), `expected ⌘K on macOS, got ${JSON.stringify(macBadges)}`);
  assert.ok(macBadges.includes('⌘J'), `expected ⌘J on macOS, got ${JSON.stringify(macBadges)}`);

  // 3. While Alt is still held (peekActive), pressing Option+1 (macOS produces e.key="¡", e.code="Digit1") navigates immediately & hides overlay!
  let prevented = false;
  h.fireDoc('keydown', { key: '¡', code: 'Digit1', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false, preventDefault() { prevented = true; } });
  assert.equal(prevented, true, 'Alt+1 must preventDefault macOS special char');
  assert.equal(ov.hidden, true, 'Alt+1 while peeking must close peek overlay');
  assert.deepEqual(h.navigated, ['/inbox']);

  // 4. Korean IME ⌘K (e.key="ㅏ", e.code="KeyK") opens command palette
  h.fireDoc('keydown', { key: 'ㅏ', code: 'KeyK', isComposing: true, repeat: false, metaKey: true, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  const palette = h.elementsById.get('command-palette');
  assert.ok(palette && palette.hidden === false, 'Korean IME Cmd+K must open command palette');
  h.fireDoc('keydown', { key: 'Escape', preventDefault() {} });
  assert.equal(palette.hidden, true);

  // 5. Korean IME ⌘J (e.key="ㅓ", e.code="KeyJ") toggles agent dock
  h.fireDoc('keydown', { key: 'ㅓ', code: 'KeyJ', isComposing: true, repeat: false, metaKey: true, ctrlKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  assert.equal(h.getDockToggleCount(), 1, 'Korean IME Cmd+J must toggle agent dock');

  // 6. Option+/ (e.key="÷", e.code="Slash") opens cheatsheet
  h.fireDoc('keydown', { key: '÷', code: 'Slash', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false, preventDefault() {} });
  const sheet = h.elementsById.get('shortcut-cheatsheet');
  assert.ok(sheet && sheet.hidden === false, 'Option+/ must open shortcut cheatsheet');

  // 7. Korean IME Process event with code="AltLeft" opens & closes peek overlay
  h.fireDoc('keydown', { key: 'Escape', preventDefault() {} });
  const prevTimers = h.timers.length;
  h.fireDoc('keydown', { key: 'Process', code: 'AltLeft', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  assert.equal(h.timers.length, prevTimers + 1);
  h.timers[h.timers.length - 1].fn();
  assert.equal(ov.hidden, false);
  h.fireDoc('keyup', { key: 'Process', code: 'AltLeft' });
  assert.equal(ov.hidden, true);
});

test('CASE-NERV-626: Windows/Linux renders Alt+1..6 and Ctrl+K/J shortcut labels', () => {
  const h = createShortcutHarness('Win32');
  h.fireDoc('keydown', { key: 'Alt', code: 'AltLeft', repeat: false, metaKey: false, ctrlKey: false, altKey: true, shiftKey: false });
  h.timers[0].fn();
  const ov = h.elementsById.get('shortcut-peek-overlay');
  const winBadges = ov.children.filter(c => c.className === 'shortcut-peek-badge').map(c => c.textContent);
  assert.ok(winBadges.includes('Alt+1'), `expected Alt+1 on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Alt+2'), `expected Alt+2 on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Alt+6'), `expected Alt+6 on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Ctrl+K'), `expected Ctrl+K on Windows, got ${JSON.stringify(winBadges)}`);
  assert.ok(winBadges.includes('Ctrl+J'), `expected Ctrl+J on Windows, got ${JSON.stringify(winBadges)}`);
});

test('CASE-NERV-582 / CASE-NERV-626: demo-smoke.cjs verifies Alt hold-to-peek overlay in real Chromium', () => {
  const smoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.match(smoke, /keyboard\.down\(['"]Alt['"]\)/, 'demo-smoke.cjs must hold Alt in Chromium');
  assert.match(smoke, /#shortcut-peek-overlay:not\(\[hidden\]\)/, 'demo-smoke.cjs must wait for visible #shortcut-peek-overlay');
  assert.match(smoke, /keyboard\.up\(['"]Alt['"]\)/, 'demo-smoke.cjs must release Alt and verify overlay hides');
});
