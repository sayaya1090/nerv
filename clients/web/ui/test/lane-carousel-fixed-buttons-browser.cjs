'use strict';

// CASE-NERV-1400: Desktop (1440x900) & Mobile (390x844) browser regression verifying
// that switching between kanban lane carousel cards of wildly different heights
// (90px <-> 340px <-> 160px) causes ZERO vertical shift (delta === 0) on
// .lane-carousel-prev / .lane-carousel-next buttons, and mobile touch targets >= 40x40px.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const CSS_PATH = path.resolve(__dirname, '../shell-ui/src/main/webapp/console.css');

function buildFixtureHtml() {
  const css = fs.readFileSync(CSS_PATH, 'utf8');
  return `<!doctype html>
<html lang="ko" color-theme="dark">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<style>${css}</style>
<style>
  body { margin: 0; padding: 16px; background: var(--md-sys-color-background, #0d1216); color: var(--md-sys-color-on-surface, #e2e8f0); font-family: system-ui, sans-serif; }
</style>
</head>
<body>
  <div class="lanes case-board" id="board">
    <div class="lane" data-tone="active" data-lane-index="0">
      <div class="lane-head">
        <div class="lane-head-left">
          <span class="lane-title"><span>진행 중</span></span>
          <b class="lane-count">3</b>
        </div>
        <div class="lane-carousel-nav" role="group" aria-label="카드 캐러셀 이동">
          <button type="button" class="lane-carousel-btn lane-carousel-prev" aria-label="이전 카드" disabled>‹</button>
          <span class="lane-carousel-range" aria-live="polite">1 / 3</span>
          <button type="button" class="lane-carousel-btn lane-carousel-next" aria-label="다음 카드">›</button>
        </div>
      </div>
      <div class="lane-carousel-stage">
        <div class="lane-body" role="region" tabindex="0" aria-label="진행 중">
          <div class="kcard" data-carousel-active="true" style="min-height:90px; padding:12px; border:1px solid #334155;">짧은 카드 #1 (90px)</div>
          <div class="kcard" hidden style="min-height:340px; padding:12px; border:1px solid #334155;">매우 긴 상세 내용이 포함된 카드 #2 (340px)<br><br>라인 1<br>라인 2<br>라인 3<br>라인 4<br>라인 5<br>라인 6</div>
          <div class="kcard" hidden style="min-height:160px; padding:12px; border:1px solid #334155;">중간 길이 카드 #3 (160px)</div>
        </div>
      </div>
    </div>
    <div class="lane" data-tone="done" data-lane-index="1">
      <div class="lane-head">
        <div class="lane-head-left">
          <span class="lane-title"><span>검증 완료</span></span>
          <b class="lane-count">1</b>
        </div>
        <div class="lane-carousel-nav" role="group" aria-label="카드 캐러셀 이동" hidden>
          <button type="button" class="lane-carousel-btn lane-carousel-prev" aria-label="이전 카드" hidden disabled>‹</button>
          <span class="lane-carousel-range" aria-live="polite" hidden></span>
          <button type="button" class="lane-carousel-btn lane-carousel-next" aria-label="다음 카드" hidden disabled>›</button>
        </div>
      </div>
      <div class="lane-carousel-stage">
        <div class="lane-body" role="region" tabindex="0" aria-label="검증 완료">
          <div class="kcard" data-carousel-active="true" style="min-height:110px; padding:12px; border:1px solid #334155;">단일 카드 (버튼 숨김)</div>
        </div>
      </div>
    </div>
  </div>
  <script>
    (() => {
      const lane = document.querySelector('.lane[data-lane-index="0"]');
      const cards = [...lane.querySelectorAll('.lane-body > .kcard')];
      const prev = lane.querySelector('.lane-carousel-prev');
      const next = lane.querySelector('.lane-carousel-next');
      const range = lane.querySelector('.lane-carousel-range');
      let idx = 0;
      function sync() {
        cards.forEach((c, i) => {
          if (i === idx) { c.removeAttribute('hidden'); c.setAttribute('data-carousel-active', 'true'); }
          else { c.setAttribute('hidden', ''); c.removeAttribute('data-carousel-active'); }
        });
        range.textContent = (idx + 1) + ' / ' + cards.length;
        prev.disabled = idx <= 0;
        next.disabled = idx >= cards.length - 1;
      }
      prev.addEventListener('click', () => { if (idx > 0) { idx--; sync(); } });
      next.addEventListener('click', () => { if (idx < cards.length - 1) { idx++; sync(); } });
      lane.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowRight' && idx < cards.length - 1) { e.preventDefault(); idx++; sync(); }
        if (e.key === 'ArrowLeft' && idx > 0) { e.preventDefault(); idx--; sync(); }
      });
    })();
  </script>
</body>
</html>`;
}

