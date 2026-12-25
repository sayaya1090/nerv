'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const read = rel => fs.readFileSync(path.join(uiRoot, rel), 'utf8');

// CASE-NERV-813: Layout geometry (toolbar toggle height alignment, drawer option stacking,
// and Container Query width-aware wrapping at 1024/720/375px) is verified in real Chromium
// by `inbox-drawer-layout.cjs` using getBoundingClientRect() / getComputedStyle().
// This unit test enforces the structural DOM data-* contract and E2E wiring only.

test('CASE-NERV-813: InboxDecisionCard emits standardized data-* attributes for cards and options', () => {
  const java = read('inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java');
  assert.match(java, /setAttribute\("data-decision-id"/);
  assert.match(java, /setAttribute\("data-decision-kind"/);
  assert.match(java, /setAttribute\("data-risk-tier"/);
  assert.match(java, /setAttribute\("data-inbox-surface"/);
  assert.match(java, /setAttribute\("data-option-key"/);
  assert.match(java, /setAttribute\("data-option-variant"/);
  assert.match(java, /setAttribute\("data-recommended"/);
});

test('CASE-NERV-784 / CASE-NERV-809 / CASE-NERV-813: inbox-drawer-layout.cjs verifies real Chromium button height, drawer field width, and /inbox narrow-width wrapping', () => {
  const e2e = read('test/inbox-drawer-layout.cjs');
  assert.match(e2e, /getBoundingClientRect\(\)/);
  assert.match(e2e, /getComputedStyle\(el\)/);
  assert.match(e2e, /data-inbox-surface="drawer"/);
  assert.match(e2e, /data-inbox-surface="page"/);
  assert.match(e2e, /desktop-1024-dock-open/);
  assert.match(e2e, /tablet-720/);
  assert.match(e2e, /mobile-375/);
});
