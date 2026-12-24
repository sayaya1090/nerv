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

test('console.css configures mobile carousel height transition and stack mode auto height', () => {
  const css = fs.readFileSync(path.join(uiRoot, 'shell-ui/src/main/webapp/console.css'), 'utf8');
  assert.match(css, /\.kanban-board\.case-board > \.lanes\s*\{[^}]*align-items:\s*start;[^}]*overflow-y:\s*hidden;[^}]*transition:\s*height 180ms ease;/s);
  assert.match(css, /\.kanban-board\[data-carousel-mode="stack"\] \.lanes\s*\{[^}]*height:\s*auto !important;[^}]*overflow-y:\s*visible;/s);
});
