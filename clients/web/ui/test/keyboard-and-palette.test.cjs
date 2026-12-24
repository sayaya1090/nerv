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
  assert.match(kbJs, /addEventListener\("keyup"[\s\S]*?(?:e\.key === "Control"|isControlKeyEvent\(e\))/, 'Control keyup must hide peek overlay');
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

test('CASE-NERV-535: Control key repeats do not cancel peek hold timer, rail targets strip ?ws= query & include #open-settings, and legend clears dock', () => {
  const kbJs = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/45-keyboard-and-palette.js'), 'utf8');
  const kbCss = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/css/45-keyboard-and-palette.css'), 'utf8');

  // CSS dock clearance & high z-index
  assert.match(kbCss, /\.shortcut-peek-overlay\s*\{[^}]*z-index:\s*1450;/s);
  assert.match(kbCss, /\.shortcut-peek-legend\s*\{[^}]*bottom:\s*max\(22px,\s*calc\(var\(--nerv-dock-clearance,\s*0px\)\s*\+\s*16px\)\);/s);

  // Behavioral simulation in vm: Control keydown(repeat:false) + multiple keydown(repeat:true) keeps timer & shows overlay
  const docListeners = new Map();
  const winListeners = new Map();
  const elementsById = new Map();
  const timers = [];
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
    };
    if (id) elementsById.set(id, el);
    return el;
  }

  const inboxLink = makeEl('md-navigation-rail-item', '', { href: '/inbox?ws=nerv' });
  const casesLink = makeEl('md-navigation-rail-item', '', { href: '/cases?ws=nerv' });
  const settingsBtn = makeEl('md-navigation-rail-item', 'open-settings', {});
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
    $: id => elementsById.get(id) || null,
    t: (_k, fb) => fb,
    zone: 'secure',
    dockOpen: false,
    setDockDrawerOpen: () => {},
    closeConfirm: () => {},
    go: () => {},
    menus: [],
    cache: {},
    dockSeats: [],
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

  // 1. Initial Control press schedules 250ms hold timer
  fireDoc('keydown', { key: 'Control', repeat: false, metaKey: false, altKey: false, shiftKey: false });
  assert.equal(timers.length, 1, 'initial Control keydown should schedule hold timer');
  assert.equal(timers[0].ms, 250);
  assert.equal(timers[0].cleared, false);

  // 2. Repeated Control keydown events while held MUST NOT cancel the timer
  fireDoc('keydown', { key: 'Control', repeat: true, metaKey: false, altKey: false, shiftKey: false });
  fireDoc('keydown', { key: 'Control', repeat: true, metaKey: false, altKey: false, shiftKey: false });
  assert.equal(timers.length, 1, 'Control repeats must not create duplicate timers');
  assert.equal(timers[0].cleared, false, 'Control repeats must NOT cancel peekHoldTimer');

  // 3. Fire timer -> overlay becomes visible with badges for ?ws=nerv links AND #open-settings
  timers[0].fn();
  const ov = elementsById.get('shortcut-peek-overlay');
  assert.ok(ov && ov.hidden === false, '#shortcut-peek-overlay must be visible after hold timer fires');
  const badgeTexts = ov.children.filter(c => c.className === 'shortcut-peek-badge').map(c => c.textContent);
  assert.ok(badgeTexts.includes('G I'), 'badge must match /inbox?ws=nerv link');
  assert.ok(badgeTexts.includes('G C'), 'badge must match /cases?ws=nerv link');
  assert.ok(badgeTexts.includes('G S'), 'badge must include #open-settings');

  // 4. Further Control repeats while active MUST NOT hide the overlay
  fireDoc('keydown', { key: 'Control', repeat: true, metaKey: false, altKey: false, shiftKey: false });
  assert.equal(ov.hidden, false, 'Control repeat while active must keep overlay open');

  // 5. Combo key (e.g. Ctrl+C) cancels overlay immediately
  fireDoc('keydown', { key: 'c', repeat: false, ctrlKey: true, metaKey: false, altKey: false, shiftKey: false, preventDefault() {} });
  assert.equal(ov.hidden, true, 'combo key must immediately hide peek overlay');

  // 6. Control keyup hides active overlay
  fireDoc('keydown', { key: 'Control', repeat: false, metaKey: false, altKey: false, shiftKey: false });
  timers[timers.length - 1].fn();
  assert.equal(ov.hidden, false);
  fireDoc('keyup', { key: 'Control' });
  assert.equal(ov.hidden, true, 'Control keyup must hide peek overlay');

  // 7. CASE-NERV-582: Korean IME reports e.key="Process" with physical e.code="ControlLeft"/"ControlRight"
  const prevTimers = timers.length;
  fireDoc('keydown', { key: 'Process', code: 'ControlLeft', repeat: false, metaKey: false, altKey: false, shiftKey: false });
  assert.equal(timers.length, prevTimers + 1, 'Korean IME ControlLeft keydown must schedule hold timer');
  fireDoc('keydown', { key: 'Process', code: 'ControlLeft', repeat: true, metaKey: false, altKey: false, shiftKey: false });
  assert.equal(timers[timers.length - 1].cleared, false, 'Korean IME ControlLeft repeat must NOT cancel hold timer');
  timers[timers.length - 1].fn();
  assert.equal(ov.hidden, false, '#shortcut-peek-overlay must open under Korean IME ControlLeft hold');
  fireDoc('keyup', { key: 'Process', code: 'ControlLeft' });
  assert.equal(ov.hidden, true, 'Korean IME ControlLeft keyup must hide peek overlay');
});

test('CASE-NERV-582: demo-smoke.cjs verifies Control hold-to-peek overlay in real Chromium', () => {
  const smoke = fs.readFileSync(path.join(uiRoot, 'demo/demo-smoke.cjs'), 'utf8');
  assert.match(smoke, /keyboard\.down\(['"]Control['"]\)/, 'demo-smoke.cjs must hold Control in Chromium');
  assert.match(smoke, /#shortcut-peek-overlay:not\(\[hidden\]\)/, 'demo-smoke.cjs must wait for visible #shortcut-peek-overlay');
  assert.match(smoke, /keyboard\.up\(['"]Control['"]\)/, 'demo-smoke.cjs must release Control and verify overlay hides');
});
