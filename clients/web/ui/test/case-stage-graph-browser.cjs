'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const DEMO_DIR = path.resolve(__dirname, '../build/demo');
const FALLBACK_DEMO_DIR = path.resolve(__dirname, '../demo/dist');
const BUILD_DIR = path.resolve(__dirname, '../build/console');
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.wasm': 'application/wasm',
};

function startStaticServer(rootDir) {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const cleanUrl = (req.url || '/').split('?')[0].replace(/^\/nerv-demo(?=\/|$)/, '') || '/';
      let filePath = path.join(rootDir, cleanUrl === '/' ? 'index.html' : cleanUrl);
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(rootDir, 'index.html');
      }
      const ext = path.extname(filePath);
      res.writeHead(200, { 'Content-Type': MIME[ext] || 'application/octet-stream' });
      fs.createReadStream(filePath).pipe(res);
    });
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      resolve({ server, url: `http://127.0.0.1:${port}` });
    });
  });
}

// 7-step complex case: 2 done (compact), 1 in_progress (current + 3 parallel handoffs),
// 1 blocked (alert), 1 failed (alert), 2 pending + 1 unlinked case-level handoff.
const MANY_STEPS = [
  {
    step_id: 'st-1',
    title: '1단계 사전 조사 및 기존 분산 트레이싱/프로메테우스 메트릭 수집 경로 정합성 확인 완료',
    status: 'done',
    assigned_seat: 'platform-architect',
    detail: '기존 수집 파이프라인의 누락 구간을 식별하고 계약을 정리했습니다.',
    todos: [
      { step_id: 'td-1a', title: '스팬 태그 누락 구간 식별', status: 'done' },
      { step_id: 'td-1b', title: '하위 호환 계약 검토', status: 'done' },
    ],
  },
  {
    step_id: 'st-2',
    title: '2단계 OpenAPI 계약 초안 작성 및 보안 경계 감사 완료 (backward-compatibility-verified-v2)',
    status: 'done',
    assigned_seat: 'platform-architect',
    completion: 'report',
  },
  {
    step_id: 'st-3',
    title: '3단계 결제 정산 API와 주문 조회 캐시 무효화 경로 동시 수정 및 경합 방어 로직 구현',
    status: 'in_progress',
    assigned_seat: 'orders-api',
    completion: 'change+go-test',
    detail: '병렬 피어 협업 3건으로 결제 계약·보안 감사·UI 대시보드 표시를 동시에 검증 중입니다.',
    todos: [
      { step_id: 'td-3a', title: '캐시 무효화 락 경합 제거', status: 'done' },
      { step_id: 'td-3b', title: '정산 트랜잭션 회귀 테스트 추가', status: 'pending' },
      { step_id: 'td-3c', title: '동시성 스트레스 테스트 통과', status: 'pending' },
    ],
  },
  {
    step_id: 'st-4',
    title: '4단계 운영자 보호 경로 승인 대기 및 외부 결제 게이트웨이 샌드박스 키 발급 차단 해소',
    status: 'blocked',
    assigned_seat: 'payments-api',
    detail: '선행 승인 결정(DEC-401) 완료 전까지 차단 상태입니다.',
  },
  {
    step_id: 'st-5',
    title: '5단계 통합 회귀 테스트 스위트 실행 중 일시적 타임아웃 실패 원인 재현 및 재시도',
    status: 'failed',
    assigned_seat: 'release-coordinator',
    completion: 'test:e2e',
  },
  {
    step_id: 'st-6',
    title: '6단계 스테이징 카나리 배포 후 360px/1440px UI·API 종단 간 회귀 검증',
    status: 'pending',
    assigned_seat: 'release-coordinator',
  },
  {
    step_id: 'st-7',
    title: '7단계 최종 릴리즈 노트 정리 및 프로덕션 승격 체크리스트 마감',
    status: 'pending',
    assigned_seat: 'release-coordinator',
  },
];

