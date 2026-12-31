'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { chromium } = require('playwright');

const uiRoot = path.resolve(__dirname, '..');
const demoDist = fs.existsSync(path.join(uiRoot, 'demo', 'dist', 'index.html'))
  ? path.join(uiRoot, 'demo', 'dist')
  : path.join(uiRoot, 'build', 'demo');

function mimeType(filePath) {
  const ext = path.extname(filePath).toLowerCase();
  if (ext === '.html') return 'text/html; charset=utf-8';
  if (ext === '.js' || ext === '.mjs') return 'application/javascript; charset=utf-8';
  if (ext === '.css') return 'text/css; charset=utf-8';
  if (ext === '.json') return 'application/json; charset=utf-8';
  if (ext === '.svg') return 'image/svg+xml';
  if (ext === '.wasm') return 'application/wasm';
  return 'application/octet-stream';
}

function startStaticServer(rootDir) {
  const indexHtml = fs.readFileSync(path.join(rootDir, 'index.html'), 'utf8');
  const baseMatch = indexHtml.match(/data-base="([^"]+)"/i) || indexHtml.match(/<base\s+href="([^"]+)"/i);
  const basePath = baseMatch ? baseMatch[1].replace(/\/+$/, '') : '';
  return new Promise(resolve => {
    const server = http.createServer((req, res) => {
      let cleanPath = (req.url || '/').split('?')[0];
      if (basePath && cleanPath.startsWith(basePath)) {
        cleanPath = cleanPath.slice(basePath.length) || '/';
      }
      let filePath = path.join(rootDir, cleanPath === '/' ? 'index.html' : cleanPath);
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(rootDir, 'index.html');
      }
      res.writeHead(200, { 'Content-Type': mimeType(filePath) });
      fs.createReadStream(filePath).pipe(res);
    });
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, url: `http://127.0.0.1:${server.address().port}${basePath}` });
    });
  });
}

