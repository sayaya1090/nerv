'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');

test('Carousel.java syncs mobile track height to active slide and resets on stack/desktop', () => {
  const src = fs.readFileSync(path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/Carousel.java'), 'utf8');
  for (const token of [
    'setAttribute("data-carousel-active", active ? "true" : "false")',
    'track.style.removeProperty("height")',
    'activeSlide.offsetHeight',
    'track.style.setProperty("height"'
  ]) {
    assert.ok(src.includes(token), `Carousel.java must include ${token}`);
  }
  assert.ok(
    src.includes('Observable.fromEvent(DomGlobal.window, "resize")') || src.includes('DomGlobal.window.addEventListener("resize"'),
    'Carousel.java must listen to window resize'
  );
  assert.ok(
    src.includes('Host.onPageCleanup') || src.includes('SubscriptionBag.forCurrentPage()'),
    'Carousel.java must clean up resize listener via Host.onPageCleanup or SubscriptionBag.forCurrentPage()'
  );
});

test('CASE-NERV-820: mobile carousel height sync is verified in real Chromium Playwright E2E', () => {
  const e2e = fs.readFileSync(path.join(uiRoot, 'test/e2e-console-regressions.cjs'), 'utf8');
  assert.match(e2e, /mobile \/cases must render \.kanban-board\.case-board > \.lanes/);
  assert.match(e2e, /data-carousel-active="true"/);
});
