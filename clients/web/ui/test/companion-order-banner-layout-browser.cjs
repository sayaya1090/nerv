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

async function assertBannerGeometry(page, label, isDesktop) {
  const geo = await page.evaluate(() => {
    const banner = document.querySelector('#seats-order-banner');
    const cards = Array.from(document.querySelectorAll('[data-seat-card]'));
    const bRect = banner ? banner.getBoundingClientRect() : null;
    const c0 = cards[0] ? cards[0].getBoundingClientRect() : null;
    const c1 = cards[1] ? cards[1].getBoundingClientRect() : null;
    const cs = banner ? getComputedStyle(banner) : null;
    return {
      gridColumn: cs ? cs.gridColumn : '',
      boxSizing: cs ? cs.boxSizing : '',
      banner: bRect ? { left: bRect.left, right: bRect.right, top: bRect.top, bottom: bRect.bottom, width: bRect.width } : null,
      c0: c0 ? { left: c0.left, right: c0.right, top: c0.top, bottom: c0.bottom, width: c0.width } : null,
      c1: c1 ? { left: c1.left, right: c1.right, top: c1.top, bottom: c1.bottom, width: c1.width } : null,
      overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
    };
  });
  assert.ok(geo.banner && geo.c0, `${label}: banner and first companion card must be visible`);
  assert.equal(geo.overflow, false, `${label}: must not overflow horizontally`);
  assert.equal(geo.boxSizing, 'border-box', `${label}: banner must use border-box`);
  assert.ok(geo.c0.top >= geo.banner.bottom - 1, `${label}: card[0].top (${geo.c0.top}) must be >= banner.bottom (${geo.banner.bottom})`);
  assert.ok(Math.abs(geo.c0.left - geo.banner.left) <= 2, `${label}: card[0].left (${geo.c0.left}) must equal banner.left (${geo.banner.left})`);
  if (isDesktop && geo.c1) {
    const twoColSpan = geo.c1.right - geo.c0.left;
    assert.ok(Math.abs(geo.banner.width - twoColSpan) <= 4, `${label}: banner.width (${geo.banner.width}) must span full 2-col grid (${twoColSpan})`);
    assert.ok(Math.abs(geo.c0.top - geo.c1.top) <= 2, `${label}: card[0] and card[1] must share first card row (${geo.c0.top} vs ${geo.c1.top})`);
    assert.ok(geo.c1.left > geo.c0.right, `${label}: card[1] must sit in column 2 to the right of card[0]`);
  }
  return geo;
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');
  const measurements = [];

  try {
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900, isDesktop: true },
      { name: 'mobile', width: 390, height: 844, isDesktop: false },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      // Force /api/me/companion-order -> 403 personal_scope_unavailable (browser_only banner) on cold start /companions
      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function force1451BrowserOnly() {
          const origFetch = window.fetch;
          window.fetch = (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname === '/api/me/companion-order') {
              return Promise.resolve(new Response(JSON.stringify({ error: 'shared auth', code: 'personal_scope_unavailable' }), {
                status: 403, headers: { 'Content-Type': 'application/json' }
              }));
            }
            return origFetch(input, init);
          };
        })();`,
      }));

      // Cold-start directly to /companions
      await page.goto(url + '/companions', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('[data-seat-card]').first().waitFor({ timeout: 10000 });
      await page.locator('#seats-order-banner[data-order-banner-mode="browser_only"]').waitFor({ timeout: 8000 });

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          // Measure the settled layout, not an intermediate staggered card transform.
          await page.evaluate(async () => {
            await document.fonts.ready;
            await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
            const animations = document.getAnimations().filter(a =>
              Number.isFinite(a.effect?.getComputedTiming().endTime) &&
              a.effect.target?.closest?.('[data-seat-card], #seats-order-banner'));
            await Promise.allSettled(animations.map(a => a.finished));
          });
          const geo = await assertBannerGeometry(page, `${vp.name}/${lg}/${theme}`, vp.isDesktop);
          measurements.push({
            vp: vp.name, lg, theme,
            bannerWidth: Math.round(geo.banner.width),
            bannerLeft: Math.round(geo.banner.left),
            bannerBottom: Math.round(geo.banner.bottom),
            card0Left: Math.round(geo.c0.left),
            card0Top: Math.round(geo.c0.top),
            card1Top: geo.c1 ? Math.round(geo.c1.top) : null,
          });
        }
      }

      assert.deepEqual(pageErrors, [], `pageErrors on ${vp.name}: ` + JSON.stringify(pageErrors));
      await ctx.close();
    }

    console.log(JSON.stringify({ status: 'PASS', combinationsVerified: measurements.length, measurements }, null, 2));
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
