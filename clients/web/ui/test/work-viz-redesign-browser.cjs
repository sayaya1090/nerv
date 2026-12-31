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

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });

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

      await page.goto(url + basePath + '/work', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('.work-viz-compact .work-status-viz .work-ratio-bar').waitFor({ timeout: 12000 });
      await page.locator('.work-viz-compact .work-workload-viz .work-owner-row').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(300);

      // 1. Verify status ratio bar & legend filter toggle
      const statusMetrics = await page.evaluate(() => {
        const bar = document.querySelector('.work-status-viz .work-ratio-bar');
        const segs = Array.from(bar?.querySelectorAll('.work-ratio-seg') || []);
        const legends = Array.from(document.querySelectorAll('.work-status-viz .work-legend-link'));
        return {
          barW: bar ? Math.round(bar.getBoundingClientRect().width) : 0,
          segCount: segs.length,
          segWidths: segs.map(s => Math.round(s.getBoundingClientRect().width)),
          legendTexts: legends.map(l => l.textContent.trim()),
        };
      });
      assert.ok(statusMetrics.barW > 100, `${vp.name}: status ratio bar must have real width`);
      assert.ok(statusMetrics.segCount >= 1, `${vp.name}: must render status segments`);
      assert.ok(statusMetrics.legendTexts.some(t => t.includes('%')), `${vp.name}: status legend must display percentage`);

      // Click first ratio segment -> sets ?status=... and highlights active; click again -> clears
      await page.locator('.work-status-viz .work-ratio-seg').first().click();
      await page.waitForURL(/status=/, { timeout: 5000 });
      await page.locator('.work-status-viz .work-ratio-seg[data-active="true"]').first().click();
      await page.waitForURL(u => !u.searchParams.has('status'), { timeout: 5000 });
      await page.waitForFunction(() => document.querySelectorAll('.work-workload-viz .work-owner-row').length >= 2, null, { timeout: 5000 });

      // 2. Verify proportional owner workload bars & click filter toggle
      const workloadMetrics = await page.evaluate(() => {
        const rows = Array.from(document.querySelectorAll('.work-workload-viz .work-owner-row'));
        return rows.map(r => {
          const track = r.querySelector('.work-owner-bar-track');
          const bar = r.querySelector('.work-owner-bar');
          const segs = Array.from(r.querySelectorAll('.work-owner-seg'));
          return {
            seatId: r.dataset.seatId,
            ratio: Number(r.dataset.workloadRatio || '0'),
            total: Number(r.querySelector('.work-owner-row-total')?.textContent?.trim() || '0'),
            trackW: track ? track.getBoundingClientRect().width : 0,
            barW: bar ? bar.getBoundingClientRect().width : 0,
            segCount: segs.length,
          };
        });
      });
      assert.ok(workloadMetrics.length >= 2, `${vp.name}: expected >=2 owner workload rows`);
      const maxRow = workloadMetrics.reduce((a, b) => (b.total > a.total ? b : a), workloadMetrics[0]);
      const minRow = workloadMetrics.reduce((a, b) => (b.total < a.total ? b : a), workloadMetrics[0]);
      assert.equal(maxRow.ratio, 100, `${vp.name}: max owner row must have 100% ratio`);
      assert.ok(maxRow.segCount >= 1, `${vp.name}: owner bar must contain status segments`);
      if (minRow.total < maxRow.total) {
        assert.ok(minRow.barW < maxRow.barW - 4, `${vp.name}: smaller workload bar (${minRow.barW}px) must be shorter than max (${maxRow.barW}px)`);
      }

      // Click owner row -> ?seat_id=... -> click again -> clears
      await page.locator('.work-workload-viz .work-owner-row').first().click();
      await page.waitForURL(/seat_id=/, { timeout: 5000 });
      await page.locator('.work-workload-viz .work-owner-row[data-active="true"]').click();
      await page.waitForURL(u => !u.searchParams.has('seat_id'), { timeout: 5000 });

      // 3. KO/EN × dark/light overflow & clipping check
      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          await page.waitForTimeout(150);
          const layout = await page.evaluate(() => {
            const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
            const cards = Array.from(document.querySelectorAll('.work-viz-compact .work-viz-card'));
            const clipped = cards.some(c => c.scrollWidth > c.clientWidth + 2);
            return { overflow, clipped };
          });
          assert.equal(layout.overflow, false, `${vp.name}/${lg}/${theme}: horizontal overflow`);
          assert.equal(layout.clipped, false, `${vp.name}/${lg}/${theme}: viz card clipped`);
        }
      }

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: status ratio bar + proportional owner workload bars + filters + ko/en dark/light verified`);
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
