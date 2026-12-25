'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), 'utf8');
}

function buildControlsHarness(mockRequest, mockConfirm = () => true) {
  const src = read('shell-ui/src/main/webapp/js/48-agent-dock-render.js');
  const start = src.indexOf('  // --- MAGI Session Context Compaction & Council Mode Controls (CASE-NERV-736) ---');
  assert.ok(start > 0, 'session controls section must exist in 48-agent-dock-render.js');
  const snippet = src.slice(start);
  const toasts = [];
  const win = { confirm: mockConfirm };
  const factory = new Function(
    'window', 'document', '$', 'zone', 'dockSeatId', 'dockSessionBySeat', 'dockPrivateSession',
    'request', 't', 'showToast',
    snippet + '\nreturn { stripMarkdownToPlainText, getSessionControlEntry, loadSessionControls, triggerSessionCompact, toggleSessionCouncilMode, applySessionControlsToElements, window };'
  );
  const res = factory(
    win,
    { createElement: () => ({}) },
    () => null,
    'secure',
    'magi-seat',
    { 'magi-seat': 'sess-1' },
    '',
    mockRequest,
    (k, fb, vars) => {
      let s = fb;
      if (vars) for (const [vk, vv] of Object.entries(vars)) s = s.replace(`{${vk}}`, String(vv));
      return s;
    },
    (msg, opts) => toasts.push({ msg, opts })
  );
  return { ...res, toasts };
}

test('CASE-NERV-736: markup, CSS, CaseDetailPanel, and KO/EN i18n wire MAGI session controls', () => {
  const indexHtml = read('shell-ui/src/main/webapp/index.html');
  const dockJs = read('shell-ui/src/main/webapp/js/48-agent-dock-render.js');
  const consoleJs = read('shell-ui/src/main/webapp/console.js');
  const casePanelJava = read('cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java');
  const cssPart = read('shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css');
  const consoleCss = read('shell-ui/src/main/webapp/console.css');

  assert.match(indexHtml, /id="dock-session-controls"/, 'index.html must include #dock-session-controls');
  assert.match(indexHtml, /id="dock-compact-btn"/, 'index.html must include #dock-compact-btn');
  assert.match(indexHtml, /id="dock-council-btn"/, 'index.html must include #dock-council-btn');
  assert.match(dockJs, /window\.__nervSessionControls\s*=/, '48-agent-dock-render.js must expose window.__nervSessionControls');
  assert.ok(consoleJs.includes('__nervSessionControls'), 'assembled console.js must include __nervSessionControls');
  assert.match(casePanelJava, /id\s*=\s*"case-session-controls"/, 'CaseDetailPanel must mount #case-session-controls');
  assert.match(cssPart, /\.dock-session-controls,\s*\n\.case-session-controls\s*\{/, 'CSS must style dock and case session controls');
  assert.ok(consoleCss.includes('.dock-session-controls'), 'assembled console.css must include .dock-session-controls');

  const ko = JSON.parse(read('shell-ui/src/main/i18n/language.ko.json'));
  const en = JSON.parse(read('shell-ui/src/main/i18n/language.en.json'));
  for (const key of [
    'dock.copyPlain',
    'dock.copyPlainTitle',
    'dock.sessionControls.aria',
    'dock.sessionControls.contextPct',
    'dock.sessionControls.compact',
    'dock.sessionControls.compacting',
    'dock.sessionControls.councilOn',
    'dock.sessionControls.councilOff',
    'dock.sessionControls.councilUnknown',
  ]) {
    assert.ok(ko[key], `missing KO key ${key}`);
    assert.ok(en[key], `missing EN key ${key}`);
  }
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort(), 'shell-ui KO/EN keys must match');
});

test('CASE-NERV-736: supported/unsupported branching, duplicate compact prevention, error unlock, and plain-text copy', async () => {
  let resolveCompact;
  let compactRequests = 0;
  let failNextCompact = false;

  const h = buildControlsHarness(async (url, opts) => {
    if (url.includes('/controls')) {
      if (url.includes('codex-seat')) {
        return { supported: false, council_readable: false, compacting: false };
      }
      if (url.includes('unreadable')) {
        return { supported: true, council_readable: false, context_percent: 42, error: 'daemon offline' };
      }
      return { supported: true, council_readable: true, council_enabled: true, context_percent: 58, compacting: false };
    }
    if (url.includes('/compact')) {
      compactRequests++;
      if (failNextCompact) {
        failNextCompact = false;
        throw new Error('active conversation changed');
      }
      await new Promise(r => { resolveCompact = r; });
      return { ok: true };
    }
    return { ok: true, council_enabled: false };
  });

  // 1. Unsupported harness hides bar
  const unsup = await h.loadSessionControls('codex-seat', 'sess-1');
  const bar = { hidden: false };
  h.applySessionControlsToElements(bar, null, null, null, null, unsup);
  assert.equal(bar.hidden, true, 'unsupported harness must keep controls bar hidden');

  // 2. Unreadable council state displays unknown (not OFF) and disables council toggle
  const unread = await h.loadSessionControls('magi-seat', 'unreadable');
  const councilBtn = { disabled: false, textContent: '', classList: { toggle() {} } };
  const errEl = { textContent: '', hidden: true };
  h.applySessionControlsToElements(bar, null, null, councilBtn, errEl, unread);
  assert.equal(bar.hidden, false);
  assert.equal(councilBtn.disabled, true, 'unreadable council button must be disabled');
  assert.match(councilBtn.textContent, /확인 불가/, 'unreadable council must not show OFF');
  assert.equal(errEl.hidden, false);

  // 3. In-flight compact guard blocks duplicate requests across re-renders
  const p1 = h.triggerSessionCompact('magi-seat', 'sess-1');
  const p2 = h.triggerSessionCompact('magi-seat', 'sess-1');
  assert.equal(await p2, false, 'duplicate compact call must be blocked while in flight');
  assert.equal(compactRequests, 1);
  assert.equal(h.getSessionControlEntry('magi-seat', 'sess-1').compacting, true);
  resolveCompact();
  assert.equal(await p1, true);
  assert.equal(h.getSessionControlEntry('magi-seat', 'sess-1').compacting, false);

  // 4. Error preserves error text and unlocks button in finally
  failNextCompact = true;
  const pErr = await h.triggerSessionCompact('magi-seat', 'sess-1');
  assert.equal(pErr, false);
  const stErr = h.getSessionControlEntry('magi-seat', 'sess-1');
  assert.equal(stErr.compacting, false, 'error must release compacting lock');
  assert.match(stErr.error, /active conversation changed/, 'error message must remain visible');

  // 5. stripMarkdownToPlainText removes markdown formatting cleanly
  const plain = h.stripMarkdownToPlainText('## 제목\n- **굵게**와 `코드` 및 [링크](https://example.com)');
  assert.equal(plain, '제목\n• 굵게와 코드 및 링크');
});
