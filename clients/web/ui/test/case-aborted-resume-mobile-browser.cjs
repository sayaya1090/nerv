'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const UI_ROOT = path.resolve(__dirname, '..');
const DEMO_DIR = path.join(UI_ROOT, 'build/demo');
const FALLBACK_DEMO_DIR = path.join(UI_ROOT, 'demo/dist');
const BUILD_DIR = path.join(UI_ROOT, 'build/console');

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
      resolve({ server, url: `http://127.0.0.1:${server.address().port}` });
    });
  });
}

const SEED_JS = `;(function seed1567AbortedResume() {
  window.__1567SolveReqs = [];
  const CASES = [
    {
      case_id: 'CASE-1567-ABORTED',
      zone: 'secure',
      workspace_id: 'orders-service',
      goal: 'Aborted case needing manual resume on mobile',
      details: 'Interrupted run detail for mobile resume verification.',
      state: 'closed',
      aborted: true,
      assigned_seat: 'ui-ux',
      assigned_session: 'sess-1567',
      active_runs: [],
      recent_outputs: [],
      decisions: [],
      steps: [{ step_id: 's1', title: 'Fix mobile resume CTA', status: 'in_progress' }],
      appetite: { max_minutes: 60, spent_minutes: 15, max_cost_usd: 5, spent_cost_usd: 0.4 },
    },
    {
      case_id: 'CASE-1567-RUNNING',
      zone: 'secure',
      workspace_id: 'orders-service',
      goal: 'Running case CTA check',
      state: 'cell_running',
      aborted: false,
      assigned_seat: 'ui-ux',
      assigned_session: 'sess-1567',
      active_runs: [{ run_id: 'run-1567', seat_id: 'ui-ux', status: 'running', started_at: '2027-01-01T10:00:00Z', updated_at: '2027-01-01T10:01:00Z', summary: 'Working' }],
      recent_outputs: [],
      decisions: [],
      steps: [{ step_id: 's1', title: 'Execute build', status: 'in_progress' }],
    },
    {
      case_id: 'CASE-1567-BLOCKED',
      zone: 'secure',
      workspace_id: 'orders-service',
      goal: 'Blocked on decision CTA check',
      state: 'blocked_on_decision',
      aborted: false,
      assigned_seat: 'ui-ux',
      assigned_session: 'sess-1567',
      active_runs: [],
      recent_outputs: [],
      decisions: [{ decision_id: 'dec-1567', resolved: false, headline: 'Approve layout change?', options: [{ id: 'approve', label: 'Approve' }] }],
      steps: [],
    },
    {
      case_id: 'CASE-1567-VERIFIED',
      zone: 'secure',
      workspace_id: 'orders-service',
      goal: 'Verified case CTA check',
      state: 'verified',
      aborted: false,
      assigned_seat: 'ui-ux',
      assigned_session: 'sess-1567',
      active_runs: [],
      recent_outputs: [],
      decisions: [],
      steps: [{ step_id: 's1', title: 'Verified', status: 'done' }],
    },
  ];
  const origFetch = window.fetch;
  window.fetch = async (input, init) => {
    const rawUrl = typeof input === 'string' ? input : (input && input.url) || '';
    const u = new URL(rawUrl, location.href);
    const cleanPath = u.pathname.replace(/^\\/nerv-demo(?=\\/|$)/, '') || '/';
    const method = ((init && init.method) || (typeof input !== 'string' && input && input.method) || 'GET').toUpperCase();
    if (method === 'GET' && (cleanPath === '/api/cases' || cleanPath.startsWith('/api/cases/'))) {
      const res = await origFetch(input, init);
      const data = await res.json();
      const existing = Array.isArray(data.cases) ? data.cases : [];
      const ids = new Set(CASES.map(c => c.case_id));
      data.cases = CASES.concat(existing.filter(c => !ids.has(c.case_id)));
      data.seats = Array.isArray(data.seats) && data.seats.length ? data.seats : [{ seat_id: 'ui-ux', display_name: 'UI/UX', zone: 'secure', delegate: 'agy' }];
      return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (method === 'POST' && /^\\/api\\/cases\\/CASE-1567-[^/]+\\/solve$/.test(cleanPath)) {
      let body = {};
      try { body = init && init.body ? JSON.parse(String(init.body)) : {}; } catch (_) {}
      window.__1567SolveReqs.push({ path: cleanPath, body });
      return new Response(JSON.stringify({ ok: true, async: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return origFetch(input, init);
  };
})();`;

