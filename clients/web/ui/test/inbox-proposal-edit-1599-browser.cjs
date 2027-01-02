'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const DEMO_DIR = path.resolve(__dirname, '../demo/dist');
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
      const cleanUrl = (req.url || '/').split('?')[0];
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

const SEED_JS = `
(() => {
  const origFetch = window.fetch.bind(window);
  window.__resolvePosts = [];
  window.__defaultsCalls = [];
  window.__conflictOnce = true;

  const inboxPayload = {
    zone: 'secure',
    workspace_id: 'nerv',
    snapshot_token: 'snap-1599-v1',
    available_seats: ['UI/UX', '코어 시스템', 'Release QA'],
    active_releases: [
      { release_id: 'REL-2027.01.02-v0.10.114', version: 'v0.10.114', title: '114 릴리즈' }
    ],
    workspace_projects: [
      { project_id: 'proj-console', name: 'NERV Console' }
    ],
    items: [
      {
        decision_id: 'dec_defect_create_1',
        case_id: 'CASE-NERV-1587',
        zone: 'secure',
        kind: 'agent_clarify',
        risk_tier: 'medium',
        headline: '신규 수정 케이스 생성 · CASE-NERV-1587 → CASE-FIX-CSS · console.css',
        blocking_impact: '원 작업 차단 false',
        tried_and_evidence: ['console.css 455,262B > 450,000B'],
        defect: {
          key: 'console.css',
          class: 'existing',
          workspace: 'nerv',
          target: 'CASE-FIX-CSS',
          create: true,
          paths: 'clients/web/ui/shell-ui/assemble-assets.mjs',
          criteria: 'console.css <= 400KB',
          checks: 'node --test test/cost-case-pagination.test.cjs',
          snapshot: 'snap-create-1'
        },
        options: [
          { option_id: 'approve_defect', label: '신규 수정 케이스 생성', expected_outcome: 'CASE-FIX-CSS' },
          { option_id: 'reject_defect', label: '범위 추가 반려', expected_outcome: '기존 범위 유지' }
        ],
        approve_options: ['approve_defect'],
        recommendation: 'approve_defect',
        system_actions: ['defer']
      },
      {
        decision_id: 'dec_defect_amend_1',
        case_id: 'CASE-NERV-1599',
        zone: 'secure',
        kind: 'agent_clarify',
        risk_tier: 'medium',
        headline: '현재 케이스 범위 확장 · CASE-NERV-1599 → CASE-NERV-1599 · inbox-edit',
        blocking_impact: '원 작업 차단 false',
        tried_and_evidence: ['기존 케이스 범위 추가 제안'],
        defect: {
          key: 'inbox-edit',
          class: 'existing',
          workspace: 'nerv',
          target: 'CASE-NERV-1599',
          create: false,
          paths: 'clients/web/ui/inbox-ui',
          criteria: '편집 후 수락 지원',
          checks: 'node test/inbox-proposal-edit-1599-browser.cjs',
          snapshot: 'snap-amend-v1'
        },
        options: [
          { option_id: 'approve_defect', label: '현재 케이스 범위 확장', expected_outcome: 'CASE-NERV-1599' },
          { option_id: 'reject_defect', label: '범위 추가 반려', expected_outcome: '기존 범위 유지' }
        ],
        approve_options: ['approve_defect'],
        recommendation: 'approve_defect',
        system_actions: ['defer']
      }
    ],
    proposal_drafts: {
      dec_defect_create_1: {
        proposal_mode: 'defect_create',
        goal: '결함 수정 · console.css',
        details: '공통 CSS 분리',
        paths: 'clients/web/ui/shell-ui/assemble-assets.mjs',
        criteria: 'console.css <= 400KB',
        checks: 'node --test test/cost-case-pagination.test.cjs',
        assigned_seat: '',
        suggested_seat: 'UI/UX',
        max_minutes: 60,
        workspace_id: 'nerv',
        project_id: '',
        target_branch: '',
        target_release_id: '',
        auto_merge_on_verify: false,
        target_case_id: 'CASE-FIX-CSS',
        expected_snapshot: 'snap-create-1',
        can_edit_release: true,
        can_edit_auto_merge: true
      },
      dec_defect_amend_1: {
        proposal_mode: 'defect_amend',
        goal: '수신함 편집 후 수락',
        details: '기존 케이스 상세',
        paths: 'clients/web/ui/inbox-ui',
        criteria: '편집 후 수락 지원',
        checks: 'node test/inbox-proposal-edit-1599-browser.cjs',
        assigned_seat: 'UI/UX',
        suggested_seat: 'UI/UX',
        max_minutes: 90,
        workspace_id: 'nerv',
        project_id: 'proj-console',
        target_branch: 'release/v0.10.114',
        target_release_id: 'REL-2027.01.02-v0.10.114',
        auto_merge_on_verify: true,
        target_case_id: 'CASE-NERV-1599',
        expected_snapshot: 'snap-amend-v1',
        can_edit_release: true,
        can_edit_auto_merge: true,
        current_case: {
          case_id: 'CASE-NERV-1599',
          goal: '수신함 편집 후 수락',
          assigned_seat: 'UI/UX',
          max_minutes: 90,
          workspace_id: 'nerv',
          project_id: 'proj-console',
          target_branch: 'release/v0.10.114',
          target_release_id: 'REL-2027.01.02-v0.10.114',
          auto_merge_on_verify: true,
          snapshot: 'snap-amend-v1'
        }
      }
    }
  };

  window.fetch = async (input, init) => {
    const urlStr = typeof input === 'string' ? input : (input && input.url ? input.url : '');
    const u = new URL(urlStr, window.location.origin);
    const method = ((init && init.method) || 'GET').toUpperCase();
    if (method === 'GET' && u.pathname.endsWith('/api/inbox')) {
      return new Response(JSON.stringify(inboxPayload), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (method === 'GET' && u.pathname.endsWith('/api/inbox/proposal-defaults')) {
      window.__defaultsCalls.push(u.search);
      return new Response(JSON.stringify({
        workspace_id: u.searchParams.get('workspace_id') || 'nerv',
        project_id: 'proj-console',
        suggested_seat: 'UI/UX',
        target_branch: 'release/v0.10.114',
        target_release_id: 'REL-2027.01.02-v0.10.114',
        auto_merge_on_verify: true
      }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (method === 'POST' && u.pathname.endsWith('/api/decisions/resolve')) {
      const body = JSON.parse(String(init.body || '{}'));
      window.__resolvePosts.push(body);
      if (body.decision_id === 'dec_defect_amend_1' && window.__conflictOnce && !(body.proposal_override && body.proposal_override.confirm_diff)) {
        window.__conflictOnce = false;
        return new Response(JSON.stringify({
          code: 'proposal_target_changed',
          error: '편집 중 대상 케이스가 변경되었습니다.',
          diffs: [{ field: 'assigned_seat', before: 'UI/UX', current: '코어 시스템' }],
          current_snapshot: 'snap-amend-v2',
          current_case: {
            ...inboxPayload.proposal_drafts.dec_defect_amend_1.current_case,
            assigned_seat: '코어 시스템',
            snapshot: 'snap-amend-v2'
          }
        }), { status: 409, headers: { 'Content-Type': 'application/json' } });
      }
      return new Response(JSON.stringify({ ok: true, target_case_id: body.proposal_override?.target_case_id || body.case_id }), { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    return origFetch(input, init);
  };
})();
`;

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const mockSrc = fs.readFileSync(path.join(rootDir, 'demo-mock.js'), 'utf8');
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });

  try {
    for (const vp of [
      { name: 'desktop-ko-dark', width: 1440, height: 900, lang: 'ko', theme: 'dark' },
      { name: 'mobile-en-light', width: 390, height: 844, lang: 'en', theme: 'light' },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', (e) => pageErrors.push(e.message));
      await page.route('**/demo-mock.js*', (route) => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + '\n;' + SEED_JS,
      }));

      await page.goto(url + '/inbox', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('.case-proposal-edit-details[data-proposal-mode="defect_create"]').waitFor({ timeout: 12000 });
      await page.evaluate(({ lang, theme }) => {
        if (window.NervConsole?.setLang) window.NervConsole.setLang(lang);
        if (window.NervConsole?.setTheme) window.NervConsole.setTheme(theme);
      }, vp);
      await page.waitForTimeout(150);

      // 1. Defect create: Edit before accepting -> Fill defaults -> preserve user edit & cancel without POST
      const createCard = page.locator('.case-proposal-edit-details[data-proposal-mode="defect_create"]');
      await page.locator('.inbox-edit-before-accept-btn').first().click();
      assert.equal(await createCard.evaluate((el) => el.open), true, `${vp.name}: edit-before-accept must open details`);
      await createCard.locator('.case-propose-edit-goal').evaluate((el) => {
        el.value = '운영자 보충 목표';
        el.dispatchEvent(new Event('input', { bubbles: true }));
      });
      await createCard.locator('.case-propose-fill-defaults-btn').click();
      await page.waitForFunction(() => {
        const s = document.querySelector('.case-proposal-edit-details[data-proposal-mode="defect_create"] .proposal-autofill-status');
        return Boolean(s && s.textContent && s.textContent.trim().length > 0);
      });
      const afterFill = await createCard.evaluate((el) => ({
        goal: el.querySelector('.case-propose-edit-goal')?.value,
        branch: el.querySelector('.case-propose-edit-branch')?.value,
      }));
      assert.equal(afterFill.goal, '운영자 보충 목표', `${vp.name}: autofill must preserve operator goal`);
      assert.equal(afterFill.branch, 'release/v0.10.114', `${vp.name}: autofill must fill unspecified branch`);
      assert.equal(await page.evaluate(() => window.__resolvePosts.length), 0, `${vp.name}: editing must not submit`);

      // Cancel restores original & closes without POST
      await createCard.locator('.case-propose-edit-cancel').click();
      assert.equal(await createCard.evaluate((el) => el.open), false, `${vp.name}: cancel must close editor`);
      assert.equal(await page.evaluate(() => window.__resolvePosts.length), 0, `${vp.name}: cancel must not submit`);

      // 2. Defect amend: before/after visible, edit criteria, 409 diff -> confirm_diff re-approve
      const amendCard = page.locator('.case-proposal-edit-details[data-proposal-mode="defect_amend"]');
      await amendCard.locator('summary').click();
      assert.equal(await amendCard.locator('.proposal-before-after').isVisible(), true, `${vp.name}: before/after must be visible for defect_amend`);
      await amendCard.locator('.case-propose-edit-criteria').evaluate((el) => {
        el.value = '보강된 완료 기준';
        el.dispatchEvent(new Event('input', { bubbles: true }));
      });
      await amendCard.locator('.case-propose-edit-apply').click();
      await amendCard.locator('.proposal-conflict-box:not([hidden])').waitFor({ timeout: 5000 });
      const conflictText = await amendCard.locator('.proposal-conflict-box').innerText();
      assert.match(conflictText, /assigned_seat/, `${vp.name}: 409 conflict diff must show changed field`);
      assert.equal(await amendCard.locator('.case-propose-edit-criteria').evaluate((el) => el.value), '보강된 완료 기준', `${vp.name}: 409 must preserve operator edits`);

      await amendCard.locator('.case-propose-confirm-diff-btn').click();
      await page.waitForFunction(() => window.__resolvePosts.length >= 2);
      const posts = await page.evaluate(() => window.__resolvePosts);
      assert.equal(posts[0].proposal_override.expected_snapshot, 'snap-amend-v1');
      assert.equal(posts[1].proposal_override.expected_snapshot, 'snap-amend-v2');
      assert.equal(posts[1].proposal_override.confirm_diff, true);
      assert.equal(posts[1].proposal_override.criteria, '보강된 완료 기준');

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(overflow, false, `${vp.name}: must not overflow horizontally`);
      assert.deepEqual(pageErrors, [], `${vp.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
    }

    console.log(JSON.stringify({ status: 'PASS', scenarios: ['defect_create_autofill_cancel', 'defect_amend_before_after_409_confirm_diff', 'desktop_ko_dark', 'mobile_en_light'] }));
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
