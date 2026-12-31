'use strict';
const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const DEMO_DIR = path.resolve(__dirname, '../demo/dist');
const BUILD_DIR = path.resolve(__dirname, '../build/console');
const RAW_SEAT_ID = 'seat-kip3liy5pcwvjxomukngkt526k';
const DISPLAY_NAME = '조직분석 컴패니언';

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

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');

  try {
    for (const vp of [
      { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
      { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' },
    ]) {
      const ctx = await browser.newContext({
        viewport: { width: vp.width, height: vp.height },
        locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.addInitScript(({ theme, lang }) => {
        try {
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.lang', lang);
        } catch (_) {}
      }, { theme: vp.theme, lang: vp.lang });

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function seed1458SeatDisplayNames() {
          const RAW = ${JSON.stringify(RAW_SEAT_ID)};
          const NAME = ${JSON.stringify(DISPLAY_NAME)};
          const origFetch = window.fetch;
          window.fetch = async (input, init) => {
            const res = await origFetch(input, init);
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (!res.ok) return res;
            if (u.pathname === '/api/inbox') {
              const body = await res.json();
              body.seat_names = Object.assign({}, body.seat_names || {}, { [RAW]: NAME });
              body.available_seats = Array.from(new Set([RAW, ...(body.available_seats || [])]));
              body.seat_sessions = Object.assign({}, body.seat_sessions || {}, { [RAW]: ['default'] });
              const propId = 'dec-prop-1458';
              const caseId = 'CASE-1458-TEST';
              body.items = [
                {
                  decision_id: propId,
                  case_id: caseId,
                  kind: 'case_propose',
                  state: 'pending',
                  headline: 'Seat display name check',
                  summary: 'Seat display name check',
                  options: [{ option_id: 'approve', label: '승인' }],
                  created_at: '2026-12-31T01:00:00Z'
                },
                ...(body.items || [])
              ];
              body.case_seats = Object.assign({}, body.case_seats || {}, { [caseId]: RAW });
              body.proposal_drafts = Object.assign({}, body.proposal_drafts || {}, {
                [propId]: { goal: 'Check seat display name', assigned_seat: RAW, max_minutes: 30 }
              });
              body.inquiries = Object.assign({}, body.inquiries || {}, {
                [propId]: [{
                  source: 'delegate_consult',
                  target_seat: RAW,
                  session_id: 'default',
                  delegate: 'agy',
                  question: '영향 범위 확인',
                  answer: '표시 이름으로 렌더링 확인'
                }]
              });
              body.org_proposals = [
                {
                  proposal_id: 'ORG-PROP-1458',
                  title: '조직 역할 조정 제안',
                  state: 'pending',
                  version: 1,
                  action_kind: 'update_role',
                  proposed_config: {
                    seat_id: RAW,
                    updated_existing_roles: [{ seat_id: RAW, before: '기존 R&R', after: '확장 R&R' }]
                  }
                },
                ...(body.org_proposals || [])
              ];
              return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (u.pathname === '/api/cases' || u.pathname.startsWith('/api/cases/')) {
              const body = await res.json();
              body.seat_names = Object.assign({}, body.seat_names || {}, { [RAW]: NAME });
              body.seats = body.seats || {};
              if (Array.isArray(body.seats)) {
                body.seats.push({ seat_id: RAW, display_name: NAME, delegate: 'agy', status: 'idle' });
              } else {
                body.seats[RAW] = { seat_id: RAW, display_name: NAME, delegate: 'agy', status: 'idle' };
              }
              body.cases = [
                {
                  case_id: 'CASE-1458-DETAIL',
                  goal: 'Seat display name detail verification',
                  state: 'investigating',
                  assigned_seat: RAW,
                  created_at: '2026-12-31T01:00:00Z',
                  seat_recommendation: {
                    path: 'recommended',
                    required: 'code',
                    selected: RAW,
                    reason: 'role_match',
                    candidates: [{ seat_id: RAW, eligible: true, reason: 'role_match' }]
                  },
                  dispatch_history: [{
                    at: '2026-12-31T02:00:00Z',
                    source: 'auto',
                    seat_id: RAW,
                    phase: 'started',
                    request_id: 'req-1458'
                  }]
                },
                ...(body.cases || [])
              ];
              return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (u.pathname === '/api/releases') {
              const body = await res.json();
              body.seat_names = Object.assign({}, body.seat_names || {}, { [RAW]: NAME });
              body.release_planners = Object.assign({}, body.release_planners || {}, { nerv: RAW });
              if (Array.isArray(body.projects) && body.projects.length > 0) {
                body.projects[0].default_planner_seat = RAW;
              }
              return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return res;
          };
        })();`
      }));

      // 1. /inbox: proposal editor dropdown, summary companion label, org proposal role delta
      await page.goto(url + '/inbox', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.locator('[data-demo-role="admin"], .demo-role-card').first();
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      } else {
        const koBtn = page.getByText('관리자로 체험', { exact: true });
        if (await koBtn.isVisible({ timeout: 2000 }).catch(() => false)) await koBtn.click();
      }
      await page.locator('[data-org-proposal-id="ORG-PROP-1458"]').waitFor({ timeout: 10000 });

      const inboxChecks = await page.evaluate(({ RAW }) => {
        const opt = document.querySelector(`.case-propose-edit-seat md-select-option[value="${RAW}"]`);
        const orgStrongEl = document.querySelector('[data-org-proposal-id="ORG-PROP-1458"] .org-role-delta strong');
        const summaryStrong = document.querySelector('[data-decision-id="dec-prop-1458"] .inbox-summary-agent-val strong')?.textContent?.trim() || '';
        const visibleText = (document.querySelector('#nerv-view')?.innerText || '');
        const rawIdx = visibleText.indexOf(RAW);
        const rawSnippet = rawIdx >= 0 ? visibleText.slice(Math.max(0, rawIdx - 60), rawIdx + RAW.length + 60) : '';
        return {
          proposalSeat: opt ? (opt.querySelector('[slot="headline"]')?.textContent || '').trim() : null,
          proposalSeatTitle: opt ? (opt.getAttribute('title') || '') : '',
          summaryStrong,
          orgStrong: orgStrongEl ? (orgStrongEl.textContent || '').trim() : '',
          orgStrongTitle: orgStrongEl ? (orgStrongEl.getAttribute('title') || '') : '',
          hasRawInVisibleText: rawIdx >= 0,
          rawSnippet,
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      }, { RAW: RAW_SEAT_ID });

      assert.equal(inboxChecks.proposalSeat, DISPLAY_NAME, `${vp.name} /inbox proposal seat dropdown must show display name`);
      assert.equal(inboxChecks.proposalSeatTitle, RAW_SEAT_ID, `${vp.name} /inbox proposal seat dropdown must preserve raw seat_id in title tooltip`);
      assert.equal(inboxChecks.summaryStrong, DISPLAY_NAME, `${vp.name} /inbox decision summary companion must show display name`);
      assert.equal(inboxChecks.orgStrong, DISPLAY_NAME, `${vp.name} /inbox org proposal role delta must show display name`);
      assert.equal(inboxChecks.orgStrongTitle, RAW_SEAT_ID, `${vp.name} /inbox org proposal role delta must preserve raw seat_id in title tooltip`);
      assert.equal(inboxChecks.hasRawInVisibleText, false, `${vp.name} /inbox visible text must not expose raw seat_id: ${JSON.stringify(inboxChecks.rawSnippet)}`);
      assert.equal(inboxChecks.overflow, false, `${vp.name} /inbox must not overflow`);

      // 1b. InboxDecisionActions fixture verification (directive dropdown, inquiry dropdown, inquiry thread)
      const actionsChecks = await page.evaluate(({ RAW, NAME }) => {
        const hook = window.__nervInboxRenderDecisionActions;
        if (typeof hook !== 'function') return { missingHook: true };
        const host = document.createElement('div');
        host.id = 'case-1458-actions-fixture';
        document.body.appendChild(host);
        const decId = 'dec-actions-1458';
        const caseId = 'CASE-1458-TEST';
        const payload = {
          seat_names: { [RAW]: NAME },
          assignees: { [decId]: [RAW] },
          seat_sessions: { [RAW]: ['default'] },
          inquiries: {
            [decId]: [{
              source: 'delegate_consult',
              target_seat: RAW,
              session_id: 'default',
              delegate: 'agy',
              question: '영향 범위 확인',
              answer: '표시 이름으로 렌더링 확인'
            }]
          }
        };
        const row = { decision_id: decId, case_id: caseId, kind: 'agent_clarify' };
        hook(host, JSON.stringify(payload), JSON.stringify(row), caseId, decId);
        const dirOpt = host.querySelector(`.directive-seat md-select-option[value="${RAW}"]`);
        const inqOpt = host.querySelector(`.inquiry-seat md-select-option[value="${RAW}"]`);
        const inqQ = host.querySelector('.inquiry-q')?.textContent || '';
        const inqSpeaker = host.querySelector('.inquiry-speaker')?.textContent || '';
        const result = {
          missingHook: false,
          directiveValue: dirOpt ? dirOpt.getAttribute('value') : null,
          directiveHeadline: dirOpt ? (dirOpt.querySelector('[slot="headline"]')?.textContent || '').trim() : null,
          directiveTitle: dirOpt ? (dirOpt.getAttribute('title') || '') : '',
          inquiryValue: inqOpt ? inqOpt.getAttribute('value') : null,
          inquiryHeadline: inqOpt ? (inqOpt.querySelector('[slot="headline"]')?.textContent || '').trim() : null,
          inquiryTitle: inqOpt ? (inqOpt.getAttribute('title') || '') : '',
          inqQ,
          inqSpeaker
        };
        host.remove();
        return result;
      }, { RAW: RAW_SEAT_ID, NAME: DISPLAY_NAME });
      assert.equal(actionsChecks.missingHook, false, `${vp.name} __nervInboxRenderDecisionActions hook must exist`);
      assert.equal(actionsChecks.directiveValue, RAW_SEAT_ID, `${vp.name} directive dropdown option[value] must keep raw seat_id`);
      assert.equal(actionsChecks.directiveHeadline, DISPLAY_NAME, `${vp.name} directive dropdown must show display name as primary label`);
      assert.equal(actionsChecks.directiveTitle, RAW_SEAT_ID, `${vp.name} directive dropdown must keep raw seat_id in title tooltip`);
      assert.equal(actionsChecks.inquiryValue, RAW_SEAT_ID, `${vp.name} inquiry dropdown option[value] must keep raw seat_id`);
      assert.equal(actionsChecks.inquiryHeadline, DISPLAY_NAME, `${vp.name} inquiry dropdown must show display name as primary label`);
      assert.equal(actionsChecks.inquiryTitle, RAW_SEAT_ID, `${vp.name} inquiry dropdown must keep raw seat_id in title tooltip`);
      assert.ok(actionsChecks.inqQ.includes(DISPLAY_NAME) && !actionsChecks.inqQ.includes(RAW_SEAT_ID),
        `${vp.name} inquiry thread question must show display name and hide raw seat_id, got: ${actionsChecks.inqQ}`);
      assert.ok(actionsChecks.inqSpeaker.includes(DISPLAY_NAME) && !actionsChecks.inqSpeaker.includes(RAW_SEAT_ID),
        `${vp.name} inquiry thread speaker must show display name and hide raw seat_id, got: ${actionsChecks.inqSpeaker}`);

      // 2. /cases/CASE-1458-DETAIL: seat_recommendation summary & candidates + dispatch_history
      await page.evaluate(() => window.NervConsole.go('/cases/CASE-1458-DETAIL'));
      await page.locator('[data-case-detail="CASE-1458-DETAIL"]').waitFor({ timeout: 10000 });
      const overviewTab = page.locator('[data-case-detail="CASE-1458-DETAIL"] [data-case-tab="overview"]');
      if (await overviewTab.isVisible({ timeout: 2000 }).catch(() => false)) {
        await overviewTab.click();
      }
      await page.locator('[data-case-detail="CASE-1458-DETAIL"] .case-details-box').first().waitFor({ timeout: 5000 });
      const caseChecks = await page.evaluate(({ RAW, NAME }) => {
        const boxes = Array.from(document.querySelectorAll('.case-details-box')).map(el => el.textContent || '');
        const joined = boxes.join('\n');
        return {
          hasDisplayName: joined.includes(NAME),
          hasRawSeatId: joined.includes(RAW),
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      }, { RAW: RAW_SEAT_ID, NAME: DISPLAY_NAME });
      assert.equal(caseChecks.hasDisplayName, true, `${vp.name} case detail must show display name in recommendation/dispatch history`);
      assert.equal(caseChecks.hasRawSeatId, false, `${vp.name} case detail must not expose raw seat_id in recommendation/dispatch history`);
      assert.equal(caseChecks.overflow, false, `${vp.name} case detail must not overflow`);

      // 3. /releases/new: release proposal planner dropdown
      await page.evaluate(() => window.NervConsole.go('/releases/new'));
      await page.locator('#release-target').waitFor({ timeout: 10000 });
      const relChecks = await page.evaluate(({ RAW, NAME }) => {
        const headlines = Array.from(document.querySelectorAll('#release-target md-select-option [slot="headline"]'))
          .map(el => (el.textContent || '').trim());
        return {
          headlines,
          hasDisplayName: headlines.some(h => h.includes(NAME)),
          hasRawSeatId: headlines.some(h => h.includes(RAW)),
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      }, { RAW: RAW_SEAT_ID, NAME: DISPLAY_NAME });
      assert.equal(relChecks.hasDisplayName, true, `${vp.name} /releases/new planner dropdown must show display name: ${JSON.stringify(relChecks.headlines)}`);
      assert.equal(relChecks.hasRawSeatId, false, `${vp.name} /releases/new planner dropdown must not expose raw seat_id: ${JSON.stringify(relChecks.headlines)}`);
      assert.equal(relChecks.overflow, false, `${vp.name} /releases/new must not overflow`);

      assert.deepEqual(pageErrors, [], `pageErrors on ${vp.name}: ${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS seat-display-name (${vp.name} ${vp.width}x${vp.height}): /inbox, /work/cases/detail, /releases/new`);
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
