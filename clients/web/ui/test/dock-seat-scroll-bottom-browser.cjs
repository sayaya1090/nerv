'use strict';

// Run after assembleConsole with Playwright Chromium.
// Verifies #1225: switching #dock-seat always scrolls #dock-messages to the newest output (bottom),
// while scrolling up to read history within the same companion is never overridden.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');
const { open } = require('./demo-page.cjs');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';

function buildLongHistory(seatId, label, count = 18) {
  const list = [];
  const base = Date.parse('2026-12-29T09:00:00Z');
  for (let i = 1; i <= count; i++) {
    const ts = new Date(base + i * 60000).toISOString();
    list.push({
      inquiry_id: `inq-${seatId}-${i}`,
      seat_id: seatId,
      session_id: `sess-${seatId}`,
      question: `[${label}] 질문 #${i}: 상세 점검 내용과 로그 확인 요청입니다.`,
      answer: `[${label}] 응답 #${i}:\n- 항목 A 점검 완료\n- 항목 B 로그 검증 완료\n- 결론: ${seatId} 메시지 #${i} 정상 처리됨.`,
      created_at: ts,
      completed_at: ts,
      status: 'completed',
    });
  }
  return list;
}

async function seedLongSeatThreads(page) {
  await page.evaluate(({ alphaHist, betaHist }) => {
    window.__extraAlphaCount = 0;
    const origFetch = window.fetch;
    window.fetch = async (url, init) => {
      const resp = await origFetch(url, init);
      const u = String(url);
      if (/\/api\/seats(\?|$)/.test(u)) {
        const data = await resp.json();
        data.seats = [
          { seat_id: 'seat-alpha', display_name: '알파 컴패니언', zone: 'secure', role: 'Core', delegate: 'codex', model: 'gpt' },
          { seat_id: 'seat-beta', display_name: '베타 컴패니언', zone: 'secure', role: 'UI/UX', delegate: 'agy', model: 'gemini' },
        ];
        const alphaExtra = [];
        for (let k = 1; k <= window.__extraAlphaCount; k++) {
          const ts = new Date(Date.parse('2026-12-29T10:00:00Z') + k * 10000).toISOString();
          alphaExtra.push({
            inquiry_id: `inq-seat-alpha-live-${k}`,
            seat_id: 'seat-alpha',
            session_id: 'sess-seat-alpha',
            question: `실시간 추가 질문 #${k}`,
            answer: `실시간 추가 응답 #${k}\n새 출력이 도착했습니다.`,
            created_at: ts,
            completed_at: ts,
            status: 'completed',
          });
        }
        data.inquiries = {
          'seat-alpha': [...alphaHist, ...alphaExtra],
          'seat-beta': betaHist,
        };
        data.preferred_sessions = { 'seat-alpha': 'sess-seat-alpha', 'seat-beta': 'sess-seat-beta' };
        return Response.json(data, { status: resp.status });
      }
      return resp;
    };
  }, {
    alphaHist: buildLongHistory('seat-alpha', '알파', 18),
    betaHist: buildLongHistory('seat-beta', '베타', 20),
  });
}

