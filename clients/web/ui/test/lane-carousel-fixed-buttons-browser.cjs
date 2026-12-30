'use strict';

// CASE-NERV-1400: Desktop (1440x900) & Mobile (390x844) browser regression verifying
// that switching between kanban lane carousel cards of wildly different heights
// (via button click, keyboard ArrowLeft/ArrowRight, and mobile touch left/right swipe)
// causes ZERO vertical shift (delta === 0) on .lane-carousel-prev / .lane-carousel-next,
// and mobile touch targets >= 40x40px. Also verifies real compiled GWT LaneCarousel on /releases.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const CSS_PATH = path.resolve(__dirname, '../shell-ui/src/main/webapp/console.css');
const I18N_SHELL_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const I18N_RELEASES_DIR = path.resolve(__dirname, '../releases-ui/src/main/i18n');
const I18N_CASES_DIR = path.resolve(__dirname, '../cases-ui/src/main/i18n');
const ORIGIN = 'http://127.0.0.1:19400';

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
  </div>
  <script>
    (() => {
      const lane = document.querySelector('.lane[data-lane-index="0"]');
      const stage = lane.querySelector('.lane-carousel-stage');
      const cards = [...lane.querySelectorAll('.lane-body > .kcard')];
      const prev = lane.querySelector('.lane-carousel-prev');
      const next = lane.querySelector('.lane-carousel-next');
      const range = lane.querySelector('.lane-carousel-range');
      let idx = 0;
      let sx = 0, sy = 0;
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
      stage.addEventListener('touchstart', (e) => {
        if (e.touches && e.touches.length) { sx = e.touches[0].clientX; sy = e.touches[0].clientY; }
      }, { passive: true });
      stage.addEventListener('touchend', (e) => {
        if (e.changedTouches && e.changedTouches.length) {
          const dx = e.changedTouches[0].clientX - sx;
          const dy = e.changedTouches[0].clientY - sy;
          if (Math.abs(dx) >= 36 && Math.abs(dx) > Math.abs(dy) * 1.2) {
            if (dx < 0 && idx < cards.length - 1) { idx++; sync(); }
            else if (dx > 0 && idx > 0) { idx--; sync(); }
          }
        }
      }, { passive: true });
    })();
  </script>