const SEED_JS = `
;(function seed1447E2E() {
  let refreshTick = 0;
  window.__trigger1447Tick = () => { refreshTick += 1; };
  window.__1447Requests = [];
  const origFetch = window.fetch;
  window.fetch = async (input, init) => {
    const u = new URL(typeof input === 'string' ? input : input.url, location.href);
    const apiPath = u.pathname.replace(/^.*\\/api\\//, '/api/');
    const method = ((init && init.method) || (typeof input !== 'string' && input.method) || 'GET').toUpperCase();
    if (method === 'POST' && /^\\/api\\/cases\\/[^/]+\\/(solve|protected-paths\\/request)$/.test(apiPath)) {
      let parsed = {};
      try { parsed = init && init.body ? JSON.parse(String(init.body)) : {}; } catch (_) {}
      window.__1447Requests.push({ method, path: apiPath, body: parsed });
      return new Response(JSON.stringify({ ok: true, status: 'accepted' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    const res = await origFetch(input, init);
    if (!res.ok) return res;
    if (apiPath === '/api/cases' || apiPath.startsWith('/api/cases/')) {
      const body = await res.json();
      const ts = new Date(Date.parse('2026-12-31T04:20:00Z') + refreshTick * 15000).toISOString();
      const emptyCase = {
        case_id: 'CASE-1432-EMPTY',
        goal: '[플러그인/계약] 서비스 레지스트리 v1 및 호스트 전용 커넥터 경계 설계',
        details: '',
        state: 'triage',
        zone: 'secure',
        workspace_id: 'nerv',
        project_id: 'nerv-core',
        assigned_seat: 'core-system',
        assigned_session: 'ws-040183f59825331a4ed564af17c4c02c',
        target_release_id: 'REL-2026.12.31-v0.10.111',
        auto_merge_on_verify: true,
        evidence_secured: false,
        created_at: '2026-12-31T01:00:00Z',
        updated_at: ts,
        appetite: { elapsed_minutes: 18, max_minutes: 60, spent_usd: 0.42, max_cost_usd: 2.0 },
        progress: {
          state: 'queued',
          owner: '코어 시스템',
          target: 'https://github.com/sayaya1090/nerv/issues/1432#issuecomment-1234567890-very-long-anchor',
          reason: '기존 계약 검토 대기 중입니다.\\n두 번째 줄에서 긴 식별자 CASE-NERV-1432-SERVICE-BINDING-VERIFICATION-20261231을 표시합니다.',
          next: '합의 완료 후 자동 시작합니다.'
        },
        external_links: [{ kind: 'issue', label: 'github:sayaya1090/nerv#1432', url: 'https://github.com/sayaya1090/nerv/issues/1432' }]
      };
      const longMdCase = {
        case_id: 'CASE-1447-LONG-MD',
        goal: '[UX/업무 상세] 긴 Markdown 본문·다단계 목록·대기 결정 복합 케이스',
        details: [
          '## 배경 및 문제 요약',
          '첫 문단에서 핵심 맥락을 설명합니다.',
          '',
          '- 항목 1: https://github.com/sayaya1090/nerv/blob/release/v0.10.111/clients/web/ui/cases-ui/CaseDetailOverviewTab.java',
          '- 항목 2: CASE_DETAIL_OVERVIEW_METRICS_GRID_CONTAINER_QUERY_FALLBACK_VERIFICATION_TOKEN',
          '',
          '두 번째 문단은 펼치기/접기 동작과 문단 간격을 검증하기 위한 본문입니다.'
        ].join('\\n'),
        state: 'blocked_on_decision',
        zone: 'secure',
        workspace_id: 'nerv',
        project_id: 'nerv-console',
        assigned_seat: 'ui-ux',
        assigned_session: 'sess-ui-1447',
        target_release_id: 'REL-2026.12.31-v0.10.111',
        auto_merge_on_verify: true,
        evidence_secured: true,
        protected_paths_allowed: true,
        created_at: '2026-12-31T01:30:00Z',
        updated_at: ts,
        appetite: { elapsed_minutes: 34, max_minutes: 45, spent_usd: 1.15, max_cost_usd: 2.0 },
        progress: {
          state: 'blocked_on_decision',
          owner: 'UI/UX',
          target: 'dec-1447-01',
          reason: '운영자 승인 대기 중 — 760/761px 경계에서 2열과 1열 전환 기준 확인 필요',
          next: '인라인 결정 카드에서 승인하면 즉시 구현을 재개합니다.'
        },
        decisions: [{
          decision_id: 'dec-1447-01',
          headline: '레이아웃 변경안 승인 요청',
          context: '헤더 아래 전체 폭 탭과 컨테이너 폭 기반 개요 2열/1열 전환을 적용할까요?',
          resolved: false,
          options: [{ option_id: 'approve', label: '승인' }, { option_id: 'reject', label: '반려' }]
        }]
      };
      const runningCase = {
        case_id: 'CASE-1447-RUNNING',
        goal: '[UX/업무 상세] 실행 중 케이스 최신 진행 및 갱신 시각 확인',
        details: '실행 중 상태에서는 실행 및 제어 탭이 우선 선택되고 최신 진행 내용을 바로 확인할 수 있어야 합니다.',
        state: 'cell_running',
        zone: 'secure',
        workspace_id: 'nerv',
        assigned_seat: 'ui-ux',
        assigned_session: 'sess-run-1447',
        protected_paths_pending: true,
        created_at: '2026-12-31T02:00:00Z',
        updated_at: ts,
        active_runs: [{
          run_id: 'run-1447-live',
          seat_id: 'ui-ux',
          session_id: 'sess-run-1447',
          delegate: 'agy',
          started_at: '2026-12-31T04:15:00Z',
          status: 'running',
          output_headline: 'Playwright responsive verification',
          latest_output: 'Running Playwright responsive verification (1440px, 761px, 760px, 390px, 200% zoom)...'
        }]
      };
      const verifiedCase = {
        case_id: 'CASE-1447-VERIFIED',
        goal: '[UX/업무 상세] 완료된 케이스 결과 요약 및 검증 근거 탐색',
        details: '완료 후에는 검증 근거와 제출 결과를 빠르게 찾을 수 있어야 합니다.',
        state: 'verified',
        zone: 'secure',
        workspace_id: 'nerv',
        assigned_seat: 'ui-ux',
        assigned_session: 'sess-ver-1447',
        target_release_id: 'REL-2026.12.31-v0.10.111',
        auto_merge_on_verify: true,
        evidence_secured: true,
        created_at: '2026-12-31T00:30:00Z',
        updated_at: ts,
        submitted_results: [{
          seat: 'ui-ux',
          step: 'case_solve',
          report: '검증 근거: 데스크톱·모바일 6조합 및 200% 확대 회귀 통과 (0 overflow, 0 pageerror).'
        }]
      };
      body.cases = [emptyCase, longMdCase, runningCase, verifiedCase, ...(body.cases || [])];
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return res;
  };
})();
`;

async function loginAs(page, role) {
  const sel = role === 'viewer'
    ? '[data-demo-role="viewer"], .demo-role-card:nth-of-type(2)'
    : '[data-demo-role="admin"], .demo-role-card';
  const btn = page.locator(sel).first();
  if (await btn.isVisible({ timeout: 5000 }).catch(() => false)) {
    await btn.click();
    return;
  }
  const fallbackText = role === 'viewer' ? '열람자로 체험' : '관리자로 체험';
  const fb = page.getByText(fallbackText, { exact: true });
  if (await fb.isVisible({ timeout: 2000 }).catch(() => false)) await fb.click();
}