async function verifyViewport(browser, { width, height, label }) {
  const page = await open(browser, width);
  await page.setViewportSize({ width, height });
  try {
    await seedLongSeatThreads(page);
    await page.evaluate(() => {
      const btn = document.getElementById('refresh');
      if (btn && typeof btn.onclick === 'function') btn.onclick();
    });
    await page.waitForFunction(() => {
      const sel = document.getElementById('dock-seat');
      return sel && sel.querySelector('md-select-option[value="seat-beta"]');
    }, { timeout: 10000 });

    // Open dock drawer
    await page.locator('#dock-toggle').click();
    await page.waitForFunction(() => {
      const box = document.getElementById('dock-messages');
      return box && box.scrollHeight > box.clientHeight + 200;
    }, { timeout: 10000 });
    await page.waitForTimeout(250);

    // 1. Initial open on seat-alpha should be at bottom
    const initial = await page.evaluate(() => {
      const box = document.getElementById('dock-messages');
      return {
        seat: document.getElementById('dock-seat')?.value,
        scrollTop: Math.round(box.scrollTop),
        gap: Math.round(box.scrollHeight - box.scrollTop - box.clientHeight),
        scrollHeight: Math.round(box.scrollHeight),
        clientHeight: Math.round(box.clientHeight),
      };
    });
    assert.ok(initial.gap <= 4, `${label}: initial open must be at bottom, got gap=${initial.gap}`);

    // 2. Scroll UP on seat-alpha to read older history
    const scrolledUp = await page.evaluate(async () => {
      const box = document.getElementById('dock-messages');
      box.scrollTop = 0;
      box.dispatchEvent(new Event('scroll'));
      await new Promise(r => setTimeout(r, 150));
      return {
        scrollTop: Math.round(box.scrollTop),
        gap: Math.round(box.scrollHeight - box.scrollTop - box.clientHeight),
        jumpBtnVisible: !document.getElementById('dock-scroll-bottom')?.hidden,
      };
    });
    assert.equal(scrolledUp.scrollTop, 0, `${label}: expected scrollTop=0 after scrolling up`);
    assert.equal(scrolledUp.jumpBtnVisible, true, `${label}: expected #dock-scroll-bottom button visible when scrolled up`);

    // 3. Same-seat incremental update while user is reading history must NOT force scroll to bottom
    const afterSameSeatLive = await page.evaluate(async () => {
      window.__extraAlphaCount = 1;
      const btn = document.getElementById('refresh');
      if (btn && typeof btn.onclick === 'function') btn.onclick();
      await new Promise(r => setTimeout(r, 500));
      const box = document.getElementById('dock-messages');
      return {
        scrollTop: Math.round(box.scrollTop),
        gap: Math.round(box.scrollHeight - box.scrollTop - box.clientHeight),
        textHasNew: box.textContent.includes('실시간 추가 응답 #1'),
      };
    });
    assert.ok(afterSameSeatLive.scrollTop < 120, `${label}: same-seat update must preserve user reading position near top, got scrollTop=${afterSameSeatLive.scrollTop}`);

    // 4. Switch #dock-seat to seat-beta -> MUST land at the very bottom (newest output)
    await page.locator('#dock-seat').click();
    await page.locator('#dock-seat md-select-option[value="seat-beta"]').waitFor({ state: 'visible', timeout: 5000 });
    await page.locator('#dock-seat md-select-option[value="seat-beta"]').click();
    await page.waitForFunction(() => document.getElementById('dock-seat')?.value === 'seat-beta', { timeout: 5000 });
    await page.waitForTimeout(300);

    const afterSwitchBeta = await page.evaluate(() => {
      const box = document.getElementById('dock-messages');
      const msgs = box.querySelectorAll('.dock-msg');
      const last = msgs[msgs.length - 1];
      const boxRect = box.getBoundingClientRect();
      const lastRect = last ? last.getBoundingClientRect() : null;
      return {
        seat: document.getElementById('dock-seat')?.value,
        msgCount: msgs.length,
        scrollTop: Math.round(box.scrollTop),
        scrollHeight: Math.round(box.scrollHeight),
        clientHeight: Math.round(box.clientHeight),
        gap: Math.round(box.scrollHeight - box.scrollTop - box.clientHeight),
        lastText: last?.textContent?.slice(0, 80) || '',
        lastVisible: Boolean(lastRect && lastRect.bottom <= boxRect.bottom + 8 && lastRect.top >= boxRect.top - lastRect.height),
        jumpBtnHidden: Boolean(document.getElementById('dock-scroll-bottom')?.hidden),
      };
    });
    assert.equal(afterSwitchBeta.seat, 'seat-beta');
    assert.ok(afterSwitchBeta.scrollTop > 200, `${label}: seat-beta must be scrolled down into long history, got scrollTop=${afterSwitchBeta.scrollTop}`);
    assert.ok(afterSwitchBeta.gap <= 4, `${label}: seat-beta must land at bottom (gap <= 4), got gap=${afterSwitchBeta.gap}`);
    assert.equal(afterSwitchBeta.lastVisible, true, `${label}: newest message on seat-beta must be visible`);
    assert.equal(afterSwitchBeta.jumpBtnHidden, true, `${label}: #dock-scroll-bottom must be hidden at bottom`);

    if (CAPTURE_DIR) {
      await page.screenshot({ path: path.join(CAPTURE_DIR, `dock-1225-after-${width}-ko.png`), fullPage: false });
    }

    // 5. Scroll UP on seat-beta, then switch BACK to seat-alpha -> MUST again land at the very bottom
    await page.evaluate(async () => {
      const box = document.getElementById('dock-messages');
      box.scrollTop = 0;
      box.dispatchEvent(new Event('scroll'));
      await new Promise(r => setTimeout(r, 150));
    });
    await page.locator('#dock-seat').click();
    await page.locator('#dock-seat md-select-option[value="seat-alpha"]').waitFor({ state: 'visible', timeout: 5000 });
    await page.locator('#dock-seat md-select-option[value="seat-alpha"]').click();
    await page.waitForFunction(() => document.getElementById('dock-seat')?.value === 'seat-alpha', { timeout: 5000 });
    await page.waitForTimeout(300);

    const afterSwitchBackAlpha = await page.evaluate(() => {
      const box = document.getElementById('dock-messages');
      return {
        scrollTop: Math.round(box.scrollTop),
        gap: Math.round(box.scrollHeight - box.scrollTop - box.clientHeight),
        jumpBtnHidden: Boolean(document.getElementById('dock-scroll-bottom')?.hidden),
      };
    });
    assert.ok(afterSwitchBackAlpha.scrollTop > 200, `${label}: switching back to seat-alpha must land at bottom, got scrollTop=${afterSwitchBackAlpha.scrollTop}`);
    assert.ok(afterSwitchBackAlpha.gap <= 4, `${label}: switching back to seat-alpha gap must be <= 4, got ${afterSwitchBackAlpha.gap}`);
    assert.equal(afterSwitchBackAlpha.jumpBtnHidden, true, `${label}: #dock-scroll-bottom must be hidden after switching back`);

    console.log(`PASS [${label}] initialGap=${initial.gap}px sameSeatLockedTop=${afterSameSeatLive.scrollTop}px betaGap=${afterSwitchBeta.gap}px backAlphaGap=${afterSwitchBackAlpha.gap}px`);
  } finally {
    await page.close();
  }
}

async function run() {
  const browser = await chromium.launch({ headless: true });
  try {
    await verifyViewport(browser, { width: 1440, height: 900, label: 'desktop-1440' });
    await verifyViewport(browser, { width: 390, height: 844, label: 'mobile-390' });
    console.log('ALL DOCK SEAT SWITCH SCROLL-TO-BOTTOM CHECKS PASSED');
  } finally {
    await browser.close();
  }
}

run().catch(err => {
  console.error(err);
  process.exit(1);
});