const PARALLEL_HANDOFFS = [
  {
    id: 'peer-h1',
    step: 'st-3',
    from: 'orders-api',
    to: 'payments-api',
    status: 'running',
    request: '정산 API 응답 스키마 변경 호환성 검증 및 동시성 부하 테스트 요청',
    expected: 'p99 < 120ms 및 계약 호환 확인',
    child_case: 'CASE-peer-h1',
  },
  {
    id: 'peer-h2',
    step: 'st-3',
    from: 'orders-api',
    to: 'platform-architect',
    status: 'delivered',
    request: 'OpenAPI 계약 하위호환 검토',
    expected: '호환 여부 회신',
    result: '하위호환 이상 없음 확인 완료',
    child_case: 'CASE-peer-h2',
  },
  {
    id: 'peer-h3',
    step: 'st-3',
    from: 'orders-api',
    to: 'release-coordinator',
    status: 'delivered',
    failed: true,
    request: '카나리 사전 스모크 실행',
    expected: '스모크 통과',
    result: '샌드박스 시크릿 미설정으로 실패',
    child_case: 'CASE-peer-h3',
  },
  {
    id: 'peer-orphan',
    step: '',
    from: 'orders-api',
    to: 'platform-architect',
    status: 'delivered',
    request: '케이스 전역 보안 경계 검토',
    expected: '승인 의견',
    result: '이상 없음',
    child_case: 'CASE-peer-orphan',
  },
];

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');

  try {
    for (const vp of [
      { name: 'desktop-1440', width: 1440, height: 900 },
      { name: 'mobile-390', width: 390, height: 844 },
      { name: 'mobile-360', width: 360, height: 800 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1507Steps() {
          const origFetch = window.fetch;
          let currentSteps = ${JSON.stringify(MANY_STEPS)};
          const handoffs = ${JSON.stringify(PARALLEL_HANDOFFS)};
          window.__set1507Steps = (next) => { currentSteps = next; };
          window.fetch = async (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            const method = (init && init.method || 'GET').toUpperCase();
            if (/\\/api\\/cases\\/CASE-18\\/steps$/.test(u.pathname) && (method === 'POST' || method === 'PUT')) {
              let body = {};
              try { body = JSON.parse(init.body || '{}'); } catch (_) {}
              if (Array.isArray(body.steps)) currentSteps = body.steps;
              return new Response(JSON.stringify({ ok: true, steps: currentSteps }), {
                status: 200, headers: { 'Content-Type': 'application/json' }
              });
            }
            const res = await origFetch(input, init);
            if (/\\/api\\/cases(\\/CASE-18)?$/.test(u.pathname) && method === 'GET') {
              const data = await res.clone().json();
              const patch = c => {
                if (c && c.case_id === 'CASE-18') {
                  c.steps = currentSteps;
                  c.peer_work = handoffs;
                }
              };
              if (Array.isArray(data.cases)) data.cases.forEach(patch);
              if (data.case) patch(data.case);
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return res;
          };
        })();`,
      }));

      await page.goto(url + basePath + '/cases/CASE-18', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 2500 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('.case-stage-timeline .case-stage-step').first().waitFor({ state: 'visible', timeout: 12000 });
      await page.waitForTimeout(350);

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          await page.waitForTimeout(160);

          const m = await page.evaluate(() => {
            const steps = Array.from(document.querySelectorAll('.case-stage-timeline > .case-stage-step'));
            const rects = steps.map(el => el.getBoundingClientRect());
            let overlaps = 0;
            for (let i = 1; i < rects.length; i++) {
              if (rects[i].top < rects[i - 1].bottom - 1) overlaps++;
            }
            const cur = document.querySelector('.case-stage-step.is-current[aria-current="step"]');
            const blockedAlert = document.querySelector('.case-stage-step.is-alert[data-step-status="blocked"]');
            const failedAlert = document.querySelector('.case-stage-step.is-alert[data-step-status="failed"]');
            const compactDoneCount = document.querySelectorAll('.case-stage-step.is-compact[data-step-status="done"]').length;
            const stepHandoffCount = document.querySelectorAll('.case-stage-step[data-step-id="st-3"] .case-stage-handoff-card').length;
            const orphanHandoffCount = document.querySelectorAll('.case-stage-orphan-handoffs .case-stage-handoff-card').length;
            const summaryPill = document.querySelector('.case-stage-summary-pill')?.getAttribute('data-stage-summary') || '';
            const hasEditor = Boolean(document.querySelector('details.case-steps-editor'));
            const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
            const titleClipped = Array.from(document.querySelectorAll('.case-stage-title'))
              .some(t => t.scrollWidth > t.clientWidth + 2);
            return {
              stepCount: steps.length,
              overlaps,
              hasCurrent: Boolean(cur),
              hasBlockedAlert: Boolean(blockedAlert),
              hasFailedAlert: Boolean(failedAlert),
              compactDoneCount,
              stepHandoffCount,
              orphanHandoffCount,
              summaryPill,
              hasEditor,
              overflow,
              titleClipped,
            };
          });

          const tag = `${vp.name}/${lg}/${theme}`;
          assert.equal(m.stepCount, 7, `${tag}: expected 7 timeline steps (got ${m.stepCount})`);
          assert.equal(m.overlaps, 0, `${tag}: timeline steps must not overlap`);
          assert.equal(m.hasCurrent, true, `${tag}: active step must have .is-current and aria-current=step`);
          assert.equal(m.hasBlockedAlert, true, `${tag}: blocked step must have .is-alert`);
          assert.equal(m.hasFailedAlert, true, `${tag}: failed step must have .is-alert`);
          assert.equal(m.compactDoneCount, 2, `${tag}: 2 completed steps must render compact`);
          assert.equal(m.stepHandoffCount, 3, `${tag}: 3 parallel handoffs must render under st-3`);
          assert.equal(m.orphanHandoffCount, 1, `${tag}: 1 unlinked handoff must render in orphan section`);
          assert.equal(m.summaryPill, '2/7', `${tag}: summary pill must report 2/7`);
          assert.equal(m.hasEditor, true, `${tag}: step editor disclosure must remain intact`);
          assert.equal(m.overflow, false, `${tag}: must not overflow horizontally`);
          assert.equal(m.titleClipped, false, `${tag}: long step titles must wrap without clipping`);
        }
      }

      // Keyboard SVG disclosure + step editor save + live refresh regression
      const svgSum = page.locator('.case-stage-svg-summary');
      await svgSum.focus();
      await page.keyboard.press('Enter');
      await page.locator('.case-stage-svg-disclosure svg.flow-svg.stage-graph').waitFor({ timeout: 5000 });

      const edSum = page.locator('details.case-steps-editor > summary');
      await edSum.focus();
      await page.keyboard.press('Enter');
      await page.locator('#case-steps-textarea textarea').waitFor({ timeout: 5000 });
      await page.locator('#case-steps-textarea textarea').fill(
        '- [x] @platform-architect 1단계 완료\n- [x] @orders-api 2단계 편집 저장 완료\n- [-] @release-coordinator 3단계 실시간 진행 확인'
      );
      await page.locator('#save-case-steps-btn').click();
      await page.waitForFunction(() => {
        const pill = document.querySelector('.case-stage-summary-pill');
        return pill && pill.getAttribute('data-stage-summary') === '2/3';
      }, null, { timeout: 8000 });

      // Simulate live refresh advancing 3rd step to done -> 3/3
      await page.evaluate(() => {
        window.__set1507Steps([
          { step_id: 's1', title: '1단계 완료', status: 'done', assigned_seat: 'platform-architect' },
          { step_id: 's2', title: '2단계 편집 저장 완료', status: 'done', assigned_seat: 'orders-api' },
          { step_id: 's3', title: '3단계 실시간 갱신 완료', status: 'done', assigned_seat: 'release-coordinator' },
        ]);
        const refBtn = document.getElementById('refresh');
        if (refBtn) refBtn.click();
      });
      await page.waitForFunction(() => {
        const pill = document.querySelector('.case-stage-summary-pill');
        return pill && pill.getAttribute('data-stage-summary') === '3/3';
      }, null, { timeout: 8000 });
      const liveOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(liveOverflow, false, `${vp.name}: must not overflow after live refresh`);

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: 7 steps (2 compact done, 1 current+3 parallel handoffs, 1 blocked, 1 failed, 2 pending, 1 orphan handoff), 0 overlap, 0 overflow, editor save (2/3) + live refresh (3/3) + keyboard SVG=ok`);
    }
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
