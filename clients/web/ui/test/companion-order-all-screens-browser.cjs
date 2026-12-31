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

const CUSTOM_ORDER = [
  'release-coordinator',
  'platform-architect',
  'payments-api',
  'orders-api',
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

function assertSubsequenceOrder(observed, expectedOrder, label) {
  const rank = new Map(expectedOrder.map((id, i) => [id, i]));
  const known = observed.filter(id => rank.has(id));
  assert.ok(known.length >= 2, `${label}: expected >=2 known companions in ${JSON.stringify(observed)}`);
  for (let i = 1; i < known.length; i++) {
    assert.ok(
      rank.get(known[i - 1]) < rank.get(known[i]),
      `${label}: expected ${known[i - 1]} before ${known[i]} according to custom order ${JSON.stringify(expectedOrder)}, got ${JSON.stringify(known)}`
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

      // Serve custom reverse-alphabetical companion order from /api/me/companion-order
      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1502CompanionOrder() {
          const origFetch = window.fetch;
          window.fetch = (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname.endsWith('/api/me/companion-order') && (!init || !init.method || init.method === 'GET')) {
              return Promise.resolve(new Response(JSON.stringify({
                scope: 'user',
                zone: u.searchParams.get('zone') || 'secure',
                workspace_id: u.searchParams.get('workspace_id') || '',
                seat_ids: ${JSON.stringify(CUSTOM_ORDER)},
                updated_at: '2026-12-31T00:00:00Z'
              }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
            }
            return origFetch(input, init);
          };
        })();`,
      }));

      // 1. Cold-start directly on /dashboard (tests async load + auto re-render + flow filter order)
      await page.goto(url + basePath + '/dashboard', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 2500 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('#demo-banner, #nerv-view .dash-card, #nerv-view .dash-grid, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(600);

      // Check dashboard flow seat filter dropdown if present
      const dashFlowOpts = await page.evaluate(() => {
        const sels = Array.from(document.querySelectorAll('select, md-outlined-select'));
        for (const sel of sels) {
          const vals = Array.from(sel.querySelectorAll('option, md-select-option'))
            .map(o => o.value || o.getAttribute('value') || '')
            .filter(Boolean);
          if (vals.includes('orders-api') && vals.includes('payments-api')) return vals;
        }
        return [];
      });
      if (dashFlowOpts.length >= 2) {
        assertSubsequenceOrder(dashFlowOpts, CUSTOM_ORDER, `${vp.name} /dashboard flow seat filter`);
      }

      // 2. /work: verify workload owner strip and #routine-seat dropdown follow CUSTOM_ORDER
      await page.evaluate(() => window.NervConsole?.go?.('/work'));
      await page.locator('#nerv-view .work-view, #nerv-view .work-card, #nerv-view [data-work-owner]').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(600);
      const workCheck = await page.evaluate((targets) => {
        const ownerEls = Array.from(document.querySelectorAll('[data-work-owner], .work-owner-chip, .work-workload-row'));
        const owners = ownerEls
          .map(el => el.getAttribute('data-work-owner') || el.getAttribute('data-seat-id') || '')
          .filter(Boolean);
        const viz = document.querySelector('.work-viz-owner, .work-viz, #nerv-view');
        const text = viz ? (viz.innerText || '') : '';
        const textPositions = targets
          .map(id => ({ id, idx: text.indexOf(id) }))
          .filter(x => x.idx >= 0)
          .sort((a, b) => a.idx - b.idx)
          .map(x => x.id);
        const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        return { owners: owners.length >= 2 ? owners : textPositions, overflow };
      }, CUSTOM_ORDER);
      assert.equal(workCheck.overflow, false, `${vp.name} /work must not overflow horizontally`);
      if (workCheck.owners.length >= 2) {
        assertSubsequenceOrder(workCheck.owners, CUSTOM_ORDER, `${vp.name} /work owners`);
      }

      // 3. /cost: verify by_seat rows/cards follow CUSTOM_ORDER
      await page.evaluate(() => window.NervConsole?.go?.('/cost'));
      await page.locator('#nerv-view .cost-seat-card, #nerv-view .cost-card, #nerv-view table, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(600);
      const costOrder = await page.evaluate((targets) => {
        const root = document.getElementById('nerv-view') || document.body;
        const text = root.innerText || '';
        const positions = targets
          .map(id => ({ id, idx: text.indexOf(id) }))
          .filter(x => x.idx >= 0)
          .sort((a, b) => a.idx - b.idx)
          .map(x => x.id);
        const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        return { positions, overflow };
      }, CUSTOM_ORDER);
      assert.equal(costOrder.overflow, false, `${vp.name} /cost must not overflow horizontally`);
      assertSubsequenceOrder(costOrder.positions, CUSTOM_ORDER, `${vp.name} /cost by_seat`);

      // 4. /cases: open a case and verify #solve-seat select options follow CUSTOM_ORDER
      await page.evaluate(() => window.NervConsole?.go?.('/cases/CASE-18'));
      await page.locator('#solve-seat, .case-detail-workspace, #nerv-view section').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(600);
      const caseSeatOpts = await page.evaluate(() => {
        const sel = document.querySelector('#solve-seat');
        if (!sel) return [];
        return Array.from(sel.querySelectorAll('option, md-select-option'))
          .map(o => o.value || o.getAttribute('value') || '')
          .filter(Boolean);
      });
      if (caseSeatOpts.length >= 2) {
        assertSubsequenceOrder(caseSeatOpts, CUSTOM_ORDER, `${vp.name} /cases #solve-seat`);
      }

      // 5. /companions: verify companion cards follow CUSTOM_ORDER in both ko/en and dark/light
      await page.evaluate(() => window.NervConsole?.go?.('/companions'));
      await page.locator('[data-seat-card]').first().waitFor({ timeout: 10000 });
      await page.waitForTimeout(400);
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
          assertSubsequenceOrder(compCheck.ids, CUSTOM_ORDER, `${vp.name}/${lg}/${theme} /companions cards`);
        }
      }

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: custom companion order verified across screens (dash=${dashFlowOpts.length}, work=${workCheck.owners.length}, cost=${costOrder.positions.length}, case=${caseSeatOpts.length})`);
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
