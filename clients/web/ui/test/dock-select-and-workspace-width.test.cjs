'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

test('CASE-NERV-319: index.html has no native <select> and uses md-outlined-select popover for dock pickers', () => {
  const html = read('shell-ui/src/main/webapp/index.html');
  assert.doesNotMatch(html, /<select\b/i, 'index.html must not contain any native <select> element');
  assert.match(html, /<md-outlined-select\b[^>]*id="dock-seat"[^>]*menu-positioning="popover"/, '#dock-seat must be an md-outlined-select with menu-positioning="popover"');
  assert.match(html, /<md-outlined-select\b[^>]*id="dock-destination"[^>]*menu-positioning="popover"/, '#dock-destination must be an md-outlined-select with menu-positioning="popover"');
});

test('CASE-NERV-319: dock pickers populate md-select-option and sync selected attribute in console.js', () => {
  for (const rel of [
    'shell-ui/src/main/webapp/js/31-agent-dock-sync.js',
    'shell-ui/src/main/webapp/console.js',
  ]) {
    const js = read(rel);
    assert.match(js, /function makeDockMdSelectOption\(/, `${rel} must define makeDockMdSelectOption`);
    assert.match(js, /function syncDockMdSelectValue\(/, `${rel} must define syncDockMdSelectValue`);
  }
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  assert.doesNotMatch(bootJs, /new Option\(/, 'syncDockDestination must use md-select-option instead of native Option');
  assert.doesNotMatch(bootJs, /selectedOptions/, 'syncDockDestination must not rely on native select.selectedOptions');
  assert.match(bootJs, /destination\.addEventListener\("change"/, 'dock-destination must bind change listener via addEventListener');
  assert.match(bootJs, /seatSel\.addEventListener\("change"/, 'dock-seat must bind change listener via addEventListener');
});

test('CASE-NERV-319: computeWorkspacePickerWidthPx scales cleanly for short, long, and CJK workspace names', () => {
  const src = read('shell-ui/src/main/webapp/js/06-mobile-context-and-workspace.js');
  const m = src.match(/function computeWorkspacePickerWidthPx\(label\)\s*\{[\s\S]*?\n  \}/);
  assert.ok(m, 'computeWorkspacePickerWidthPx must exist in 06-mobile-context-and-workspace.js');
  const ctx = vm.createContext({});
  vm.runInContext(`${m[0]}\n__fn = computeWorkspacePickerWidthPx;`, ctx);
  const fn = ctx.__fn;

  assert.equal(fn(''), 160);
  assert.equal(fn('nerv'), 160);
  const medium = fn('커머스 백엔드 플랫폼');
  assert.ok(medium > 180 && medium < 380, `expected medium CJK name width between 180 and 380, got ${medium}`);
  assert.equal(fn('아주아주아주긴엔터프라이즈통합플랫폼워크스페이스이름입니다'), 380);
});

test('CASE-NERV-785: opening agent dock auto-syncs default companion (#dock-seat) and virtual session (#dock-destination) displayText', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js') + '\n' + read('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const bundledJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(coreJs, /function ensureDockSelectionSynced\(\)/, 'must define ensureDockSelectionSynced helper');
  assert.match(coreJs, /if \(dockOpen\) \{[\s\S]*?ensureDockSelectionSynced\(\);/, 'setDockDrawerOpen(true) must sync seat and destination selection');
  assert.match(coreJs, /sel\.updateComplete\.then\(/, 'syncDockMdSelectValue must re-sync selection after md-outlined-select updateComplete');
  assert.match(coreJs, /sel\.displayText !== labelText/, 'syncDockMdSelectValue must sync displayText so visible label is never blank');

  const resolveDefaultIdx = coreJs.indexOf('dockSeatId = dockSeats[0]?.seat_id || "";');
  const replaceChildrenIdx = coreJs.indexOf('sel.replaceChildren();', coreJs.indexOf('function applyDockSeatsRefreshResult'));
  assert.ok(resolveDefaultIdx > 0 && replaceChildrenIdx > resolveDefaultIdx, 'applyDockSeatsRefreshResult must resolve default dockSeatId before populating #dock-seat options');
  assert.ok(bundledJs.includes('function ensureDockSelectionSynced()'), 'assembled console.js must include ensureDockSelectionSynced');
});

test('CASE-NERV-820: workspace picker width, dock-seat 36px height, overflow, and mobile fixed menu-positioning are verified in real Chromium E2E', () => {
  const e2e = read('test/e2e-console-regressions.cjs');
  assert.match(e2e, /desktop #active-workspace width out of bounds/);
  assert.match(e2e, /desktop #dock-seat height must be ~36px/);
  assert.match(e2e, /desktop #dock-seat must not overflow/);
  assert.match(e2e, /#dock-seat must switch menu-positioning to fixed on mobile/);
  assert.match(e2e, /#dock-destination must switch menu-positioning to fixed on mobile/);
});

test('CASE-NERV-824: #dock-destination keeps right padding, 2-line supporting-text options, title tooltip, and flexible mobile layout', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js') + '\n' + read('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const e2e = read('test/e2e-console-regressions.cjs');

  assert.match(dockCss, /md-outlined-select#dock-destination\s*\{[\s\S]*?max-width:\s*min\(240px,\s*100%\)/);
  assert.match(dockCss, /--md-menu-item-leading-space:\s*14px;/);
  assert.match(dockCss, /--md-menu-item-trailing-space:\s*16px;/);
  assert.doesNotMatch(dockCss, /max-width:\s*136px;/, 'mobile .dock-seat must not be cramped to 136px');
  assert.match(guardJs, /:host\(\.dock-seat\)\s+#label\s*\{[^}]*padding-inline-end:\s*8px\s*!important;/s);
  assert.match(guardJs, /:host\(\.dock-seat\)\s+md-menu\s*\{[^}]*max-width:\s*min\(360px,\s*calc\(100vw - 24px\)\)\s*!important;/s);
  assert.match(coreJs, /function makeDockMdSelectOption\(value, label, selected = false, supportingText = ""\)/);
  assert.match(coreJs, /sup\.setAttribute\("slot", "supporting-text"\)/);
  assert.match(e2e, /Suite4 mobile 375px: #dock-destination must expand beyond cramped 136px cap/);
});

test('CASE-NERV-1093: mobile dock pickers sync menu width/max-width to trigger geometry, clear .is-opening transform, align 44px field height, and reposition on viewport changes', () => {
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const mobileCss = read('shell-ui/src/main/webapp/css/60-mobile-actions.css');
  const bundleJs = read('shell-ui/src/main/webapp/console.js');

  assert.match(bootJs, /const syncDockPickerMenuGeometry = picker => \{/);
  assert.match(bootJs, /dockEl\?\.classList\.contains\("is-opening"\)/);
  assert.match(bootJs, /--__menu-min-width/);
  assert.match(bootJs, /--__menu-max-width/);
  assert.match(bootJs, /const repositionOpenDockPickers = \(\) => \{/);
  assert.match(bootJs, /window\.visualViewport\?\.addEventListener\?\.\("resize", repositionOpenDockPickers\)/);
  assert.match(guardJs, /@media\s*\(max-width:\s*720px\)\s*\{[\s\S]*?:host\(\.dock-seat\)\s+\.field\s*\{[^}]*height:\s*var\(--nerv-touch-size,\s*44px\)\s*!important;/s);
  assert.match(guardJs, /min-width:\s*var\(--__menu-min-width,\s*100%\)\s*!important;/);
  assert.match(guardJs, /max-width:\s*var\(--__menu-max-width,\s*min\(360px,\s*calc\(100vw - 24px\)\)\)\s*!important;/);
  assert.match(mobileCss, /\.dock-bar\s+\.dock-seat\s*\{[^}]*height:\s*var\(--nerv-touch-size\);/s);
  assert.ok(bundleJs.includes('const syncDockPickerMenuGeometry = picker =>'), 'assembled console.js must include syncDockPickerMenuGeometry');
});

test('CASE-NERV-1148: #dock-seat options render per-seat unread badges (slot="end", 99+ cap, 0 hidden), preserve display-text, and sync read state with #dock-badge', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
  const syncJs = read('shell-ui/src/main/webapp/js/31-agent-dock-sync.js');
  const fmtJs = read('shell-ui/src/main/webapp/js/41-dock-activity-format.js');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');

  assert.match(dockCss, /\.dock-seat-unread-badge\s*\{/, '40-agent-dock.css must style .dock-seat-unread-badge');
  assert.match(dockCss, /md-outlined-select#dock-seat\.has-unread-others/, '40-agent-dock.css must style #dock-seat.has-unread-others hint');

  const extractFn = (src, name) => {
    const m = src.match(new RegExp(`function ${name}\\([^)]*\\)\\s*\\{[\\s\\S]*?\\n  \\}`));
    assert.ok(m, `${name} must exist`);
    return m[0];
  };

  function makeFakeEl(tag) {
    const attrs = new Map();
    const classes = new Set();
    const el = {
      tagName: tag.toUpperCase(),
      children: [],
      dataset: {},
      hidden: false,
      title: '',
      displayText: '',
      _textContent: '',
      className: '',
      classList: {
        toggle(c, force) {
          const on = force === undefined ? !classes.has(c) : Boolean(force);
          if (on) classes.add(c); else classes.delete(c);
          el.className = Array.from(classes).join(' ');
          return on;
        },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) {
        attrs.set(k, String(v));
        if (k === 'class') { classes.clear(); String(v).split(/\s+/).filter(Boolean).forEach(c => classes.add(c)); }
      },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      append(...nodes) {
        for (const n of nodes) {
          n.parentNode = el;
          el.children.push(n);
        }
      },
      remove() {
        if (!el.parentNode) return;
        const idx = el.parentNode.children.indexOf(el);
        if (idx >= 0) el.parentNode.children.splice(idx, 1);
        el.parentNode = null;
      },
      querySelector(sel) {
        for (const c of el.children) {
          if (sel === '.dock-seat-unread-badge' && (c.className.includes('dock-seat-unread-badge') || c.classList.contains('dock-seat-unread-badge'))) return c;
          if (sel === '[slot="headline"]' && c.getAttribute('slot') === 'headline') return c;
        }
        return null;
      },
      querySelectorAll(sel) {
        if (sel === 'md-select-option') return el.children.filter(c => c.tagName === 'MD-SELECT-OPTION');
        return [];
      },
      get textContent() {
        if (el.children.length === 0) return el._textContent;
        return el.children.map(c => c.textContent).join('');
      },
      set textContent(v) { el._textContent = String(v ?? ''); el.children = []; }
    };
    return el;
  }

  const badgeEl = makeFakeEl('span');
  const countEl = makeFakeEl('span');
  const seatSel = makeFakeEl('md-outlined-select');
  const byId = { 'dock-badge': badgeEl, 'dock-drawer-count': countEl, 'dock-seat': seatSel };

  const ctx = vm.createContext({
    $: (id) => byId[id] || null,
    document: { createElement: (tag) => makeFakeEl(tag) },
    t: (_k, fallback, params) => {
      let out = fallback;
      if (params) for (const [k, v] of Object.entries(params)) out = out.replaceAll(`{${k}}`, String(v));
      return out;
    },
    dockUnreadBySeat: Object.create(null),
    dockSeatId: 'seat-alpha',
    dockOpen: true,
    getDockMessages: () => []
  });

  vm.runInContext([
    extractFn(coreJs, 'formatDockUnreadCount'),
    extractFn(coreJs, 'totalUnreadDockCount'),
    extractFn(coreJs, 'markDockSeatRead'),
    extractFn(syncJs, 'makeDockMdSelectOption'),
    extractFn(fmtJs, 'syncDockSeatUnreadBadges'),
    extractFn(fmtJs, 'updateDockHeaderCounts'),
  ].join('\n'), ctx);

  // formatDockUnreadCount edge cases
  assert.equal(ctx.formatDockUnreadCount(0), '');
  assert.equal(ctx.formatDockUnreadCount(-3), '');
  assert.equal(ctx.formatDockUnreadCount(1), '1');
  assert.equal(ctx.formatDockUnreadCount(99), '99');
  assert.equal(ctx.formatDockUnreadCount(100), '99+');
  assert.equal(ctx.formatDockUnreadCount(250), '99+');

  // Populate 3 seat options
  seatSel.append(
    ctx.makeDockMdSelectOption('seat-alpha', 'Alpha', true),
    ctx.makeDockMdSelectOption('seat-beta', 'Beta', false),
    ctx.makeDockMdSelectOption('seat-gamma', 'Gamma', false)
  );
  const [optA, optB, optG] = seatSel.querySelectorAll('md-select-option');

  // Unread on other seats: beta=3, gamma=120
  ctx.dockUnreadBySeat['seat-beta'] = 3;
  ctx.dockUnreadBySeat['seat-gamma'] = 120;
  ctx.updateDockHeaderCounts();

  assert.equal(badgeEl.hidden, false);
  assert.equal(badgeEl.textContent, '99+');
  assert.equal(optA.querySelector('.dock-seat-unread-badge'), null);
  assert.equal(optB.querySelector('.dock-seat-unread-badge').textContent, '3');
  assert.equal(optB.querySelector('.dock-seat-unread-badge').getAttribute('slot'), 'end');
  assert.equal(optB.getAttribute('display-text'), 'Beta');
  assert.equal(optG.querySelector('.dock-seat-unread-badge').textContent, '99+');
  assert.equal(optG.getAttribute('display-text'), 'Gamma');
  assert.equal(seatSel.classList.contains('has-unread-others'), true);
  assert.equal(seatSel.getAttribute('data-other-unread'), '99+');

  // Switch to seat-gamma while dock is open -> gamma cleared, total drops to 3
  ctx.dockSeatId = 'seat-gamma';
  ctx.updateDockHeaderCounts();
  assert.equal(ctx.dockUnreadBySeat['seat-gamma'], 0);
  assert.equal(optG.querySelector('.dock-seat-unread-badge'), null);
  assert.equal(optG.getAttribute('aria-label'), null);
  assert.equal(badgeEl.textContent, '3');
  assert.equal(badgeEl.hidden, false);
  assert.equal(seatSel.getAttribute('data-other-unread'), '3');

  // Switch to seat-beta while dock is open -> all cleared, total badge hidden
  ctx.dockSeatId = 'seat-beta';
  ctx.updateDockHeaderCounts();
  assert.equal(optB.querySelector('.dock-seat-unread-badge'), null);
  assert.equal(badgeEl.hidden, true);
  assert.equal(seatSel.classList.contains('has-unread-others'), false);
  assert.equal(seatSel.getAttribute('data-other-unread'), null);
});

test('CASE-NERV-1149: md-outlined-select and non-textarea md-outlined-text-field disable resize grip in shadow DOM and global CSS while preserving textarea resize', () => {
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const layoutCss = read('shell-ui/src/main/webapp/css/01-shell-layout.css');
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const bundleJs = read('shell-ui/src/main/webapp/console.js');
  const bundleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(guardJs, /:host,\s*\.select,\s*\.field\s*\{[^}]*resize:\s*none\s*!important;/s, 'selectCSS must force resize: none on :host, .select, and .field');
  assert.match(guardJs, /:host\(:not\(\[type="textarea"\]\)\),\s*:host\(:not\(\[type="textarea"\]\)\)\s+\.text-field,\s*:host\(:not\(\[type="textarea"\]\)\)\s+\.field\s*\{[^}]*resize:\s*none\s*!important;/s, 'textFieldResizeCSS must disable resize on non-textarea text fields only');
  assert.match(guardJs, /attachShadowRule\("md-outlined-text-field",\s*textFieldResizeCSS\)/);
  assert.match(guardJs, /attachShadowRule\("md-filled-text-field",\s*textFieldResizeCSS\)/);
  assert.match(layoutCss, /md-outlined-text-field:not\(\[type="textarea"\]\),\s*md-filled-text-field:not\(\[type="textarea"\]\)\s*\{[^}]*resize:\s*none;/s);
  assert.match(layoutCss, /md-outlined-select\s*\{[^}]*resize:\s*none;/s);
  assert.match(dockCss, /md-outlined-select\.dock-seat,\s*\.dock-seat\s*\{[^}]*resize:\s*none;/s);
  assert.ok(bundleJs.includes('attachShadowRule("md-outlined-text-field", textFieldResizeCSS)'), 'assembled console.js must include textFieldResizeCSS');
  assert.ok(bundleCss.includes('md-outlined-text-field:not([type="textarea"])'), 'assembled console.css must include non-textarea resize guard');
});

test('CASE-NERV-1274: #dock-seat.has-unread-others::after unread point is positioned inside dropdown before chevron with label padding clearance', () => {
  const dockCss = read('shell-ui/src/main/webapp/css/40-agent-dock.css');
  const guardJs = read('shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js');
  const bundleCss = read('shell-ui/src/main/webapp/console.css');

  const dotBlock = dockCss.match(/md-outlined-select#dock-seat\.has-unread-others::after\s*\{[^}]*\}/s);
  assert.ok(dotBlock, '40-agent-dock.css must style md-outlined-select#dock-seat.has-unread-others::after');
  assert.match(dotBlock[0], /top:\s*50%;/, 'unread dot must be vertically centered inside #dock-seat');
  assert.match(dotBlock[0], /transform:\s*translateY\(-50%\);/, 'unread dot must translateY(-50%)');
  assert.match(dotBlock[0], /right:\s*34px;/, 'unread dot must sit inside #dock-seat to the left of the trailing chevron');
  assert.doesNotMatch(dotBlock[0], /(?:top|right):\s*-[0-9]/, 'unread dot must NOT protrude outside #dock-seat with negative top/right');

  assert.match(guardJs, /:host\(\.dock-seat\.has-unread-others\)\s+#label\s*\{[^}]*padding-inline-end:\s*20px\s*!important;/s, 'shadow label must reserve trailing padding for inner unread dot');
  assert.match(bundleCss, /md-outlined-select#dock-seat\.has-unread-others::after\s*\{[^}]*right:\s*34px;/s, 'assembled console.css must include inner unread dot positioning');
});

test('CASE-NERV-1356: manual "workspace" virtual session selection persists after message send, input clear, and live stream sync even when cases are running', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const bundleJs = read('shell-ui/src/main/webapp/console.js');

  assert.ok(bundleJs.includes('let dockPinnedDestination = null;'), 'assembled console.js must define dockPinnedDestination');

  const extractFn = (src, name) => {
    const start = src.indexOf(`function ${name}(`);
    assert.ok(start >= 0, `${name} must exist`);
    let depth = 0;
    let inBody = false;
    for (let i = start; i < src.length; i++) {
      if (src[i] === '{') { depth++; inBody = true; }
      else if (src[i] === '}') {
        depth--;
        if (inBody && depth === 0) return src.slice(start, i + 1);
      }
    }
    throw new Error(`unterminated function ${name}`);
  };

  const mkEl = () => ({
    value: '',
    title: '',
    hidden: false,
    disabled: false,
    readOnly: false,
    dataset: {},
    attrs: {},
    children: [],
    classList: { toggle() {} },
    replaceChildren(...nodes) { this.children = nodes; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    focus() {},
  });
  const destSel = mkEl();
  const drawer = mkEl();
  const input = mkEl();
  const sendBtn = mkEl();
  const byId = { 'dock-destination': destSel, 'dock-drawer': drawer, 'dock-input': input, 'dock-send': sendBtn };

  const ctx = vm.createContext({
    $: (id) => byId[id] || null,
    t: (_k, fb) => fb,
    localStorage: { setItem() {}, removeItem() {} },
    canOperate: true,
    zone: 'secure',
    dockSeatId: 'seat-ui',
    dockPrivateSession: 'priv-1',
    dockPrivateSelected: false,
    dockDestination: null,
    dockPinnedDestination: null,
    dockSteerSubmission: null,
    dockFocused: null,
    dockCaseBindings: new Map(),
    dockCaseRuns: [{ run_id: 'run-case-1', case_id: 'CASE-1', task_id: 'solve', seat_id: 'seat-ui' }],
    makeDockMdSelectOption: (id, label, selected, sup) => ({ id, label, selected, sup }),
    syncDockMdSelectValue: (sel, val) => { sel.value = val; },
    setDockIconBtn: () => {},
    syncDockStopButton: () => {},
    syncDockSessionControlsBar: () => {},
    emitDockTarget: () => {},
    dockDraftKey: () => '',
  });

  vm.runInContext([
    extractFn(coreJs, 'currentDockConversation'),
    extractFn(bootJs, 'syncDockDestination'),
    extractFn(bootJs, 'selectDockDestination'),
    extractFn(bootJs, 'resetDockDestination'),
  ].join('\n'), ctx);

  // 1. Default without manual selection auto-targets the active running case
  ctx.syncDockDestination();
  assert.equal(destSel.value, 'run-case-1');

  // 2. User manually selects "workspace" virtual session
  ctx.selectDockDestination('workspace');
  assert.equal(destSel.value, 'workspace');
  assert.equal(drawer.attrs['data-dock-destination'], 'workspace');
  assert.equal(ctx.currentDockConversation(), 'workspace');

  // 3. After sending a message (which clears draft lock dockDestination = null) -> MUST stay "workspace"
  ctx.dockDestination = null;
  ctx.syncDockDestination();
  assert.equal(destSel.value, 'workspace', 'must remain workspace after message send');
  assert.equal(drawer.attrs['data-dock-destination'], 'workspace');
  assert.equal(ctx.currentDockConversation(), 'workspace');

  // 4. Subsequent stream update adding another running case -> MUST still stay "workspace"
  ctx.dockCaseRuns.push({ run_id: 'run-case-2', case_id: 'CASE-2', task_id: 'solve', seat_id: 'seat-ui' });
  ctx.syncDockDestination();
  assert.equal(destSel.value, 'workspace', 'must remain workspace across live stream updates');

  // 5. Explicitly selecting a live run clears the conversation pin; post-steer reset returns to "" with 2 runs
  ctx.selectDockDestination('run-case-2');
  assert.equal(destSel.value, 'run-case-2');
  ctx.dockDestination = null;
  ctx.syncDockDestination();
  assert.equal(destSel.value, '', 'post-steer with multiple runs should prompt selection');

  // 6. Switching workspace/seat via resetDockDestination clears pin cleanly
  ctx.selectDockDestination('workspace');
  assert.equal(destSel.value, 'workspace');
  ctx.resetDockDestination();
  ctx.dockCaseRuns = [{ run_id: 'run-case-1', case_id: 'CASE-1', task_id: 'solve', seat_id: 'seat-ui' }];
  ctx.syncDockDestination();
  assert.equal(destSel.value, 'run-case-1', 'resetDockDestination must restore default auto-selection');
});