async function verifyViewport(browser, { width, height, tag }) {
  const context = await browser.newContext({
    viewport: { width, height },
    hasTouch: width <= 720,
    reducedMotion: 'reduce'
  });
  const page = await context.newPage();
  try {
    await page.setContent(buildFixtureHtml(), { waitUntil: 'load' });
    const measure = () => page.evaluate(() => {
      const lane = document.querySelector('.lane[data-lane-index="0"]');
      const prev = lane.querySelector('.lane-carousel-prev').getBoundingClientRect();
      const next = lane.querySelector('.lane-carousel-next').getBoundingClientRect();
      const activeCard = lane.querySelector('.kcard[data-carousel-active="true"]').getBoundingClientRect();
      const range = lane.querySelector('.lane-carousel-range').textContent.trim();
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        prevTop: prev.top,
        prevW: prev.width,
        prevH: prev.height,
        nextTop: next.top,
        nextW: next.width,
        nextH: next.height,
        cardH: Math.round(activeCard.height),
        range
      };
    });

    const m1 = await measure();
    assert.equal(m1.overflowX, false, `[${tag}] must not overflow horizontally`);
    assert.equal(m1.range, '1 / 3');
    if (width <= 720) {
      assert.ok(m1.prevW >= 40 && m1.prevH >= 40, `[${tag}] mobile prev button must be >=40x40 (got ${m1.prevW}x${m1.prevH})`);
      assert.ok(m1.nextW >= 40 && m1.nextH >= 40, `[${tag}] mobile next button must be >=40x40 (got ${m1.nextW}x${m1.nextH})`);
    }

    // Click next -> 340px tall card
    await page.click('.lane[data-lane-index="0"] .lane-carousel-next');
    const m2 = await measure();
    assert.equal(m2.range, '2 / 3');
    assert.ok(m2.cardH > m1.cardH + 150, `[${tag}] card #2 must be much taller than card #1 (${m1.cardH} -> ${m2.cardH})`);
    assert.equal(Math.abs(m2.nextTop - m1.nextTop), 0, `[${tag}] next button Y must not shift (delta=${m2.nextTop - m1.nextTop})`);
    assert.equal(Math.abs(m2.prevTop - m1.prevTop), 0, `[${tag}] prev button Y must not shift (delta=${m2.prevTop - m1.prevTop})`);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1400-after-${tag}.png`) });
    }

    // Keyboard ArrowRight -> 160px card
    await page.focus('.lane[data-lane-index="0"] .lane-body');
    await page.keyboard.press('ArrowRight');
    const m3 = await measure();
    assert.equal(m3.range, '3 / 3');
    assert.equal(Math.abs(m3.nextTop - m1.nextTop), 0, `[${tag}] next button Y must remain fixed on card #3`);
    assert.equal(Math.abs(m3.prevTop - m1.prevTop), 0, `[${tag}] prev button Y must remain fixed on card #3`);

    // Keyboard ArrowLeft -> back to card #2
    await page.keyboard.press('ArrowLeft');
    const m4 = await measure();
    assert.equal(m4.range, '2 / 3');
    assert.equal(Math.abs(m4.prevTop - m1.prevTop), 0, `[${tag}] prev button Y must remain fixed on ArrowLeft`);
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyViewport(browser, { width: 1440, height: 900, tag: 'desktop-1440' });
    await verifyViewport(browser, { width: 390, height: 844, tag: 'mobile-390' });
    console.log('CASE-NERV-1400 browser E2E PASSED (desktop 1440 + mobile 390 + delta===0 Y stability + 40px mobile touch target + keyboard nav)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
