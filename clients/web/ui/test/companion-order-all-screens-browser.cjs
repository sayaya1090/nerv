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

// Intentionally omit 'orders-api' from INITIAL_CUSTOM_ORDER to prove unlisted/new seats
// are stably appended AFTER saved seats (not alphabetized ahead of them).
const INITIAL_CUSTOM_ORDER = [
  'release-coordinator',
  'platform-architect',
  'payments-api',
];
const EXPECTED_WITH_UNLISTED = [
  'release-coordinator',
  'platform-architect',
  'payments-api',
  'orders-api',
];
const UPDATED_CUSTOM_ORDER = [
  'payments-api',
  'orders-api',
  'release-coordinator',
  'platform-architect',
];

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

function assertSubsequenceOrder(observed, expectedOrder, label, minMatches = 2) {
  const rank = new Map(expectedOrder.map((id, i) => [id, i]));
  const known = observed.filter(id => rank.has(id));
  assert.ok(known.length >= minMatches, `${label}: expected >=${minMatches} known companions in ${JSON.stringify(observed)}`);
  for (let i = 1; i < known.length; i++) {
    assert.ok(
      rank.get(known[i - 1]) < rank.get(known[i]),
      `${label}: expected ${known[i - 1]} before ${known[i]} per ${JSON.stringify(expectedOrder)}, got ${JSON.stringify(known)}`
    );
  }
}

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
      { name: 'desktop', width: 1440, height: 900 },
      { name: 'mobile', width: 390, height: 844 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      // Inject stateful /api/me/companion-order mock with 450ms async delay on first GET
      // (tests delayed initial load without getting stuck in alphabetical order) and PUT persistence.
      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1502CompanionOrder() {
          const origFetch = window.fetch;
          let savedOrder = ${JSON.stringify(INITIAL_CUSTOM_ORDER)};
          let rev = 1;
          let firstGetDelayed = false;
          window.fetch = (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname.endsWith('/api/peers') && (!init || !init.method || init.method === 'GET')) {
              const wsParam = u.searchParams.get('workspace_id') || 'commerce-core';
              return Promise.resolve(new Response(JSON.stringify({
                enabled: true,
                local_node: 'node-local',
                peers: [
                  { id: 'peer-remote-1', project: wsParam, zone: 'secure', status: 'online', published_seats: [] },
                  { id: 'peer-remote-2', project: 'commerce-core', zone: 'secure', status: 'online', published_seats: [] }
                ],
                seats: [
                  'orders-api',
                  'payments-api',
                  'platform-architect',
                  'release-coordinator'
                ]
              }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
            }
            if (u.pathname.endsWith('/api/me/companion-order')) {
              const method = (init && init.method || 'GET').toUpperCase();
              if (method === 'PUT') {
                let body = {};
                try { body = JSON.parse(init.body || '{}'); } catch (_) {}
                if (Array.isArray(body.seat_ids)) savedOrder = body.seat_ids.slice();
                rev++;
                return Promise.resolve(new Response(JSON.stringify({
                  scope: 'user',
                  zone: u.searchParams.get('zone') || 'secure',
                  workspace_id: u.searchParams.get('workspace_id') || '',
                  seat_ids: savedOrder,
                  revision: 'rev-' + rev,
                  updated_at: new Date().toISOString()
                }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
              }
              const delayMs = firstGetDelayed ? 20 : 450;
              firstGetDelayed = true;
              return new Promise(resolve => setTimeout(() => resolve(new Response(JSON.stringify({
                scope: 'user',
                zone: u.searchParams.get('zone') || 'secure',
                workspace_id: u.searchParams.get('workspace_id') || '',
                seat_ids: savedOrder,
                revision: 'rev-' + rev,
                updated_at: new Date().toISOString()
              }), { status: 200, headers: { 'Content-Type': 'application/json' } })), delayMs));
            }
            return origFetch(input, init);
          };
        })();`,
      }));

      // 1. Cold-start directly on /cost with 450ms delayed GET /api/me/companion-order:
      // Must automatically re-render once delayed load completes and append unlisted 'orders-api' stably after saved seats.
      await page.goto(url + basePath + '/cost', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 2500 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('#nerv-view .cost-seat-card, #nerv-view .cost-card, #nerv-view table, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForFunction((expected) => {
        const root = document.getElementById('nerv-view') || document.body;
        const text = root.innerText || '';
        const pos = expected
          .map(id => ({ id, idx: text.indexOf(id) }))
          .filter(x => x.idx >= 0)
          .sort((a, b) => a.idx - b.idx)
          .map(x => x.id);
        return pos.length === 4 && pos[0] === 'release-coordinator' && pos[1] === 'platform-architect' && pos[2] === 'payments-api' && pos[3] === 'orders-api';
      }, EXPECTED_WITH_UNLISTED, { timeout: 10000 });
      const costDelayed = await page.evaluate((targets) => {
        const root = document.getElementById('nerv-view') || document.body;
        const text = root.innerText || '';
        const positions = targets
          .map(id => ({ id, idx: text.indexOf(id) }))
          .filter(x => x.idx >= 0)
          .sort((a, b) => a.idx - b.idx)
          .map(x => x.id);
        return { positions, overflow: document.documentElement.scrollWidth > window.innerWidth + 1 };
      }, EXPECTED_WITH_UNLISTED);
      assert.equal(costDelayed.overflow, false, `${vp.name} /cost must not overflow horizontally`);
      assert.deepEqual(costDelayed.positions, ['release-coordinator', 'platform-architect', 'payments-api', 'orders-api'],
        `${vp.name} /cost delayed async load + unlisted trailing order`);

      // 2. /dashboard: verify Work Flow seat_id filter + live immediate order update without reload
      await page.evaluate(() => window.NervConsole?.go?.('/dashboard'));
      await page.locator('#demo-banner, #nerv-view .dash-card, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(500);
      const readDashFlowOpts = () => page.evaluate(() => {
        const sels = Array.from(document.querySelectorAll('select, md-outlined-select'));
        for (const sel of sels) {
          const vals = Array.from(sel.querySelectorAll('option, md-select-option'))
            .map(o => o.value || o.getAttribute('value') || '')
            .filter(Boolean);
          if (vals.includes('orders-api') && vals.includes('payments-api')) return vals;
        }
        return [];
      });
      const dashFlowBefore = await readDashFlowOpts();
      assertSubsequenceOrder(dashFlowBefore, EXPECTED_WITH_UNLISTED, `${vp.name} /dashboard flow seat filter (initial)`, 3);

      // 3. /work: test deferred flush during active form edit -> blur flushes updated order immediately
      await page.evaluate(() => window.NervConsole?.go?.('/work'));
      await page.locator('#nerv-view .work-view, #nerv-view .work-card').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(500);
      const readWorkOwners = () => page.evaluate(() =>
        Array.from(document.querySelectorAll('.work-owner-strip a[href]'))
          .map(a => new URL(a.href, location.href).searchParams.get('seat_id') || '')
          .filter(Boolean)
      );
      const workInitial = await readWorkOwners();
      assertSubsequenceOrder(workInitial, EXPECTED_WITH_UNLISTED, `${vp.name} /work initial owners`, 2);

      // Focus an input inside #nerv-view (simulates active form editing), then save a NEW companion order.
      // Verify focus is NOT stolen while editing, then blur and verify deferred flush updates /work to UPDATED_CUSTOM_ORDER!
      const focusedInput = await page.evaluate(() => {
        const inp = document.querySelector('#nerv-view input[type="search"], #nerv-view input, #nerv-view md-outlined-text-field');
        if (!inp) return false;
        inp.focus();
        return document.activeElement === inp || inp.contains(document.activeElement);
      });
      await page.evaluate((nextOrder) => {
        window.NervConsole?.saveCompanionOrder?.('secure', '', JSON.stringify(nextOrder), JSON.stringify(nextOrder));
      }, UPDATED_CUSTOM_ORDER);
      await page.waitForTimeout(180);
      if (focusedInput) {
        const stillFocused = await page.evaluate(() => {
          const inp = document.querySelector('#nerv-view input[type="search"], #nerv-view input, #nerv-view md-outlined-text-field');
          return Boolean(inp && (document.activeElement === inp || inp.contains(document.activeElement)));
        });
        assert.equal(stillFocused, true, `${vp.name} /work: active form edit must not lose focus during order change`);
        await page.evaluate(() => {
          if (document.activeElement && typeof document.activeElement.blur === 'function') {
            document.activeElement.blur();
          }
        });
      }
      const expectedFirstAfterUpdate = UPDATED_CUSTOM_ORDER.find(id => workInitial.includes(id));
      assert.ok(expectedFirstAfterUpdate && expectedFirstAfterUpdate !== workInitial[0],
        `${vp.name} /work: expected UPDATED_CUSTOM_ORDER to change first owner from ${workInitial[0]} (initial=${JSON.stringify(workInitial)})`);
      await page.waitForFunction((wantFirst) => {
        const ids = Array.from(document.querySelectorAll('.work-owner-strip a[href]'))
          .map(a => new URL(a.href, location.href).searchParams.get('seat_id') || '')
          .filter(Boolean);
        return ids.length >= 2 && ids[0] === wantFirst;
      }, expectedFirstAfterUpdate, { timeout: 8000 });
      const workFlushed = await readWorkOwners();
      assertSubsequenceOrder(workFlushed, UPDATED_CUSTOM_ORDER, `${vp.name} /work after blur deferred flush`, 2);

      // Live order change back to INITIAL_CUSTOM_ORDER on /dashboard without reload
      await page.evaluate(() => window.NervConsole?.go?.('/dashboard'));
      await page.locator('#nerv-view .dash-card, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(400);
      const dashFlowUpdated = await readDashFlowOpts();
      assertSubsequenceOrder(dashFlowUpdated, UPDATED_CUSTOM_ORDER, `${vp.name} /dashboard flow seat filter (after live update)`, 3);
      await page.evaluate((origOrder) => {
        window.NervConsole?.saveCompanionOrder?.('secure', '', JSON.stringify(origOrder), JSON.stringify(origOrder));
      }, INITIAL_CUSTOM_ORDER);
      await page.waitForFunction((expected) => {
        const sels = Array.from(document.querySelectorAll('select, md-outlined-select'));
        for (const sel of sels) {
          const vals = Array.from(sel.querySelectorAll('option, md-select-option'))
            .map(o => o.value || o.getAttribute('value') || '')
            .filter(Boolean);
          if (vals.includes('orders-api') && vals.includes('payments-api')) {
            const rank = new Map(expected.map((id, i) => [id, i]));
            const known = vals.filter(id => rank.has(id));
            return known.length >= 3 && rank.get(known[0]) < rank.get(known[1]) && rank.get(known[1]) < rank.get(known[2]);
          }
        }
        return false;
      }, EXPECTED_WITH_UNLISTED, { timeout: 8000 });

      // 4. /cases/CASE-18 (#solve-seat) + /cases (IssueTriagePanel .close-issue-seat)
      await page.evaluate(() => window.NervConsole?.go?.('/cases/CASE-18'));
      await page.locator('#solve-seat, .case-detail-workspace, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(500);
      const caseSeatOpts = await page.evaluate(() => {
        const sel = document.querySelector('#solve-seat');
        if (!sel) return [];
        return Array.from(sel.querySelectorAll('option, md-select-option'))
          .map(o => o.value || o.getAttribute('value') || '')
          .filter(Boolean);
      });
      assertSubsequenceOrder(caseSeatOpts, EXPECTED_WITH_UNLISTED, `${vp.name} /cases #solve-seat`, 3);

      await page.evaluate(() => window.NervConsole?.go?.('/cases'));
      await page.locator('#nerv-view section, .issue-triage-panel').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(400);
      const triageSeatOpts = await page.evaluate(() => {
        const panel = document.querySelector('.issue-triage-panel');
        if (panel && !panel.open) panel.open = true;
        const box = document.querySelector('.close-issue-box');
        if (box && !box.open) box.open = true;
        const sel = document.querySelector('.close-issue-seat');
        if (!sel) return [];
        return Array.from(sel.querySelectorAll('option, md-select-option'))
          .map(o => o.value || o.getAttribute('value') || '')
          .filter(Boolean);
      });
      if (triageSeatOpts.length >= 2) {
        assertSubsequenceOrder(triageSeatOpts, EXPECTED_WITH_UNLISTED, `${vp.name} /cases IssueTriagePanel .close-issue-seat`, 2);
      }

      // 5. /companions (cards + TeamRolesPanel #team-role-add-seat) across ko/en & dark/light
      await page.evaluate(() => window.NervConsole?.go?.('/companions'));
      await page.locator('[data-seat-card]').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(400);
      const teamRoleOpts = await page.evaluate(() => {
        const panel = document.querySelector('.team-roles-panel');
        if (panel && !panel.open) panel.open = true;
        const sel = document.querySelector('#team-role-add-seat, .team-role-seat');
        if (!sel) return [];
        return Array.from(sel.querySelectorAll('option, md-select-option'))
          .map(o => o.value || o.getAttribute('value') || '')
          .filter(Boolean);
      });
      if (teamRoleOpts.length >= 2) {
        assertSubsequenceOrder(teamRoleOpts, EXPECTED_WITH_UNLISTED, `${vp.name} /companions TeamRolesPanel #team-role-add-seat`, 2);
      }

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          await page.waitForTimeout(150);
          const compCheck = await page.evaluate(() => {
            const ids = Array.from(document.querySelectorAll('[data-seat-card]'))
              .map(el => el.getAttribute('data-seat-card'))
              .filter(Boolean);
            const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
            return { ids, overflow };
          });
          assert.equal(compCheck.overflow, false, `${vp.name}/${lg}/${theme} /companions must not overflow`);
          assertSubsequenceOrder(compCheck.ids, EXPECTED_WITH_UNLISTED, `${vp.name}/${lg}/${theme} /companions cards`, 3);
        }
      }

      // 6. /releases/stages/new (ReleaseStageForm) & /settings (SettingsPeersPanel)
      await page.evaluate(() => window.NervConsole?.go?.('/releases/stages/new'));
      await page.locator('#proj-repo, #nerv-view form, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(500);
      const releaseSeatOpts = await page.evaluate(() => {
        for (const d of document.querySelectorAll('#nerv-view details')) d.open = true;
        const sels = Array.from(document.querySelectorAll('#nerv-view select, #nerv-view md-outlined-select'));
        for (const sel of sels) {
          const vals = Array.from(sel.querySelectorAll('option, md-select-option'))
            .map(o => o.value || o.getAttribute('value') || '')
            .filter(Boolean);
          if (vals.includes('orders-api') && vals.includes('payments-api')) return vals;
        }
        return [];
      });
      assertSubsequenceOrder(releaseSeatOpts, EXPECTED_WITH_UNLISTED, `${vp.name} /releases/stages/new ReleaseStageForm seat select`, 3);

      await page.evaluate(() => window.NervConsole?.openNodeSettings?.());
      await page.locator('#peer-pairing-panel').waitFor({ state: 'attached', timeout: 12000 });
      const peersTab = page.locator('[data-settings-tab="peers"], md-primary-tab:has-text("피어"), md-primary-tab:has-text("Peers"), button:has-text("피어"), button:has-text("Peers")').first();
      if (await peersTab.isVisible({ timeout: 2000 }).catch(() => false)) {
        await peersTab.click();
      }
      await page.waitForTimeout(600);
      const settingsPeerSeats = await page.evaluate(() => {
        const firstCard = document.querySelector('#peer-pairing-panel .peer-card-row');
        if (!firstCard) return [];
        return Array.from(firstCard.querySelectorAll('.seat-remote-publish-bar md-filter-chip[label]'))
          .map(el => el.getAttribute('label') || '')
          .filter(Boolean);
      });
      assert.equal(settingsPeerSeats.length, 4, `${vp.name} /settings #peer-pairing-panel must render 4 unique seats without duplicates, got ${JSON.stringify(settingsPeerSeats)}`);
      assertSubsequenceOrder(settingsPeerSeats, EXPECTED_WITH_UNLISTED, `${vp.name} /settings #peer-pairing-panel`, 4);

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: delayed-load(cost=${costDelayed.positions.join('>')}), deferred-edit-flush(work=ok), live-update(dash=${dashFlowBefore.length}->${dashFlowUpdated.length}), case=${caseSeatOpts.length}, triage=${triageSeatOpts.length}, teamRoles=${teamRoleOpts.length}, releases=${releaseSeatOpts.length}, settingsPeers=${settingsPeerSeats.length}`);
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
