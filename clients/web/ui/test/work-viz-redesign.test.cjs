'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.resolve(__dirname, '..');

function makeEl(tag, text = '') {
  const el = {
    tagName: tag.toUpperCase(),
    className: '',
    textContent: text,
    children: [],
    dataset: {},
    attrs: {},
    style: {},
    title: '',
    append(...nodes) {
      for (const n of nodes) {
        if (typeof n === 'string') el.textContent += n;
        else if (n) { n.parentNode = el; el.children.push(n); }
      }
    },
    insertBefore(node, ref) {
      const prevIdx = el.children.indexOf(node);
      if (prevIdx >= 0) el.children.splice(prevIdx, 1);
      node.parentNode = el;
      const idx = ref ? el.children.indexOf(ref) : -1;
      if (idx >= 0) el.children.splice(idx, 0, node);
      else el.children.push(node);
      return node;
    },
    replaceChildren(...nodes) {
      el.children = [];
      el.append(...nodes);
    },
    setAttribute(k, v) { el.attrs[k] = String(v); },
    getAttribute(k) { return el.attrs[k] || ''; },
    addEventListener() {},
    querySelectorAll() { return []; },
    querySelector() { return null; }
  };
  return el;
}

function findAll(root, pred, acc = []) {
  if (!root) return acc;
  if (pred(root)) acc.push(root);
  for (const ch of root.children || []) findAll(ch, pred, acc);
  return acc;
}

test('CASE-NERV-1529: all-work top viz renders status ratio bar + proportional horizontal stacked workload bars in CompanionOrderStore order', () => {
  const src = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/js/16-work.js'), 'utf8');
  const ko = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.ko.json'), 'utf8'));
  const en = JSON.parse(fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/i18n/language.en.json'), 'utf8'));
  for (const k of ['work.vizTotalCount', 'work.vizMaxCount']) {
    assert.ok(ko[k] && en[k], `missing symmetric i18n key ${k}`);
  }

  const sandbox = {
    document: { createElement: tag => makeEl(tag), activeElement: null },
    window: { location: { search: '' }, addEventListener() {} },
    location: { search: '', pathname: '/work' },
    URLSearchParams,
    Map, Set, Array, Object, Number, String, Math, Boolean, Date, JSON,
    t: (k, fb, p) => {
      let s = ko[k] || fb || k;
      if (p) for (const [pk, pv] of Object.entries(p)) s = s.replace('{' + pk + '}', String(pv));
      return s;
    },
    routineStatusMeta: s => ({ label: s }),
    formatRoutineDuration: ms => ms + 'ms',
    appPath: () => '/work',
    buildAppURL: p => p,
    go: () => {},
    zone: 'secure',
    workspaceID: 'nerv',
    manager: true,
    lang: 'ko',
    CompanionOrderStore: {
      load: () => Promise.resolve(),
      getScope: () => ({ seat_ids: ['seat-small', 'seat-large'] })
    }
  };
  vm.runInNewContext(src, sandbox);

  const rows = [
    { type: 'case', id: 'C-1', title: 'Task 1', seat: 'seat-large', status: 'cell_running', data: { created_at: '2026-12-30T01:00:00Z' } },
    { type: 'case', id: 'C-2', title: 'Task 2', seat: 'seat-large', status: 'cell_running', data: { created_at: '2026-12-30T01:01:00Z' } },
    { type: 'case', id: 'C-3', title: 'Task 3', seat: 'seat-large', status: 'blocked_on_decision', data: { created_at: '2026-12-30T01:02:00Z' } },
    { type: 'case', id: 'C-4', title: 'Task 4', seat: 'seat-large', status: 'failed', data: { created_at: '2026-12-30T01:03:00Z' } },
    { type: 'routine', id: 'R-1', title: 'Routine 1', seat: 'seat-small', status: 'verified', data: { created_at: '2026-12-30T01:04:00Z' } }
  ];

  const root = makeEl('div');
  sandbox.renderWork(root, { owner: '', tab: '', id: '' }, new URLSearchParams(''), rows, rows, {}, true, true, [], new Map());

  // 1. Status ratio bar + percentage legend
  const ratioBars = findAll(root, n => (n.className || '').includes('work-ratio-bar'));
  assert.equal(ratioBars.length, 1, 'must render status distribution ratio bar');
  const ratioSegs = findAll(ratioBars[0], n => n.className === 'work-ratio-seg');
  assert.equal(ratioSegs.length, 4, 'must render 4 status tone segments');
  assert.deepEqual(ratioSegs.map(s => [s.dataset.tone, s.style.flexGrow]), [
    ['active', '2'], ['warning', '1'], ['error', '1'], ['success', '1']
  ]);
  const legends = findAll(root, n => n.className === 'work-legend-link');
  assert.ok(legends.some(l => l.textContent.includes('40%')), 'legend must show percentage share');

  // 2. Owner workload horizontal stacked bars: defined CompanionOrderStore order + proportional widths
  const ownerRows = findAll(root, n => n.className === 'work-owner-row');
  assert.equal(ownerRows.length, 2);
  assert.deepEqual(ownerRows.map(r => r.dataset.seatId), ['seat-small', 'seat-large'], 'must follow CompanionOrderStore order');
  assert.equal(ownerRows[0].dataset.workloadRatio, '25', '1/4 workload must be 25% of max');
  assert.equal(ownerRows[1].dataset.workloadRatio, '100', '4/4 workload must be 100% of max');

  const bars = findAll(root, n => (n.className || '').includes('work-owner-bar') && !(n.className || '').includes('track'));
  assert.equal(bars[0].style.width, '25%');
  assert.equal(bars[1].style.width, '100%');
  const largeSegs = findAll(bars[1], n => n.className === 'work-owner-seg');
  assert.deepEqual(largeSegs.map(s => [s.dataset.tone, s.style.flexGrow]), [
    ['active', '2'], ['warning', '1'], ['error', '1']
  ]);
});