</body>
</html>`;
}

async function dispatchHorizontalSwipe(page, stageSelector, direction) {
  // direction: 'left' (next card, dx < -36) | 'right' (prev card, dx > +36)
  await page.evaluate(({ sel, dir }) => {
    const el = document.querySelector(sel);
    if (!el) throw new Error('Swipe target not found: ' + sel);
    const r = el.getBoundingClientRect();
    const y = Math.round(r.top + Math.min(40, Math.max(10, r.height / 2)));
    const startX = dir === 'left' ? Math.round(r.left + r.width * 0.78) : Math.round(r.left + r.width * 0.22);
    const endX = dir === 'left' ? Math.round(r.left + r.width * 0.18) : Math.round(r.left + r.width * 0.82);
    const mkTouch = (x) => {
      if (typeof Touch === 'function') {
        return new Touch({ identifier: 1, target: el, clientX: x, clientY: y, pageX: x, pageY: y });
      }
      return { identifier: 1, target: el, clientX: x, clientY: y, pageX: x, pageY: y };
    };
    const tStart = mkTouch(startX);
    const tEnd = mkTouch(endX);
    let evStart, evEnd;
    try {
      evStart = new TouchEvent('touchstart', { bubbles: true, cancelable: true, touches: [tStart], targetTouches: [tStart], changedTouches: [tStart] });
      evEnd = new TouchEvent('touchend', { bubbles: true, cancelable: true, touches: [], targetTouches: [], changedTouches: [tEnd] });
    } catch (_) {
      evStart = new Event('touchstart', { bubbles: true, cancelable: true });
      evStart.touches = [tStart]; evStart.changedTouches = [tStart];
      evEnd = new Event('touchend', { bubbles: true, cancelable: true });
      evEnd.touches = []; evEnd.changedTouches = [tEnd];
    }
    el.dispatchEvent(evStart);
    el.dispatchEvent(evEnd);
  }, { sel: stageSelector, dir: direction });
}

async function verifyFixtureViewport(browser, { width, height, tag }) {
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
        prevTop: prev.top, prevW: prev.width, prevH: prev.height,
        nextTop: next.top, nextW: next.width, nextH: next.height,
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

    // Button click next -> 340px tall card
    await page.click('.lane[data-lane-index="0"] .lane-carousel-next');
    const m2 = await measure();
    assert.equal(m2.range, '2 / 3');
    assert.ok(m2.cardH > m1.cardH + 150, `[${tag}] card #2 must be much taller than card #1 (${m1.cardH} -> ${m2.cardH})`);
    assert.equal(Math.abs(m2.nextTop - m1.nextTop), 0, `[${tag}] next button Y must not shift`);
    assert.equal(Math.abs(m2.prevTop - m1.prevTop), 0, `[${tag}] prev button Y must not shift`);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1400-after-${tag}.png`) });
    }

    // Keyboard ArrowRight -> 160px card, ArrowLeft -> back to card #2
    await page.focus('.lane[data-lane-index="0"] .lane-body');
    await page.keyboard.press('ArrowRight');
    const m3 = await measure();
    assert.equal(m3.range, '3 / 3');
    assert.equal(Math.abs(m3.nextTop - m1.nextTop), 0);
    await page.keyboard.press('ArrowLeft');
    const m4 = await measure();
    assert.equal(m4.range, '2 / 3');
    assert.equal(Math.abs(m4.prevTop - m1.prevTop), 0);

    // Mobile touch left/right swipe verification on fixture
    if (width <= 720) {
      await dispatchHorizontalSwipe(page, '.lane[data-lane-index="0"] .lane-carousel-stage', 'left');
      const sNext = await measure();
      assert.equal(sNext.range, '3 / 3', `[${tag}] left swipe must advance to 3 / 3`);
      assert.equal(Math.abs(sNext.nextTop - m1.nextTop), 0, `[${tag}] swipe left next button Y delta must be 0`);
      assert.equal(Math.abs(sNext.prevTop - m1.prevTop), 0, `[${tag}] swipe left prev button Y delta must be 0`);

      await dispatchHorizontalSwipe(page, '.lane[data-lane-index="0"] .lane-carousel-stage', 'right');
      const sPrev = await measure();
      assert.equal(sPrev.range, '2 / 3', `[${tag}] right swipe must return to 2 / 3`);
      assert.equal(Math.abs(sPrev.nextTop - m1.nextTop), 0, `[${tag}] swipe right next button Y delta must be 0`);
      assert.equal(Math.abs(sPrev.prevTop - m1.prevTop), 0, `[${tag}] swipe right prev button Y delta must be 0`);
    }
  } finally {
    await context.close();
  }
}

async function verifyCompiledReleasesBoardSwipe(browser) {
  if (!fs.existsSync(path.join(WEB_ROOT, 'releases', 'releases.nocache.js'))) {
    throw new Error('Compiled releases GWT bundle is required for real LaneCarousel swipe verification');
  }
  const ko = {
    ...JSON.parse(fs.readFileSync(path.join(I18N_SHELL_DIR, 'language.ko.json'), 'utf8')),
    ...JSON.parse(fs.readFileSync(path.join(I18N_RELEASES_DIR, 'language.ko.json'), 'utf8'))
  };
  const context = await browser.newContext({
    locale: 'ko-KR',
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    reducedMotion: 'reduce'
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  try {
    await page.addInitScript(() => {
      localStorage.setItem('nerv.theme', 'dark');
      localStorage.setItem('nerv.lang', 'ko');
    });
    await page.routeWebSocket('**/api/stream?*', (ws) => {
      ws.onMessage(() => ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} })));
    });
    await page.route('**/*', async (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== ORIGIN) return route.abort();
      const send = (json, status = 200) => route.fulfill({ status, json });
      if (u.pathname === '/auth/options') return send({});
      if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1400' });
      if (u.pathname === '/api/menus') {
        return send({
          zone: 'secure', role: 'admin', manager: true, can_operate: true,
          workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
          workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
          menus: [
            { id: 'dashboard', path: '/dashboard', title: '대시보드' },
            { id: 'releases', path: '/releases', title: '릴리즈' }
          ]
        });
      }
      if (u.pathname === '/api/releases') {
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          projects: [], issues: [], feedbacks: [], cases: [],
          releases: [{
            release: {
              release_id: 'REL-1400', version: 'v2.4.0', state: 'testing', zone: 'secure', workspace_id: 'ws-nerv',
              target_repo_id: 'orders',
              deployment: { candidate_sha: '11223344aabbccdd' },
              stage_states: { 'orders-staging': 'testing' },
              test_schedule: [
                { milestone_id: 'ms-short', stage_id: 'orders-staging', title: '짧은 스모크 체크', status: 'running', mode: 'manual' },
                { milestone_id: 'ms-tall', stage_id: 'orders-staging', title: '매우 긴 상세 검증 항목 — 결제 정산 동시성·카나리·롤백·보안 정책·성능 회귀 전체 체크리스트 확인', status: 'running', mode: 'manual', due_date: '2026-12-31', labels: ['ci', 'canary', 'security', 'p0'], environment: 'staging-kr-1', test_kind: 'e2e-full' },
                { milestone_id: 'ms-mid', stage_id: 'orders-staging', title: '중간 길이 API 호환성 검증', status: 'running', mode: 'manual', due_date: '2026-12-31' }
              ]
            },
            readiness: { milestones_passed: 0, milestones_total: 3, blockers: [] }
          }]
        });
      }
      if (u.pathname.startsWith('/api/')) return send({});
      if (u.pathname === '/i18n/language.ko.json') return send(ko);
      const filePath = path.join(WEB_ROOT, u.pathname);
      if (u.pathname !== '/' && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
        return route.fulfill({ path: filePath });
      }
      if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
        return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
      }
      return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
    });

    await page.goto(`${ORIGIN}/releases`, { waitUntil: 'load' });
    await page.waitForFunction(() => Boolean(document.getElementById('connect') && !document.getElementById('connect').disabled), { timeout: 10000 });
    await page.evaluate(() => {
      const tok = document.getElementById('token');
      if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
      document.getElementById('login-form')?.requestSubmit();
    });

    // Wait for running lane (index 1) with 3 cards in compiled LaneCarousel
    await page.waitForSelector('.milestone-board .lane[data-lane-index="1"] .lane-carousel-range', { timeout: 12000 });
    await page.evaluate(async () => {
      if (document.fonts && document.fonts.ready) await document.fonts.ready;
      const lane = document.querySelector('.milestone-board .lane[data-lane-index="1"]');
      if (lane) lane.scrollIntoView({ block: 'start', behavior: 'instant' });
    });
    await page.waitForTimeout(350);

    const measureReal = () => page.evaluate(() => {
      const lane = document.querySelector('.milestone-board .lane[data-lane-index="1"]');
      const prev = lane.querySelector('.lane-carousel-prev').getBoundingClientRect();
      const next = lane.querySelector('.lane-carousel-next').getBoundingClientRect();
      const range = lane.querySelector('.lane-carousel-range').textContent.trim();
      const activeKey = lane.querySelector('[data-carousel-active="true"]')?.getAttribute('data-milestone-key') || '';
      const activeH = Math.round(lane.querySelector('[data-carousel-active="true"]')?.getBoundingClientRect().height || 0);
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        prevTop: prev.top, prevW: prev.width, prevH: prev.height,
        nextTop: next.top, nextW: next.width, nextH: next.height,
        range, activeKey, activeH
      };
    });

    const r1 = await measureReal();
    assert.equal(r1.overflowX, false, '[real /releases mobile] must not overflow horizontally');
    assert.equal(r1.range, '1 / 3', '[real /releases mobile] initial range must be 1 / 3');
    assert.ok(r1.prevW >= 40 && r1.prevH >= 40, `[real /releases mobile] prev button must be >=40x40 (got ${r1.prevW}x${r1.prevH})`);
    assert.ok(r1.nextW >= 40 && r1.nextH >= 40, `[real /releases mobile] next button must be >=40x40 (got ${r1.nextW}x${r1.nextH})`);

    // Real GWT LaneCarousel mobile LEFT swipe -> 2 / 3 (tall card), raw getBoundingClientRect().top delta === 0
    await dispatchHorizontalSwipe(page, '.milestone-board .lane[data-lane-index="1"] .lane-carousel-stage', 'left');
    await page.waitForTimeout(100);
    const r2 = await measureReal();
    assert.equal(r2.range, '2 / 3', '[real /releases mobile] left swipe must switch to 2 / 3');
    assert.notEqual(r2.activeKey, r1.activeKey, '[real /releases mobile] active card must change on left swipe');
    assert.notEqual(r2.activeH, r1.activeH, `[real /releases mobile] card heights must differ (${r1.activeH} vs ${r2.activeH})`);
    assert.strictEqual(r2.prevTop - r1.prevTop, 0, `[real /releases mobile] raw prev button Y delta must be 0 after left swipe (got ${r2.prevTop - r1.prevTop})`);
    assert.strictEqual(r2.nextTop - r1.nextTop, 0, `[real /releases mobile] raw next button Y delta must be 0 after left swipe (got ${r2.nextTop - r1.nextTop})`);

    // Real GWT LaneCarousel mobile LEFT swipe -> 3 / 3, raw delta === 0
    await dispatchHorizontalSwipe(page, '.milestone-board .lane[data-lane-index="1"] .lane-carousel-stage', 'left');
    await page.waitForTimeout(100);
    const r3 = await measureReal();
    assert.equal(r3.range, '3 / 3', '[real /releases mobile] second left swipe must switch to 3 / 3');
    assert.strictEqual(r3.prevTop - r1.prevTop, 0, `[real /releases mobile] raw prev Y delta must be 0 on 3/3 (got ${r3.prevTop - r1.prevTop})`);
    assert.strictEqual(r3.nextTop - r1.nextTop, 0, `[real /releases mobile] raw next Y delta must be 0 on 3/3 (got ${r3.nextTop - r1.nextTop})`);

    // Real GWT LaneCarousel mobile RIGHT swipe -> back to 2 / 3, raw delta === 0
    await dispatchHorizontalSwipe(page, '.milestone-board .lane[data-lane-index="1"] .lane-carousel-stage', 'right');
    await page.waitForTimeout(100);
    const r4 = await measureReal();
    assert.equal(r4.range, '2 / 3', '[real /releases mobile] right swipe must return to 2 / 3');
    assert.strictEqual(r4.prevTop - r1.prevTop, 0, `[real /releases mobile] raw prev button Y delta must be 0 after right swipe (got ${r4.prevTop - r1.prevTop})`);
    assert.strictEqual(r4.nextTop - r1.nextTop, 0, `[real /releases mobile] raw next button Y delta must be 0 after right swipe (got ${r4.nextTop - r1.nextTop})`);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, 'case-1400-real-releases-mobile-swipe.png') });
    }
  } finally {
    await context.close();
  }
}

async function verifyCompiledCasesBoard(browser) {
  if (!fs.existsSync(path.join(WEB_ROOT, 'cases', 'cases.nocache.js'))) {
    throw new Error('Compiled cases GWT bundle is required for /work/cases LaneCarousel verification');
  }
  const ko = {
    ...JSON.parse(fs.readFileSync(path.join(I18N_SHELL_DIR, 'language.ko.json'), 'utf8')),
    ...JSON.parse(fs.readFileSync(path.join(I18N_CASES_DIR, 'language.ko.json'), 'utf8'))
  };
  const context = await browser.newContext({
    locale: 'ko-KR',
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    reducedMotion: 'reduce'
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  try {
    await page.addInitScript(() => {
      localStorage.setItem('nerv.theme', 'dark');
      localStorage.setItem('nerv.lang', 'ko');
    });
    await page.routeWebSocket('**/api/stream?*', (ws) => {
      ws.onMessage(() => ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} })));
    });
    await page.route('**/*', async (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== ORIGIN) return route.abort();
      const send = (json, status = 200) => route.fulfill({ status, json });
      if (u.pathname === '/auth/options') return send({});
      if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1400' });
      if (u.pathname === '/api/menus') {
        return send({
          zone: 'secure', role: 'admin', manager: true, can_operate: true,
          workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
          workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
          menus: [
            { id: 'dashboard', path: '/dashboard', title: '대시보드' },
            { id: 'cases', path: '/work', title: '업무' }
          ]
        });
      }
      if (u.pathname === '/api/cases') {
        const now = new Date().toISOString();
        return send({
          zone: 'secure', workspace_id: 'ws-nerv',
          seats: { 'orders-api': { seat_id: 'orders-api', display_name: 'orders-api' } },
          active_releases: [],
          cases: [
            { case_id: 'CASE-SHORT', goal: '짧은 케이스 제목', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', created_at: now, updated_at: now },
            { case_id: 'CASE-TALL', goal: '매우 긴 케이스 목표 설명 — 주문 생성과 결제 정산 동시성 경합 해소 및 카나리 배포 롤백 안전성 검증과 회귀 테스트 전체 보강 작업 포함', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', retry_blocker: '검증 환경 준비 대기 중', created_at: now, updated_at: now, labels: ['p0', 'backend', 'security'] },
            { case_id: 'CASE-MID', goal: '중간 길이 케이스 제목과 API 호환성 점검', state: 'cell_running', zone: 'secure', workspace_id: 'ws-nerv', assigned_seat: 'orders-api', created_at: now, updated_at: now }
          ]
        });
      }
      if (u.pathname.startsWith('/api/')) return send({});
      if (u.pathname === '/i18n/language.ko.json') return send(ko);
      const filePath = path.join(WEB_ROOT, u.pathname);
      if (u.pathname !== '/' && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
        return route.fulfill({ path: filePath });
      }
      if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
        return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
      }
      return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
    });

    await page.goto(`${ORIGIN}/work/cases`, { waitUntil: 'load' });
    await page.waitForFunction(() => Boolean(document.getElementById('connect') && !document.getElementById('connect').disabled), { timeout: 10000 });
    await page.evaluate(() => {
      const tok = document.getElementById('token');
      if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
      document.getElementById('login-form')?.requestSubmit();
    });

    // Wait for running lane in /work/cases board with 3 cards
    await page.waitForSelector('.case-board .lane[data-lane-index="1"] .lane-carousel-range', { timeout: 12000 });
    await page.evaluate(async () => {
      if (document.fonts && document.fonts.ready) await document.fonts.ready;
      const lane = document.querySelector('.case-board .lane[data-lane-index="1"]');
      if (lane) lane.scrollIntoView({ block: 'start', behavior: 'instant' });
    });
    await page.waitForTimeout(350);

    const measureCases = () => page.evaluate(() => {
      const lane = document.querySelector('.case-board .lane[data-lane-index="1"]');
      const prev = lane.querySelector('.lane-carousel-prev').getBoundingClientRect();
      const next = lane.querySelector('.lane-carousel-next').getBoundingClientRect();
      const range = lane.querySelector('.lane-carousel-range').textContent.trim();
      const activeH = Math.round(lane.querySelector('[data-carousel-active="true"]')?.getBoundingClientRect().height || 0);
      return {
        overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
        prevTop: prev.top, nextTop: next.top, range, activeH
      };
    });

    const c1 = await measureCases();
    assert.equal(c1.overflowX, false, '[real /work/cases mobile] must not overflow horizontally');
    assert.equal(c1.range, '1 / 3', '[real /work/cases mobile] initial range must be 1 / 3');

    // Left swipe -> 2 / 3 (tall case card), raw top delta === 0
    await dispatchHorizontalSwipe(page, '.case-board .lane[data-lane-index="1"] .lane-carousel-stage', 'left');
    await page.waitForTimeout(100);
    const c2 = await measureCases();
    assert.equal(c2.range, '2 / 3');
    assert.notEqual(c2.activeH, c1.activeH, `[real /work/cases mobile] card heights must differ (${c1.activeH} vs ${c2.activeH})`);
    assert.strictEqual(c2.prevTop - c1.prevTop, 0, `[real /work/cases mobile] raw prev Y delta must be 0 (got ${c2.prevTop - c1.prevTop})`);
    assert.strictEqual(c2.nextTop - c1.nextTop, 0, `[real /work/cases mobile] raw next Y delta must be 0 (got ${c2.nextTop - c1.nextTop})`);

    // Right swipe -> back to 1 / 3, raw top delta === 0
    await dispatchHorizontalSwipe(page, '.case-board .lane[data-lane-index="1"] .lane-carousel-stage', 'right');
    await page.waitForTimeout(100);
    const c3 = await measureCases();
    assert.equal(c3.range, '1 / 3');
    assert.strictEqual(c3.prevTop - c1.prevTop, 0);
    assert.strictEqual(c3.nextTop - c1.nextTop, 0);
  } finally {
    await context.close();
  }
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyFixtureViewport(browser, { width: 1440, height: 900, tag: 'desktop-1440' });
    await verifyFixtureViewport(browser, { width: 390, height: 844, tag: 'mobile-390' });
    await verifyCompiledReleasesBoardSwipe(browser);
    await verifyCompiledCasesBoard(browser);
    console.log('CASE-NERV-1400 browser E2E PASSED (desktop 1440 + mobile 390 + real GWT /releases & /work/cases LaneCarousel left/right swipe + raw getBoundingClientRect().top delta===0 + 40px touch target + keyboard nav)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
