'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

function extractFunc(src, name) {
  const sig = `  function ${name}(`;
  const start = src.indexOf(sig);
  assert.ok(start >= 0, `function ${name} not found`);
  let depth = 0;
  let started = false;
  for (let i = start; i < src.length; i++) {
    if (src[i] === '{') {
      depth++;
      started = true;
    } else if (src[i] === '}') {
      depth--;
      if (started && depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error(`unterminated function ${name}`);
}

function loadReplayHelpers(state = {}) {
  const guideJs = read('shell-ui/src/main/webapp/js/42-ui-guide.js');
  const patMatch = guideJs.match(/  const SENSITIVE_FILL_VALUE_PATTERNS = \[[\s\S]*?\];/);
  assert.ok(patMatch, 'SENSITIVE_FILL_VALUE_PATTERNS must exist');
  const code = [
    patMatch[0],
    extractFunc(guideJs, 'normalizeGuideSelector'),
    extractFunc(guideJs, 'normalizeGuideNavPath'),
    extractFunc(guideJs, 'isSensitiveFillTarget'),
    extractFunc(guideJs, 'isSensitiveFillValue'),
    extractFunc(guideJs, 'isSafeInternalGuidePath'),
    extractFunc(guideJs, 'sanitizeReplayUICommands'),
    extractFunc(guideJs, 'extractGuideEntityScope'),
    extractFunc(guideJs, 'validateReplayTarget'),
    'module.exports = { isSensitiveFillTarget, isSensitiveFillValue, sanitizeReplayUICommands, extractGuideEntityScope, validateReplayTarget };'
  ].join('\n');

  const sandbox = {
    module: { exports: {} },
    zone: state.zone ?? 'secure',
    workspaceID: state.workspaceID ?? 'ws-alpha',
    dockSeatId: state.dockSeatId ?? 'UI/UX',
    appPath: () => state.path ?? '/releases/new',
    canonicalWorkPath: (p) => p,
    safeDecodeURIComponent: (s) => { try { return decodeURIComponent(s); } catch (_) { return s; } },
    $: (id) => (id === 'nerv-view' ? { dataset: { guideEdit: state.guideEdit ?? 'true' } } : null),
  };
  vm.runInNewContext(code, sandbox);
  return sandbox.module.exports;
}

test('CASE-NERV-1125: sanitizeReplayUICommands preserves multi-call order, clears command_id, and excludes sensitive selectors/values', () => {
  const { sanitizeReplayUICommands } = loadReplayHelpers();
  const out = sanitizeReplayUICommands([
    { command_id: 'live-1', type: 'navigate', path: '/releases/new' },
    {
      command_id: 'live-2',
      type: 'fill',
      fields: {
        '#new-rel-version': 'v0.10.105',
        '#setup-unlock-token': 'nerv_sec_1234567890abcdef',
        '#new-rel-notes': 'ghp_1234567890abcdef1234567890abcdef',
        '#new-rel-branch': 'release/v0.10.105',
      },
    },
    { command_id: 'live-3', type: 'fill', selector: '#new-rel-auto-merge', value: 'true' },
    { command_id: 'live-4', type: 'fill', selector: '#new-rel-desc', value: 'Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456' },
    { type: 'diagram', message: 'graph TD; A-->B;' },
    { command_id: 'live-5', type: 'highlight', selector: '#submit-new-release' },
  ]);

  assert.equal(out.length, 4);
  assert.equal(out[0].type, 'navigate');
  assert.equal(out[0].path, '/releases/new');
  assert.equal(out[0].command_id, undefined);
  assert.deepEqual({ ...out[1].fields }, {
    '#new-rel-branch': 'release/v0.10.105',
    '#new-rel-version': 'v0.10.105',
  });
  assert.deepEqual([...out[1].field_order], ['#new-rel-branch', '#new-rel-version']);
  assert.equal(out[2].selector, '#new-rel-auto-merge');
  assert.equal(out[2].value, 'true');
  assert.equal(out[3].type, 'highlight');

  // Sensitive-only or navigate-only returns empty array.
  assert.deepEqual([...sanitizeReplayUICommands([
    { type: 'navigate', path: '/releases/new' },
    { type: 'fill', selector: '#token', value: 'nerv_sec_abcdef1234567890' },
  ])], []);
});

test('CASE-NERV-1125: validateReplayTarget blocks zone, workspace, permission, and target entity mismatches', () => {
  const relFill = [
    { type: 'navigate', path: '/releases/new' },
    { type: 'fill', fields: { '#new-rel-version': 'v0.10.105' } },
  ];
  const msg = { zone: 'secure', workspaceId: 'ws-alpha', seatId: 'UI/UX', replayContextPath: '/releases/new' };

  assert.equal(loadReplayHelpers({ zone: 'open' }).validateReplayTarget(relFill, msg), 'zone');
  assert.equal(loadReplayHelpers({ workspaceID: 'ws-beta' }).validateReplayTarget(relFill, msg), 'workspace');
  assert.equal(loadReplayHelpers({ dockSeatId: 'other-seat' }).validateReplayTarget(relFill, msg), 'targetChanged');
  assert.equal(loadReplayHelpers({ path: '/releases/new' }).validateReplayTarget(relFill, msg), '');

  // Permission check when filling without explicit navigate
  const noNavFill = [{ type: 'fill', selector: '#new-rel-version', value: 'v0.10.105' }];
  assert.equal(loadReplayHelpers({ path: '/releases/new', guideEdit: 'false' }).validateReplayTarget(noNavFill, msg), 'permission');

  // Target screen changed when filling without navigate
  assert.equal(loadReplayHelpers({ path: '/work/cases' }).validateReplayTarget(noNavFill, msg), 'targetChanged');

  // Target entity changed (companion UI/UX vs other-seat)
  const compFill = [{ type: 'fill', target_id: 'UI/UX', selector: '.seat-switch-responsibility', value: 'duty' }];
  assert.equal(
    loadReplayHelpers({ path: '/companions/other-seat/edit' }).validateReplayTarget(compFill, msg),
    'targetChanged'
  );
  assert.equal(
    loadReplayHelpers({ path: '/companions/UI%2FUX/edit' }).validateReplayTarget(compFill, msg),
    ''
  );
});

test('CASE-NERV-1125: replay_ui_commands is separated from auto-execution path (maybeExecuteDockUICommands)', () => {
  const coreJs = read('shell-ui/src/main/webapp/js/30-agent-dock-core.js');
  const bootJs = read('shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js');
  const renderJs = read('shell-ui/src/main/webapp/js/48-agent-dock-render.js');
  const guideJs = read('shell-ui/src/main/webapp/js/42-ui-guide.js');

  assert.match(coreJs, /replayUiCommands:\s*Array\.isArray\(inq\.replay_ui_commands\)/);
  assert.match(bootJs, /pendingMsg\.replayUiCommands\s*=\s*Array\.isArray\(res\?\.replay_ui_commands\)/);
  assert.match(renderJs, /replayDockUICommands\(interactiveCmds,\s*msg,\s*guideBtn\)/);
  assert.doesNotMatch(guideJs.slice(guideJs.indexOf('function maybeExecuteDockUICommands'), guideJs.indexOf('const guideSockets')), /replayUiCommands/);
});