async function main() {
  if (!fs.existsSync(path.join(demoDist, 'index.html'))) {
    throw new Error(`demo/dist not found at ${demoDist}; run demo/build-demo.mjs first`);
  }
  const mockSrc = fs.readFileSync(path.join(demoDist, 'demo-mock.js'), 'utf8');
  const { server, url } = await startStaticServer(demoDist);
  const browser = await chromium.launch({ headless: true });

  const matrix = [
    { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko', caseId: 'CASE-1432-EMPTY', isMobile: false },
    { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en', caseId: 'CASE-1447-LONG-MD', isMobile: false },
    { name: 'w761-dark-ko', width: 761, height: 900, theme: 'dark', lang: 'ko', caseId: 'CASE-1432-EMPTY', isMobile: true },
    { name: 'w760-dark-ko', width: 760, height: 900, theme: 'dark', lang: 'ko', caseId: 'CASE-1432-EMPTY', isMobile: true },
    { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko', caseId: 'CASE-1432-EMPTY', isMobile: true },
    { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en', caseId: 'CASE-1447-LONG-MD', isMobile: true },
  ];

  try {
    // 1. Core 6-viewport layout + empty details + long Markdown + tab switch + expand/collapse
    for (const tc of matrix) {
      const ctx = await browser.newContext({
        viewport: { width: tc.width, height: tc.height },
        locale: tc.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.addInitScript(({ theme, lang }) => {
        try {
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.lang', lang);
        } catch (_) {}
      }, { theme: tc.theme, lang: tc.lang });
      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + '\n' + SEED_JS
      }));

      await page.goto(url + '/work/cases/' + tc.caseId, { waitUntil: 'domcontentloaded' });
      await loginAs(page, 'admin');
      await page.locator(`[data-case-detail="${tc.caseId}"]`).waitFor({ timeout: 12000 });

      const m = await page.evaluate((cid) => {
        const tabs = document.querySelector('md-tabs.case-detail-tabs');
        const ws = document.querySelector('.case-detail-workspace');
        const sidebar = document.querySelector('.case-detail-sidebar');
        const disc = document.querySelector('.case-sidebar-disclosure');
        const grid = document.querySelector('.case-metrics-grid');
        const tR = tabs.getBoundingClientRect();
        const wR = ws.getBoundingClientRect();
        const sR = sidebar.getBoundingClientRect();
        const gcs = getComputedStyle(grid);
        let maxFieldDelta = 0;
        for (const f of grid.querySelectorAll(':scope > .field')) {
          const k = f.children[0], v = f.children[1];
          if (k && v) {
            const d = Math.abs(k.getBoundingClientRect().top - v.getBoundingClientRect().top);
            if (d > maxFieldDelta) maxFieldDelta = d;
          }
        }
        return {
          tabsAboveWs: tR.bottom <= wR.top + 2 && tR.bottom <= sR.top + 2,
          tabsFullWidth: tR.width >= wR.width - 4,
          sidebarOpen: disc ? disc.hasAttribute('open') : null,
          alignItems: gcs.alignItems,
          rowGap: parseFloat(gcs.rowGap) || 0,
          maxFieldDelta,
          hasAssigneeChip: Boolean(document.querySelector('#case-header-assignee-slot .case-header-assignee-chip')),
          emptyDetailsHasBox: cid === 'CASE-1432-EMPTY' ? Boolean(document.querySelector('[data-case-section="overview"] .case-details-body')) : false,
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      }, tc.caseId);

      assert.equal(m.tabsAboveWs, true, `${tc.name}: full-width tabs must sit above workspace and sidebar`);
      assert.equal(m.tabsFullWidth, true, `${tc.name}: tabs must span full workspace width`);
      assert.equal(m.hasAssigneeChip, true, `${tc.name}: header must show assignee chip`);
      assert.equal(m.emptyDetailsHasBox, false, `${tc.name}: empty details case must not render empty details box`);
      assert.equal(m.alignItems, 'start', `${tc.name}: .case-metrics-grid must align-items: start`);
      assert.ok(m.rowGap >= 6, `${tc.name}: .case-metrics-grid rowGap must be >= 6px, got ${m.rowGap}`);
      assert.ok(m.maxFieldDelta <= 4, `${tc.name}: field label/value top delta must be <= 4px, got ${m.maxFieldDelta}`);
      assert.equal(m.sidebarOpen, !tc.isMobile, `${tc.name}: sidebar disclosure open=${!tc.isMobile}`);
      assert.equal(m.overflow, false, `${tc.name}: must have 0 horizontal overflow`);

      await page.locator('md-tabs.case-detail-tabs [data-case-tab="runs"]').click();
      await page.locator('[data-case-section="runs"]:not([hidden])').waitFor({ timeout: 5000 });
      const runsTabOk = await page.evaluate(() => {
        const tR = document.querySelector('md-tabs.case-detail-tabs').getBoundingClientRect();
        const wR = document.querySelector('.case-detail-workspace').getBoundingClientRect();
        return tR.bottom <= wR.top + 2 && document.documentElement.scrollWidth <= window.innerWidth + 1;
      });
      assert.equal(runsTabOk, true, `${tc.name}: runs tab must keep tabs above workspace with 0 overflow`);

      if (tc.caseId === 'CASE-1447-LONG-MD') {
        await page.locator('md-tabs.case-detail-tabs [data-case-tab="overview"]').click();
        const toggleBtn = page.locator('.case-details-toggle').first();
        await toggleBtn.waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'false');
        await toggleBtn.click();
        assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'true');
        await toggleBtn.click();
        assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'false');
      }

      assert.deepEqual(pageErrors, [], `${tc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS case-detail-layout-1447 (${tc.name} ${tc.width}x${tc.height}): tabsAboveWs=true align=start rowGap=${m.rowGap}px topDelta=${m.maxFieldDelta.toFixed(1)}px sidebarOpen=${m.sidebarOpen} overflow=false`);
    }

    // 2. Native Chromium browser 200% zoom verification (Preferences default_zoom_level = log(2)/log(1.2) on 1440x900 window)
    {
      const zoomProfileDir = fs.mkdtempSync(path.join(os.tmpdir(), 'nerv-1447-zoom200-'));
      try {
        fs.mkdirSync(path.join(zoomProfileDir, 'Default'), { recursive: true });
        const zoom200 = Math.log(2) / Math.log(1.2); // Chromium native 200% zoom (~3.801784)
        fs.writeFileSync(path.join(zoomProfileDir, 'Default', 'Preferences'), JSON.stringify({
          partition: {
            default_zoom_level: { '0': zoom200, x: zoom200 },
            per_host_zoom_levels: {
              '0': { '127.0.0.1': { zoom_level: zoom200 }, localhost: { zoom_level: zoom200 } },
              x: { '127.0.0.1': { zoom_level: zoom200 }, localhost: { zoom_level: zoom200 } }
            }
          },
          profile: { default_zoom_level: zoom200 }
        }));
        const ctx = await chromium.launchPersistentContext(zoomProfileDir, {
          channel: 'chromium',
          headless: true,
          viewport: null,
          locale: 'ko-KR',
          args: ['--window-size=1440,900']
        });
        try {
          const page = ctx.pages()[0] || await ctx.newPage();
          const pageErrors = [];
          page.on('pageerror', e => pageErrors.push(e.message));
          await page.route('**/demo-mock.js*', route => route.fulfill({ contentType: 'application/javascript', body: mockSrc + '\n' + SEED_JS }));
          await page.goto(url + '/work/cases/CASE-1447-LONG-MD', { waitUntil: 'domcontentloaded' });
          await loginAs(page, 'admin');
          await page.locator('[data-case-detail="CASE-1447-LONG-MD"]').waitFor({ timeout: 12000 });
          const z = await page.evaluate(() => {
            const tabs = document.querySelector('md-tabs.case-detail-tabs').getBoundingClientRect();
            const ws = document.querySelector('.case-detail-workspace').getBoundingClientRect();
            const main = document.querySelector('.case-detail-main').getBoundingClientRect();
            const grid = document.querySelector('.case-metrics-grid');
            const gcs = getComputedStyle(grid);
            const colCount = gcs.gridTemplateColumns.split(' ').filter(Boolean).length;
            let maxFieldDelta = 0;
            for (const f of grid.querySelectorAll(':scope > .field')) {
              const k = f.children[0], v = f.children[1];
              if (k && v) {
                const d = Math.abs(k.getBoundingClientRect().top - v.getBoundingClientRect().top);
                if (d > maxFieldDelta) maxFieldDelta = d;
              }
            }
            const mdBox = document.querySelector('.case-details-body');
            const mdOverflow = mdBox ? mdBox.scrollWidth > mdBox.clientWidth + 2 : false;
            return {
              outerW: window.outerWidth,
              innerW: window.innerWidth,
              dpr: window.devicePixelRatio,
              matchMax760: window.matchMedia('(max-width: 760px)').matches,
              scrollW: document.documentElement.scrollWidth,
              tabsAboveWs: tabs.bottom <= ws.top + 2,
              tabsFullWidth: tabs.width >= ws.width - 4,
              colCount,
              alignItems: gcs.alignItems,
              rowGap: parseFloat(gcs.rowGap) || 0,
              maxFieldDelta,
              mdOverflow,
              mainRightOk: main.right <= window.innerWidth + 2,
              overflow: document.documentElement.scrollWidth > window.innerWidth + 1
            };
          });
          const zoomRatio = z.outerW / z.innerW;
          assert.ok(zoomRatio >= 1.9 && zoomRatio <= 2.1, `native 200% zoom: outerW/innerW must be ~2.0 (outerW=${z.outerW}, innerW=${z.innerW}, ratio=${zoomRatio.toFixed(2)})`);
          assert.ok(z.dpr >= 2, `native 200% zoom: devicePixelRatio must be >= 2, got ${z.dpr}`);
          assert.equal(z.matchMax760, true, 'native 200% zoom on 1440px window must match (max-width: 760px)');
          assert.equal(z.tabsAboveWs, true, 'native 200% zoom: tabs must remain above workspace');
          assert.equal(z.tabsFullWidth, true, 'native 200% zoom: tabs must remain full width');
          assert.equal(z.alignItems, 'start', 'native 200% zoom: overview grid must stay top-aligned');
          assert.ok(z.rowGap >= 6, `native 200% zoom: rowGap must be >= 6px, got ${z.rowGap}`);
          assert.ok(z.maxFieldDelta <= 4, `native 200% zoom: field label/value top delta must be <= 4px, got ${z.maxFieldDelta}`);
          assert.equal(z.mdOverflow, false, 'native 200% zoom: long Markdown/URL must wrap without inner overflow');
          assert.equal(z.overflow, false, `native 200% zoom: 0 horizontal overflow (scrollW=${z.scrollW}, innerW=${z.innerW})`);
          assert.deepEqual(pageErrors, [], `native 200% zoom pageErrors=${JSON.stringify(pageErrors)}`);
          console.log(`PASS case-detail-layout-1447 (native-browser-200%-zoom outerW=${z.outerW} innerW=${z.innerW} dpr=${z.dpr} ratio=${zoomRatio.toFixed(2)}x): tabsAboveWs=true cols=${z.colCount} align=start rowGap=${z.rowGap}px topDelta=${z.maxFieldDelta.toFixed(1)}px mdOverflow=false overflow=false`);
        } finally {
          await ctx.close();
        }
      } finally {
        fs.rmSync(zoomProfileDir, { recursive: true, force: true });
      }
    }

    // 2b. Autonomous solve separation, setting modification, real solve execution & approval/disabled guards
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.route('**/demo-mock.js*', route => route.fulfill({ contentType: 'application/javascript', body: mockSrc + '\n' + SEED_JS }));
      await page.goto(url + '/work/cases/CASE-1432-EMPTY', { waitUntil: 'domcontentloaded' });
      await loginAs(page, 'admin');
      await page.locator('[data-case-detail="CASE-1432-EMPTY"]').waitFor({ timeout: 12000 });

      const sep = await page.evaluate(() => {
        const header = document.querySelector('.case-detail-header-band');
        const sidebar = document.querySelector('.case-detail-sidebar');
        const cta = document.querySelector('#case-primary-cta-bar');
        const solve = document.querySelector('#case-sidebar-solve-slot .autonomous-solve-box');
        return {
          ctaInHeader: Boolean(header && cta && header.contains(cta)),
          solveInSidebar: Boolean(sidebar && solve && sidebar.contains(solve)),
          disjoint: Boolean(cta && solve && !cta.contains(solve) && !solve.contains(cta)),
          hasRequestProtBtn: Boolean(document.querySelector('#request-protected-paths-btn'))
        };
      });
      assert.equal(sep.ctaInHeader, true, 'autonomous solve: primary CTA must live in header');
      assert.equal(sep.solveInSidebar, true, 'autonomous solve: detailed solve settings must live in sidebar');
      assert.equal(sep.disjoint, true, 'autonomous solve: header CTA and sidebar settings must be separated');
      assert.equal(sep.hasRequestProtBtn, true, 'triage unapproved case must show #request-protected-paths-btn');

      // Modify detailed autonomous solve settings in sidebar & execute via single header primary CTA (#solve-case-btn)
      const sepCheck = await page.evaluate(() => {
        const solveBtns = Array.from(document.querySelectorAll('#solve-case-btn'));
        const headerBtn = solveBtns[0] || null;
        const sideSolveBtns = Array.from(document.querySelectorAll('.case-detail-sidebar #solve-case-btn'));
        const sideDuplicateLabels = Array.from(document.querySelectorAll('.case-detail-sidebar md-filled-button, .case-detail-sidebar md-outlined-button, .case-detail-sidebar button'))
          .filter(el => (el.textContent || '').trim() === '수행 맡기기');
        const sideAdv = document.querySelector('#case-sidebar-solve-slot details.case-solve-adv');
        return {
          totalSolveBtnCount: solveBtns.length,
          headerBtnInHeader: Boolean(headerBtn && headerBtn.closest('.case-detail-header-band #case-primary-cta-bar')),
          headerTriggerAttr: headerBtn ? headerBtn.getAttribute('data-solve-trigger') : null,
          sideSolveBtnCount: sideSolveBtns.length,
          sideDuplicateLabelCount: sideDuplicateLabels.length,
          advInSidebar: Boolean(sideAdv && sideAdv.closest('.case-detail-sidebar')),
          advNotInRunsTab: Boolean(sideAdv && !sideAdv.closest('[data-case-section="runs"]')),
        };
      });
      assert.equal(sepCheck.totalSolveBtnCount, 1, 'must render exactly one #solve-case-btn without duplication');
      assert.equal(sepCheck.headerBtnInHeader, true, 'primary execute CTA #solve-case-btn must live in header');
      assert.equal(sepCheck.headerTriggerAttr, 'header', 'primary execute CTA must be marked data-solve-trigger="header"');
      assert.equal(sepCheck.sideSolveBtnCount, 0, 'sidebar must not duplicate #solve-case-btn when header exposes it');
      assert.equal(sepCheck.sideDuplicateLabelCount, 0, 'sidebar must not duplicate "수행 맡기기" button label');
      assert.equal(sepCheck.advInSidebar, true, 'detailed solve settings must live in common sidebar');
      assert.equal(sepCheck.advNotInRunsTab, true, 'detailed solve settings must not live inside runs tab');

      await page.locator('#case-sidebar-solve-slot details.case-solve-adv > summary').click();
      await page.evaluate(() => {
        const memo = document.querySelector('#solve-memo-input');
        const branch = document.querySelector('#solve-target-branch');
        if (memo) { memo.value = 'Verify 1447 solve payload'; memo.dispatchEvent(new Event('input', { bubbles: true })); }
        if (branch) { branch.value = 'release/v0.10.111'; branch.dispatchEvent(new Event('input', { bubbles: true })); }
      });
      await page.locator('#solve-reset-fresh').click();
      await page.locator('#solve-case-btn').click();
      await page.waitForTimeout(200);
      await page.locator('#request-protected-paths-btn').click();
      await page.waitForTimeout(200);

      const reqs = await page.evaluate(() => window.__1447Requests);
      const solveReq = reqs.find(r => r.path === '/api/cases/CASE-1432-EMPTY/solve');
      const protReq = reqs.find(r => r.path === '/api/cases/CASE-1432-EMPTY/protected-paths/request');
      assert.ok(solveReq, `solve click must POST /api/cases/CASE-1432-EMPTY/solve, got ${JSON.stringify(reqs)}`);
      assert.equal(solveReq.body.prompt, 'Verify 1447 solve payload', 'solve payload must include edited memo');
      assert.equal(solveReq.body.target_branch, 'release/v0.10.111', 'solve payload must include edited target_branch');
      assert.equal(solveReq.body.reset_fresh, true, 'solve payload must include toggled reset_fresh=true');
      assert.ok(protReq, `protected-paths button must POST /protected-paths/request, got ${JSON.stringify(reqs)}`);

      // Check pending protected-path & compact fold on running case
      await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-1447-RUNNING'));
      await page.locator('[data-case-detail="CASE-1447-RUNNING"]').waitFor({ timeout: 10000 });
      const runProt = await page.evaluate(() => ({
        hasPendingBtn: Boolean(document.querySelector('#pending-protected-paths-btn')),
        hasRequestBtn: Boolean(document.querySelector('#request-protected-paths-btn')),
        isCompactFoldClosed: Boolean(document.querySelector('.autonomous-solve-box.is-compact details.case-solve-fold:not([open])'))
      }));
      assert.equal(runProt.hasPendingBtn, true, 'running pending case must show #pending-protected-paths-btn');
      assert.equal(runProt.hasRequestBtn, false, 'running pending case must not show duplicate request button');
      assert.equal(runProt.isCompactFoldClosed, true, 'running case must fold rerun settings inside collapsed details.case-solve-fold');

      // Check approved protected-path pill on LONG-MD case
      await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-1447-LONG-MD'));
      await page.locator('[data-case-detail="CASE-1447-LONG-MD"]').waitFor({ timeout: 10000 });
      const allowProt = await page.evaluate(() => ({
        hasAllowedPill: Boolean(document.querySelector('.case-protected-pill')),
        hasRequestBtn: Boolean(document.querySelector('#request-protected-paths-btn')),
        hasPendingBtn: Boolean(document.querySelector('#pending-protected-paths-btn'))
      }));
      assert.equal(allowProt.hasAllowedPill, true, 'approved case must show .case-protected-pill');
      assert.equal(allowProt.hasRequestBtn, false, 'approved case must hide request button');
      assert.equal(allowProt.hasPendingBtn, false, 'approved case must hide pending button');

      // Check completed case hides protected-path actions & folds rerun
      await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-1447-VERIFIED'));
      await page.locator('[data-case-detail="CASE-1447-VERIFIED"]').waitFor({ timeout: 10000 });
      const verProt = await page.evaluate(() => ({
        hasRequestBtn: Boolean(document.querySelector('#request-protected-paths-btn')),
        hasPendingBtn: Boolean(document.querySelector('#pending-protected-paths-btn')),
        isCompactFoldClosed: Boolean(document.querySelector('.autonomous-solve-box.is-compact details.case-solve-fold:not([open])'))
      }));
      assert.equal(verProt.hasRequestBtn, false, 'verified case must hide protected-path request button');
      assert.equal(verProt.hasPendingBtn, false, 'verified case must hide protected-path pending button');
      assert.equal(verProt.isCompactFoldClosed, true, 'verified case must fold rerun settings inside collapsed details.case-solve-fold');

      assert.deepEqual(pageErrors, [], `autonomous solve pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS case-detail-layout-1447 (autonomous-solve separation/execution/guards): solvePOST=ok protPOST=ok pending/allowed/completed-guards=ok`);
    }

    // 2c. Pure keyboard-only navigation (Tab / ArrowRight / ArrowLeft / Enter — zero programmatic .focus())
    for (const vp of [
      { name: 'desktop-kb', width: 1440, height: 900, isMobile: false },
      { name: 'mobile-kb', width: 390, height: 844, isMobile: true }
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.route('**/demo-mock.js*', route => route.fulfill({ contentType: 'application/javascript', body: mockSrc + '\n' + SEED_JS }));
      await page.goto(url + '/work/cases/CASE-1447-LONG-MD', { waitUntil: 'domcontentloaded' });
      await loginAs(page, 'admin');
      await page.locator('[data-case-detail="CASE-1447-LONG-MD"]').waitFor({ timeout: 12000 });

      const tabUntil = async (predicate, maxSteps = 80) => {
        for (let i = 1; i <= maxSteps; i++) {
          await page.keyboard.press('Tab');
          const matched = await page.evaluate(predicate);
          if (matched) return i;
        }
        return -1;
      };

      const stepsToTabs = await tabUntil(() => {
        const ae = document.activeElement;
        return Boolean(ae && (ae.matches('md-tabs.case-detail-tabs, md-primary-tab') || ae.closest('md-tabs.case-detail-tabs')));
      });
      assert.ok(stepsToTabs > 0, `${vp.name}: must reach full-width tabs via pure Tab key`);

      // Switch tab overview -> runs -> overview via keyboard ArrowRight/Enter & ArrowLeft/Enter
      await page.keyboard.press('ArrowRight');
      await page.keyboard.press('Enter');
      await page.locator('[data-case-section="runs"]:not([hidden])').waitFor({ timeout: 4000 });
      await page.keyboard.press('ArrowLeft');
      await page.keyboard.press('Enter');
      await page.locator('[data-case-section="overview"]:not([hidden])').waitFor({ timeout: 4000 });

      // Continue Tabbing to main content .case-details-toggle and expand via Enter
      const stepsToToggle = await tabUntil(() => Boolean(document.activeElement && document.activeElement.classList.contains('case-details-toggle')));
      assert.ok(stepsToToggle > 0, `${vp.name}: must reach .case-details-toggle in main body via pure Tab key`);
      await page.keyboard.press('Enter');
      assert.equal(await page.locator('.case-details-toggle').first().getAttribute('aria-expanded'), 'true', `${vp.name}: Enter key must expand overview details`);

      // Continue Tabbing into sidebar / mobile disclosure and operate via Enter
      const stepsToSidebar = await tabUntil(() => {
        const ae = document.activeElement;
        return Boolean(ae && ae.closest('.case-detail-sidebar'));
      });
      assert.ok(stepsToSidebar > 0, `${vp.name}: must reach .case-detail-sidebar via pure Tab key`);
      if (vp.isMobile) {
        const onSummary = await page.evaluate(() => Boolean(document.activeElement && document.activeElement.matches('.case-sidebar-disclosure > summary')));
        assert.equal(onSummary, true, 'mobile-kb: first sidebar Tab stop must be .case-sidebar-disclosure > summary');
        await page.keyboard.press('Enter');
        assert.equal(await page.locator('.case-sidebar-disclosure').evaluate(el => el.hasAttribute('open')), true, 'mobile-kb: Enter key must open mobile sidebar disclosure');
      }

      assert.deepEqual(pageErrors, [], `${vp.name} pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS case-detail-layout-1447 (${vp.name} pure-keyboard): tabToTabs=${stepsToTabs} arrowSwitch=runs<->overview tabToToggle=${stepsToToggle} enterExpand=true tabToSidebar=${stepsToSidebar}`);
    }

    // 3. Usability journeys (desktop 1440x900 & mobile 390x844):
    //    Running -> live progress, Blocked -> decision to /inbox, Verified -> evidence in resources,
    //    Autonomous solve controls + mobile disclosure expand, Live refresh scroll/tab/expand/focus preservation
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900, isMobile: false },
      { name: 'mobile', width: 390, height: 844, isMobile: true }
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.route('**/demo-mock.js*', route => route.fulfill({ contentType: 'application/javascript', body: mockSrc + '\n' + SEED_JS }));

      // 3a. Running case: lands on runs tab, shows live progress & autonomous solve settings in sidebar
      await page.goto(url + '/work/cases/CASE-1447-RUNNING', { waitUntil: 'domcontentloaded' });
      await loginAs(page, 'admin');
      await page.locator('[data-case-detail="CASE-1447-RUNNING"]').waitFor({ timeout: 12000 });
      const runCheck = await page.evaluate(() => ({
        runsVisible: !document.querySelector('[data-case-section="runs"]').hasAttribute('hidden'),
        ctaText: (document.querySelector('#case-primary-cta-bar')?.textContent || '').trim(),
        feedText: (document.querySelector('.case-runs-feed-slot')?.textContent || '').trim(),
        updatedAtText: (document.querySelector('.case-runs-feed-slot time.case-live-updated-at')?.textContent || '').trim(),
        updatedAtIso: document.querySelector('.case-runs-feed-slot time.case-live-updated-at')?.getAttribute('datetime') || '',
        hasSolveBox: Boolean(document.querySelector('#case-sidebar-solve-slot .autonomous-solve-box'))
      }));
      assert.equal(runCheck.runsVisible, true, `${vp.name} running case must default to runs tab`);
      assert.ok(runCheck.ctaText.includes('실시간 실행 보기'), `${vp.name} running CTA must be 실시간 실행 보기, got: ${runCheck.ctaText}`);
      assert.ok(runCheck.feedText.includes('Running Playwright responsive verification'), `${vp.name} running case must show latest run progress`);
      assert.ok(runCheck.updatedAtIso.length >= 10 && runCheck.updatedAtText.includes('2026-12-31'), `${vp.name} running case must display latest update timestamp, got text="${runCheck.updatedAtText}" iso="${runCheck.updatedAtIso}"`);
      assert.equal(runCheck.hasSolveBox, true, `${vp.name} admin must see autonomous solve settings in sidebar`);
      if (vp.isMobile) {
        await page.locator('.case-sidebar-disclosure > summary').click();
        assert.equal(await page.locator('.case-sidebar-disclosure').evaluate(el => el.hasAttribute('open')), true, 'mobile sidebar disclosure must expand on click');
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1), false, 'mobile expanded sidebar must not overflow');
      }

      // 3b. Verified case: primary CTA -> 릴리즈로 이동, evidence in resources tab
      await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-1447-VERIFIED'));
      await page.locator('[data-case-detail="CASE-1447-VERIFIED"]').waitFor({ timeout: 10000 });
      const verCta = await page.locator('#case-primary-cta-bar').textContent();
      assert.ok((verCta || '').includes('릴리즈로 이동'), `${vp.name} verified CTA must include 릴리즈로 이동`);
      await page.locator('md-tabs.case-detail-tabs [data-case-tab="resources"]').click();
      await page.locator('[data-case-section="artifacts"]:not([hidden])').waitFor({ timeout: 5000 });
      const evText = await page.locator('[data-case-section="artifacts"]').textContent();
      assert.ok((evText || '').includes('에이전트 제출 결과'), `${vp.name} verified case resources tab must surface submitted verification evidence`);

      // 3c. Blocked case: inline decision visible outside collapsed mobile drawer, live refresh preserves scroll/tab/expand/focus, navigate to /inbox
      await page.evaluate(() => window.NervConsole.go('/work/cases/CASE-1447-LONG-MD'));
      await page.locator('[data-case-detail="CASE-1447-LONG-MD"]').waitFor({ timeout: 10000 });
      await page.locator('#case-inline-decision-slot .case-inline-decision-card').waitFor({ state: 'visible', timeout: 5000 });
      const toggleBtn = page.locator('.case-details-toggle').first();
      await toggleBtn.click();
      assert.equal(await toggleBtn.getAttribute('aria-expanded'), 'true');
      await page.evaluate(() => {
        window.scrollTo(0, 220);
        document.querySelector('.case-details-toggle').focus();
        window.__trigger1447Tick();
      });
      await page.evaluate(() => window.NervConsole.refresh && window.NervConsole.refresh());
      await page.waitForTimeout(350);
      const preserved = await page.evaluate(() => ({
        overviewVisible: !document.querySelector('[data-case-section="overview"]').hasAttribute('hidden'),
        expanded: document.querySelector('.case-details-toggle')?.getAttribute('aria-expanded'),
        scrollY: window.scrollY,
        focusedClass: document.activeElement ? document.activeElement.className : ''
      }));
      assert.equal(preserved.overviewVisible, true, `${vp.name} live refresh must preserve active overview tab`);
      assert.equal(preserved.expanded, 'true', `${vp.name} live refresh must preserve expanded details state`);
      assert.ok(preserved.scrollY >= 150, `${vp.name} live refresh must preserve scroll position, got scrollY=${preserved.scrollY}`);
      assert.ok(preserved.focusedClass.includes('case-details-toggle'), `${vp.name} live refresh must preserve keyboard focus, got ${preserved.focusedClass}`);

      // Navigate from blocked decision card directly to /inbox
      await page.locator('#case-inline-decision-slot .case-inline-link-btn').click();
      await page.waitForURL(u => u.pathname.includes('/inbox'), { timeout: 8000 });

      assert.deepEqual(pageErrors, [], `${vp.name} journeys pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS case-detail-layout-1447 (${vp.name} journeys): running->runs, verified->evidence, blocked->inbox, live-refresh preserved scroll/tab/expand/focus`);
    }

    // 4. Read-only Viewer permission gating (no autonomous solve form, read-only decision notice)
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.route('**/demo-mock.js*', route => route.fulfill({ contentType: 'application/javascript', body: mockSrc + '\n' + SEED_JS }));
      await page.goto(url + '/work/cases/CASE-1447-LONG-MD', { waitUntil: 'domcontentloaded' });
      await loginAs(page, 'viewer');
      await page.locator('[data-case-detail="CASE-1447-LONG-MD"]').waitFor({ timeout: 12000 });
      const viewerCheck = await page.evaluate(() => ({
        hasSolveBox: Boolean(document.querySelector('#case-sidebar-solve-slot .autonomous-solve-box')),
        readonlyNotice: (document.querySelector('#case-inline-decision-slot .case-inline-readonly')?.textContent || '').trim(),
        approveBtnCount: document.querySelectorAll('#case-inline-decision-slot [data-inline-decision-option]').length
      }));
      assert.equal(viewerCheck.hasSolveBox, false, 'viewer must not see autonomous solve controls');
      assert.ok(viewerCheck.readonlyNotice.length > 0, 'viewer must see read-only notice in inline decision card');
      assert.equal(viewerCheck.approveBtnCount, 0, 'viewer must not see decision approval buttons');
      assert.deepEqual(pageErrors, [], `viewer pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS case-detail-layout-1447 (viewer permissions): solveHidden=true readonlyNotice="${viewerCheck.readonlyNotice}"`);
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