const VIEWPORTS = [
  { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko', isMobile: false },
  { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en', isMobile: false },
  { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko', isMobile: true },
  { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en', isMobile: true },
];

async function runViewport(browser, url, basePath, mockSrc, vp) {
  const ctx = await browser.newContext({
    viewport: { width: vp.width, height: vp.height },
    locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US',
    colorScheme: vp.theme,
  });
  const page = await ctx.newPage();
  const pageErrors = [];
  page.on('pageerror', err => pageErrors.push(err.message || String(err)));

  await page.addInitScript(({ theme, lang }) => {
    try {
      localStorage.setItem('nerv.theme', theme);
      localStorage.setItem('nerv.lang', lang);
    } catch (_) {}
  }, { theme: vp.theme, lang: vp.lang });

  await page.route('**/demo-mock.js*', route => route.fulfill({
    contentType: 'application/javascript',
    body: mockSrc + '\n' + SEED_JS,
  }));

  await page.goto(`${url}${basePath}/work/cases/CASE-1567-ABORTED`, { waitUntil: 'domcontentloaded' });
  const demoBtn = page.getByText(/관리자로 체험|Try as Manager|Try as Admin/i).first();
  if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
    await demoBtn.click();
  }
  await page.locator('#workspace').waitFor({ state: 'visible', timeout: 10000 });
  await page.evaluate(() => window.NervConsole?.go('/work/cases/CASE-1567-ABORTED'));
  await page.locator('[data-case-detail="CASE-1567-ABORTED"]').waitFor({ state: 'visible', timeout: 12000 });
  await page.evaluate(theme => document.documentElement.setAttribute('color-theme', theme), vp.theme);
  await page.waitForTimeout(250);

  const expectedResume = vp.lang === 'ko' ? '다시 수행' : 'Re-run';
  const expectedOpts = vp.lang === 'ko' ? '고급 실행 옵션' : 'Advanced run options';

  // 1. Aborted state: single visible resume button across the entire page without opening collapsed mobile drawer
  const abortedCheck = await page.evaluate((resumeLabel) => {
    const disc = document.querySelector('.case-sidebar-disclosure');
    const solveBtns = Array.from(document.querySelectorAll('#solve-case-btn'));
    const allTriggerBtns = Array.from(document.querySelectorAll('[data-solve-trigger]'));
    const headerBtn = solveBtns[0] || null;
    const headerRect = headerBtn ? headerBtn.getBoundingClientRect() : null;
    const sideSolveCount = document.querySelectorAll('.case-detail-sidebar #solve-case-btn').length;
    const stickyBar = document.querySelector('#case-mobile-sticky-bar');
    const stickyDisplay = stickyBar ? getComputedStyle(stickyBar).display : 'none';
    const stickyResumeCount = stickyBar ? stickyBar.querySelectorAll('[data-solve-trigger], [data-solve-resume]').length : 0;
    const stickyOpts = stickyBar ? stickyBar.querySelector('[data-mobile-sticky-options="true"]') : null;
    const isVisible = (el) => {
      if (!el) return false;
      const st = getComputedStyle(el);
      if (st.display === 'none' || st.visibility === 'hidden' || Number(st.opacity) === 0) return false;
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    };
    const visibleResumeBtns = Array.from(document.querySelectorAll('button, md-filled-button, md-outlined-button, md-filled-tonal-button, md-text-button'))
      .filter(el => isVisible(el) && (el.textContent || '').trim().includes(resumeLabel));
    return {
      disclosureOpen: Boolean(disc && disc.hasAttribute('open')),
      totalSolveIdCount: solveBtns.length,
      totalTriggerCount: allTriggerBtns.length,
      visibleResumeBtnCount: visibleResumeBtns.length,
      sideSolveCount,
      stickyResumeCount,
      headerText: headerBtn ? (headerBtn.textContent || '').trim() : '',
      headerResumeAttr: headerBtn ? headerBtn.getAttribute('data-solve-resume') : null,
      headerClickable: Boolean(headerRect && headerRect.width > 40 && headerRect.height >= 32),
      stickyDisplay,
      stickyOptsText: stickyOpts ? (stickyOpts.textContent || '').trim() : '',
      overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
    };
  }, expectedResume);

  assert.equal(abortedCheck.totalSolveIdCount, 1, `${vp.name}: must render exactly 1 #solve-case-btn`);
  assert.equal(abortedCheck.totalTriggerCount, 1, `${vp.name}: must render exactly 1 [data-solve-trigger] across entire DOM`);
  assert.equal(abortedCheck.visibleResumeBtnCount, 1, `${vp.name}: entire page must expose exactly 1 visible resume button, got ${abortedCheck.visibleResumeBtnCount}`);
  assert.equal(abortedCheck.sideSolveCount, 0, `${vp.name}: sidebar must not duplicate #solve-case-btn`);
  assert.equal(abortedCheck.stickyResumeCount, 0, `${vp.name}: mobile sticky bar must not duplicate resume button`);
  assert.ok(abortedCheck.headerText.includes(expectedResume), `${vp.name}: header CTA must show "${expectedResume}", got "${abortedCheck.headerText}"`);
  assert.equal(abortedCheck.headerResumeAttr, 'true', `${vp.name}: header CTA must set data-solve-resume="true"`);
  assert.equal(abortedCheck.headerClickable, true, `${vp.name}: header resume button must be visibly clickable`);
  assert.equal(abortedCheck.overflow, 0, `${vp.name}: aborted case must have 0px horizontal overflow`);

  if (vp.isMobile) {
    assert.equal(abortedCheck.disclosureOpen, false, `${vp.name}: mobile sidebar disclosure starts collapsed`);
    assert.notEqual(abortedCheck.stickyDisplay, 'none', `${vp.name}: mobile sticky bar must be visible`);
    assert.ok(abortedCheck.stickyOptsText.includes(expectedOpts), `${vp.name}: mobile sticky bar must show "${expectedOpts}", got "${abortedCheck.stickyOptsText}"`);

    // Clicking options button in mobile sticky bar expands sidebar disclosure and advanced options
    await page.locator('#case-mobile-sticky-bar [data-mobile-sticky-options="true"]').click();
    await page.waitForTimeout(150);
    const expanded = await page.evaluate((resumeLabel) => {
      const isVisible = (el) => {
        if (!el) return false;
        const st = getComputedStyle(el);
        if (st.display === 'none' || st.visibility === 'hidden' || Number(st.opacity) === 0) return false;
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0;
      };
      const visibleResumeBtns = Array.from(document.querySelectorAll('button, md-filled-button, md-outlined-button, md-filled-tonal-button, md-text-button'))
        .filter(el => isVisible(el) && (el.textContent || '').trim().includes(resumeLabel));
      return {
        discOpen: Boolean(document.querySelector('.case-sidebar-disclosure')?.hasAttribute('open')),
        advOpen: Boolean(document.querySelector('#case-sidebar-solve-slot details.case-solve-adv')?.hasAttribute('open')),
        visibleResumeAfterExpand: visibleResumeBtns.length,
      };
    }, expectedResume);
    assert.equal(expanded.discOpen, true, `${vp.name}: options button must expand sidebar disclosure`);
    assert.equal(expanded.advOpen, true, `${vp.name}: options button must expand advanced options`);
    assert.equal(expanded.visibleResumeAfterExpand, 1, `${vp.name}: expanding sidebar must still keep exactly 1 visible resume button`);
  }

  // Edit memo and trigger resume via the single #solve-case-btn -> exactly 1 POST /solve
  await page.evaluate(() => {
    const memo = document.querySelector('#solve-memo-input');
    if (memo) {
      memo.value = 'Resume aborted case 1567';
      memo.dispatchEvent(new Event('input', { bubbles: true }));
    }
  });
  await page.locator('#solve-case-btn').scrollIntoViewIfNeeded();
  await page.locator('#solve-case-btn').click();
  await page.waitForFunction(() => window.__1567SolveReqs.length >= 1, null, { timeout: 5000 });
  await page.waitForTimeout(200);
  const reqs = await page.evaluate(() => window.__1567SolveReqs);
  assert.equal(reqs.length, 1, `${vp.name}: single click must issue exactly 1 solve POST, got ${reqs.length}`);
  assert.equal(reqs[0].path, '/api/cases/CASE-1567-ABORTED/solve');
  assert.equal(reqs[0].body.prompt, 'Resume aborted case 1567');

  // 2. Running state: shows live runs CTA, no #solve-case-btn in header
  await page.evaluate(() => window.NervConsole?.go('/work/cases/CASE-1567-RUNNING'));
  await page.locator('[data-case-detail="CASE-1567-RUNNING"]').waitFor({ state: 'visible', timeout: 10000 });
  const runCta = await page.locator('#case-primary-cta-bar').textContent();
  assert.ok((runCta || '').includes(vp.lang === 'ko' ? '실시간 실행 보기' : 'View live run'), `${vp.name}: running CTA mismatch: ${runCta}`);
  const runOverflow = await page.evaluate(() => Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)));

  // 3. Blocked on decision state: shows inline decision CTA, mobile sticky hidden
  await page.evaluate(() => window.NervConsole?.go('/work/cases/CASE-1567-BLOCKED'));
  await page.locator('[data-case-detail="CASE-1567-BLOCKED"]').waitFor({ state: 'visible', timeout: 10000 });
  const blockCta = await page.locator('#case-primary-cta-bar').textContent();
  assert.ok((blockCta || '').includes(vp.lang === 'ko' ? '인라인 결정' : 'Decide inline'), `${vp.name}: blocked CTA mismatch: ${blockCta}`);
  const stickyHiddenOnBlocked = await page.locator('#case-mobile-sticky-bar').evaluate(el => el.hasAttribute('hidden'));
  assert.equal(stickyHiddenOnBlocked, true, `${vp.name}: mobile sticky bar must hide when decision is open`);
  const blockOverflow = await page.evaluate(() => Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)));

  // 4. Verified state: shows releases CTA
  await page.evaluate(() => window.NervConsole?.go('/work/cases/CASE-1567-VERIFIED'));
  await page.locator('[data-case-detail="CASE-1567-VERIFIED"]').waitFor({ state: 'visible', timeout: 10000 });
  const verCta = await page.locator('#case-primary-cta-bar').textContent();
  assert.ok((verCta || '').includes(vp.lang === 'ko' ? '릴리즈로 이동' : 'Go to Releases'), `${vp.name}: verified CTA mismatch: ${verCta}`);
  const verOverflow = await page.evaluate(() => Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)));

  const maxOverflow = Math.max(abortedCheck.overflow, runOverflow, blockOverflow, verOverflow);
  assert.equal(maxOverflow, 0, `${vp.name}: horizontal overflow must be 0px, got ${maxOverflow}`);
  assert.equal(pageErrors.length, 0, `${vp.name} pageErrors: ${pageErrors.join('; ')}`);

  console.log(`SCENARIOS (${vp.name}): ` + JSON.stringify({
    aborted_resume_cta: `PASS(visible_resume=${abortedCheck.visibleResumeBtnCount},trigger_count=${abortedCheck.totalTriggerCount},id_count=1,side_dup=0,sticky_dup=${abortedCheck.stickyResumeCount},post_count=${reqs.length},label=${expectedResume})`,
    mobile_sticky: vp.isMobile ? 'PASS(options_only_no_dup_resume)' : 'PASS(hidden_on_desktop)',
    running_cta: 'PASS',
    blocked_cta: 'PASS(sticky_hidden=true)',
    verified_cta: 'PASS',
    overflow_px: maxOverflow,
    page_errors: 0,
  }));
  await ctx.close();
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  try {
    const mockPath = path.join(rootDir, 'demo-mock.js');
    const mockSrc = fs.existsSync(mockPath) ? fs.readFileSync(mockPath, 'utf8') : '';
    for (const vp of VIEWPORTS) {
      await runViewport(browser, url, basePath, mockSrc, vp);
      console.log(`PASS case-aborted-resume-mobile (${vp.name})`);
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
