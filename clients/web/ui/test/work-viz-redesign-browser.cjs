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

// Skewed workload dataset: orders-api=6 (3 active, 1 warning, 1 error, 1 success),
// platform-architect=3 (1 active, 1 warning, 1 success), payments-api=1 (1 success).
const SKEWED_CASES = [
  { case_id: 'CASE-VIZ-01', goal: 'Active API refactor', state: 'cell_running', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T10:00:00Z' },
  { case_id: 'CASE-VIZ-02', goal: 'Active cache tuning', state: 'cell_running', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T09:50:00Z' },
  { case_id: 'CASE-VIZ-03', goal: 'Active schema sync', state: 'coordinating', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T09:40:00Z' },
  { case_id: 'CASE-VIZ-04', goal: 'Pending approval', state: 'blocked_on_decision', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T09:30:00Z' },
  { case_id: 'CASE-VIZ-05', goal: 'Failed integration', state: 'at_risk', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T09:20:00Z' },
  { case_id: 'CASE-VIZ-06', goal: 'Verified release', state: 'verified', zone: 'secure', assigned_seat: 'orders-api', created_at: '2026-12-30T09:10:00Z' },
  { case_id: 'CASE-VIZ-07', goal: 'Arch review', state: 'cell_running', zone: 'secure', assigned_seat: 'platform-architect', created_at: '2026-12-30T09:00:00Z' },
  { case_id: 'CASE-VIZ-08', goal: 'Arch hold', state: 'blocked_on_decision', zone: 'secure', assigned_seat: 'platform-architect', created_at: '2026-12-30T08:50:00Z' },
  { case_id: 'CASE-VIZ-09', goal: 'Arch done', state: 'verified', zone: 'secure', assigned_seat: 'platform-architect', created_at: '2026-12-30T08:40:00Z' },
  { case_id: 'CASE-VIZ-10', goal: 'Payments verified', state: 'verified', zone: 'secure', assigned_seat: 'payments-api', created_at: '2026-12-30T08:30:00Z' },
];
const DEFINED_ORDER = ['payments-api', 'orders-api', 'platform-architect'];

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
      { name: 'mobile-360', width: 360, height: 780 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1529SkewedWork() {
          const origFetch = window.fetch;
          const skewedCases = ${JSON.stringify(SKEWED_CASES)};
          const customOrder = ${JSON.stringify(DEFINED_ORDER)};
          window.fetch = async (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname.endsWith('/api/me/companion-order')) {
              return new Response(JSON.stringify({
                scope: 'user',
                zone: u.searchParams.get('zone') || 'secure',
                workspace_id: u.searchParams.get('workspace_id') || '',
                seat_ids: customOrder,
                revision: 'rev-1529',
                updated_at: new Date().toISOString()
              }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            const res = await origFetch(input, init);
            if (u.pathname.endsWith('/api/cases')) {
              const data = await res.clone().json();
              data.cases = skewedCases;
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (u.pathname.endsWith('/api/routines') || u.pathname.endsWith('/api/routines/runs')) {
              const data = await res.clone().json();
              if (Array.isArray(data.routines)) data.routines = [];
              if (Array.isArray(data.runs)) data.runs = [];
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return res;
          };
        })();`,
      }));

      await page.goto(url + basePath + '/work', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
        await demoBtn.click();
        await page.locator('#nerv-view').waitFor({ timeout: 10000 });
        await page.waitForTimeout(300);
        if (!new URL(page.url()).pathname.endsWith('/work')) {
          await page.evaluate(() => window.NervConsole?.go?.('/work'));
        }
      }
      await page.locator('.work-viz-compact .work-status-viz .work-ratio-bar').waitFor({ state: 'visible', timeout: 12000 });
      await page.waitForFunction(() => {
        const bar = document.querySelector('.work-status-viz .work-ratio-bar');
        const rows = Array.from(document.querySelectorAll('.work-workload-viz .work-owner-row'));
        return bar && bar.getBoundingClientRect().width > 100 && rows.length === 3 && rows[0].dataset.seatId === 'payments-api' && rows[1].dataset.seatId === 'orders-api';
      }, null, { timeout: 10000 });

      // 1. Verify status ratio bar & legend percentages (4 active=40%, 2 warning=20%, 1 error=10%, 3 success=30%)
      const statusMetrics = await page.evaluate(() => {
        const bar = document.querySelector('.work-status-viz .work-ratio-bar');
        const segs = Array.from(bar?.querySelectorAll('.work-ratio-seg') || []);
        const legends = Array.from(document.querySelectorAll('.work-status-viz .work-legend-link'));
        return {
          barW: bar ? Math.round(bar.getBoundingClientRect().width) : 0,
          segCount: segs.length,
          segTones: segs.map(s => s.dataset.tone),
          segWidths: segs.map(s => Math.round(s.getBoundingClientRect().width)),
          legendTexts: legends.map(l => l.textContent.trim()),
        };
      });
      assert.ok(statusMetrics.barW > 100, `${vp.name}: status ratio bar must have real width`);
      assert.deepEqual(statusMetrics.segTones, ['active', 'warning', 'error', 'success'], `${vp.name}: must render 4 status tone segments`);
      assert.ok(statusMetrics.segWidths[0] > statusMetrics.segWidths[2], `${vp.name}: active(40%) segment must be wider than error(10%)`);
      assert.ok(statusMetrics.legendTexts.some(t => t.includes('40%')), `${vp.name}: status legend must display percentage`);

      // 2. Verify proportional owner workload bars, multi-tone segments, and CompanionOrderStore order
      const workloadMetrics = await page.evaluate(() => {
        const rows = Array.from(document.querySelectorAll('.work-workload-viz .work-owner-row'));
        return rows.map(r => {
          const bar = r.querySelector('.work-owner-bar');
          const segs = Array.from(r.querySelectorAll('.work-owner-seg'));
          return {
            seatId: r.dataset.seatId,
            ratio: Number(r.dataset.workloadRatio || '0'),
            total: Number(r.querySelector('.work-owner-row-total')?.textContent?.trim() || '0'),
            barW: bar ? bar.getBoundingClientRect().width : 0,
            segTones: segs.map(s => s.dataset.tone),
          };
        });
      });
      assert.deepEqual(workloadMetrics.map(w => w.seatId), DEFINED_ORDER, `${vp.name}: must preserve CompanionOrderStore order`);
      assert.deepEqual(workloadMetrics.map(w => w.total), [1, 6, 3], `${vp.name}: totals must match 1 / 6 / 3`);
      assert.equal(workloadMetrics[1].ratio, 100, `${vp.name}: max owner (6) must be 100%`);
      assert.equal(workloadMetrics[2].ratio, 50, `${vp.name}: mid owner (3) must be 50%`);
      assert.ok(workloadMetrics[0].ratio < 20, `${vp.name}: min owner (1) must be ~16.7%`);
      assert.ok(workloadMetrics[0].barW < workloadMetrics[2].barW - 8 && workloadMetrics[2].barW < workloadMetrics[1].barW - 8,
        `${vp.name}: rendered bar widths must scale proportionally (1=${workloadMetrics[0].barW}px < 3=${workloadMetrics[2].barW}px < 6=${workloadMetrics[1].barW}px)`);
      assert.deepEqual(workloadMetrics[1].segTones, ['active', 'warning', 'error', 'success'], `${vp.name}: max owner bar must split into 4 status segments`);

      // 3. Click status ratio segment -> sets ?status=... -> click again -> clears
      await page.locator('.work-status-viz .work-ratio-seg').first().click();
      await page.waitForURL(/status=/, { timeout: 5000 });
      await page.locator('.work-status-viz .work-ratio-seg[data-active="true"]').first().click();
      await page.waitForURL(u => !u.searchParams.has('status'), { timeout: 5000 });
      await page.waitForFunction(() => document.querySelectorAll('.work-workload-viz .work-owner-row').length === 3, null, { timeout: 5000 });

      // 4. Click owner row -> ?seat_id=... -> click again -> clears
      await page.locator('.work-workload-viz .work-owner-row').first().click();
      await page.waitForURL(/seat_id=/, { timeout: 5000 });
      await page.locator('.work-workload-viz .work-owner-row[data-active="true"]').click();
      await page.waitForURL(u => !u.searchParams.has('seat_id'), { timeout: 5000 });

      // 5. KO/EN × real dark/light (color-theme attribute) overflow & clipping check
      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            document.documentElement.setAttribute('color-theme', theme);
          }, { lg, theme });
          await page.waitForTimeout(150);
          const layout = await page.evaluate(() => {
            const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
            const cards = Array.from(document.querySelectorAll('.work-viz-compact .work-viz-card'));
            const clipped = cards.some(c => c.scrollWidth > c.clientWidth + 2);
            const appliedTheme = document.documentElement.getAttribute('color-theme');
            return { overflow, clipped, appliedTheme };
          });
          assert.equal(layout.appliedTheme, theme);
          assert.equal(layout.overflow, false, `${vp.name}/${lg}/${theme}: horizontal overflow`);
          assert.equal(layout.clipped, false, `${vp.name}/${lg}/${theme}: viz card clipped`);
        }
      }

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: status ratio bar(40/20/10/30%) + proportional owner bars(16.7/100/50% in defined order) + filters + ko/en dark/light verified`);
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
