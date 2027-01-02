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

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const results = [];

  try {
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900, isDesktop: true },
      { name: 'mobile', width: 390, height: 844, isDesktop: false },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));

      // Cold-start directly to /cost WITHOUT ever visiting /settings
      await page.goto(url + '/cost', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('[data-panel-key="cost-sec-seat"] .scheduler-grid').waitFor({ timeout: 10000 });

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          await page.waitForTimeout(120);

          const m = await page.evaluate(() => {
            const grid = document.querySelector('[data-panel-key="cost-sec-seat"] .scheduler-grid');
            const cs = grid ? getComputedStyle(grid) : null;
            const cards = grid ? Array.from(grid.children).map(el => {
              const r = el.getBoundingClientRect();
              return { left: Math.round(r.left), right: Math.round(r.right), top: Math.round(r.top), width: Math.round(r.width) };
            }).filter(r => r.width > 0) : [];
            const firstRowCards = cards.length ? cards.filter(c => Math.abs(c.top - cards[0].top) <= 4) : [];
            const settingsBundleLoaded = Boolean(document.querySelector('link[href*="/packages/settings/bundle.css"]'));
            return {
              display: cs ? cs.display : '',
              cardCount: cards.length,
              firstRowCols: firstRowCards.length,
              cards: cards.slice(0, 4),
              settingsBundleLoaded,
              overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
            };
          });

          const label = `${vp.name}/${lg}/${theme}`;
          assert.equal(m.display, 'grid', `${label}: .scheduler-grid display must be grid (got ${m.display})`);
          assert.equal(m.settingsBundleLoaded, false, `${label}: cold-start /cost must not rely on lazy settings bundle`);
          assert.equal(m.overflow, false, `${label}: must not overflow horizontally`);
          assert.ok(m.cardCount >= 2, `${label}: expected >= 2 companion efficiency cards (got ${m.cardCount})`);
          if (vp.isDesktop) {
            assert.ok(m.firstRowCols >= 2, `${label}: desktop .scheduler-grid must arrange cards in multiple columns (got ${m.firstRowCols})`);
            assert.ok(m.cards[1].left > m.cards[0].right - 2, `${label}: card[1] must be positioned to the right of card[0]`);
          } else {
            assert.equal(m.firstRowCols, 1, `${label}: mobile .scheduler-grid must stack cards in 1 column (got ${m.firstRowCols})`);
          }
          results.push({ vp: vp.name, lg, theme, display: m.display, cardCount: m.cardCount, firstRowCols: m.firstRowCols, overflow: m.overflow });
        }
      }

      assert.deepEqual(pageErrors, [], `pageErrors on ${vp.name}: ` + JSON.stringify(pageErrors));
      await ctx.close();
    }

    console.log(JSON.stringify({ status: 'PASS', combinationsVerified: results.length, results }, null, 2));
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
