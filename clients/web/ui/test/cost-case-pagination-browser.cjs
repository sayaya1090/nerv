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

function buildMockCases(count) {
  const now = Date.now();
  const cases = [];
  for (let i = 1; i <= count; i++) {
    const id = 'CASE-PG-' + String(i).padStart(2, '0');
    const isWarn = i === count - 1 || i === count; // placed at end to verify priority sort puts them on page 1
    const isRecent = i <= 10 || isWarn;
    const updatedAt = new Date(now - (isRecent ? i * 3600000 : 20 * 86400000)).toISOString();
    cases.push({
      case_id: id,
      zone: 'secure',
      state: i % 5 === 0 && !isWarn ? 'verified' : 'coordinating',
      owner_seat: i % 2 === 0 ? 'orders-api' : 'payments-api',
      archived: false,
      spent_cost_usd: isWarn ? 9.5 : Number((1.0 + (i % 6) * 0.5).toFixed(2)),
      max_cost_usd: 10.0,
      spent_minutes: isWarn ? 56 : 15 + (i % 20),
      max_minutes: 60,
      tokens_used: 10000 + i * 500,
      retry_waste_tokens: i * 100,
      gates_passed: 3,
      gates_total: 4,
      first_pass_gate_rate: 0.75,
      updated_at: updatedAt,
      created_at: updatedAt,
    });
  }
  return cases;
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');
  const mockCases = buildMockCases(30);

  try {
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900 },
      { name: 'mobile', width: 390, height: 844 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1505Cases() {
          const origFetch = window.fetch;
          const extraCases = ${JSON.stringify(mockCases)};
          window.fetch = async (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            const res = await origFetch(input, init);
            if (u.pathname.endsWith('/api/telemetry/usage') || u.pathname.endsWith('/api/usage')) {
              const data = await res.clone().json();
              data.by_case = extraCases;
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return res;
          };
        })();`,
      }));

      await page.goto(url + basePath + '/cost', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 2500 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('[data-panel-key="cost-sec-case"] .scheduler-grid').waitFor({ timeout: 12000 });
      await page.waitForTimeout(400);

      const readState = () => page.evaluate(() => {
        const sec = document.querySelector('[data-panel-key="cost-sec-case"]');
        const cards = sec ? Array.from(sec.querySelectorAll('.scheduler-grid > [data-panel-key^="cost-case/"]')) : [];
        const ids = cards.map(c => (c.getAttribute('data-panel-key') || '').replace('cost-case/', ''));
        const countText = sec?.querySelector('.cost-sec-count')?.textContent?.trim() || '';
        const pager = sec?.querySelector('#cost-case-pagination');
        const pagerHidden = !pager || pager.hasAttribute('hidden') || !pager.querySelector('.cost-pagination-bar');
        const infoText = pager?.querySelector('#cost-case-page-info')?.textContent?.trim() || '';
        const prevDisabled = Boolean(pager?.querySelector('#cost-case-prev')?.hasAttribute('disabled'));
        const nextDisabled = Boolean(pager?.querySelector('#cost-case-next')?.hasAttribute('disabled'));
        const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        return { count: cards.length, ids, countText, pagerHidden, infoText, prevDisabled, nextDisabled, overflow };
      });

      // 1. Page 1: 12 cards, warn cases (CASE-PG-29, CASE-PG-30) prioritized first
      const p1 = await readState();
      assert.equal(p1.count, 12, `${vp.name} page 1 must render 12 cards (got ${p1.count})`);
      assert.equal(p1.pagerHidden, false, `${vp.name} pager must be visible for 30 cases`);
      assert.equal(p1.prevDisabled, true, `${vp.name} prev must be disabled on page 1`);
      assert.equal(p1.nextDisabled, false, `${vp.name} next must be enabled on page 1`);
      assert.match(p1.countText, /1–12 \/ 30/, `${vp.name} countText must show 1–12 / 30 (got ${p1.countText})`);
      assert.ok(p1.ids.slice(0, 2).includes('CASE-PG-29') && p1.ids.slice(0, 2).includes('CASE-PG-30'),
        `${vp.name} warn cases must be prioritized at top of page 1 (got ${JSON.stringify(p1.ids.slice(0, 4))})`);
      assert.equal(p1.overflow, false, `${vp.name} page 1 must not overflow horizontally`);

      // 2. Navigate to page 2 -> page 3
      await page.locator('#cost-case-next').click();
      await page.waitForTimeout(150);
      const p2 = await readState();
      assert.equal(p2.count, 12, `${vp.name} page 2 must render 12 cards`);
      assert.match(p2.countText, /13–24 \/ 30/, `${vp.name} page 2 range (got ${p2.countText})`);
      assert.equal(p2.prevDisabled, false);
      assert.equal(p2.nextDisabled, false);

      await page.locator('#cost-case-next').click();
      await page.waitForTimeout(150);
      const p3 = await readState();
      assert.equal(p3.count, 6, `${vp.name} page 3 must render remaining 6 cards`);
      assert.match(p3.countText, /25–30 \/ 30/, `${vp.name} page 3 range (got ${p3.countText})`);
      assert.equal(p3.nextDisabled, true, `${vp.name} next must be disabled on last page`);

      // 3. Keyboard navigation back to page 2 via Enter on #cost-case-prev
      await page.locator('#cost-case-prev').focus();
      await page.keyboard.press('Enter');
      await page.waitForTimeout(150);
      const p2Kb = await readState();
      assert.match(p2Kb.countText, /13–24 \/ 30/, `${vp.name} keyboard Enter on prev must move back to page 2`);

      // 4. Page size chip 24 resets to page 1 with 24 cards
      await page.locator('#cost-case-size-24').click();
      await page.waitForTimeout(150);
      const pSize24 = await readState();
      assert.equal(pSize24.count, 24, `${vp.name} page size 24 must render 24 cards`);
      assert.match(pSize24.countText, /1–24 \/ 30/, `${vp.name} page size 24 range (got ${pSize24.countText})`);

      // Reset back to 12
      await page.locator('#cost-case-size-12').click();
      await page.waitForTimeout(150);

      // 5. Period chip 7d resets to page 1 and filters to 12 recent cases -> pager hidden cleanly
      await page.locator('#cost-case-next').click();
      await page.waitForTimeout(120);
      await page.locator('#cost-period-7d').click();
      await page.waitForTimeout(200);
      const p7d = await readState();
      assert.equal(p7d.count, 12, `${vp.name} 7d filter must show 12 recent cases on page 1`);
      assert.equal(p7d.pagerHidden, true, `${vp.name} pager must hide cleanly when <= 12 results`);

      // Back to all -> 30 cases, pager visible
      await page.locator('#cost-period-all').click();
      await page.waitForTimeout(200);

      // 6. Search narrowing to 2 cases hides pager and resets to page 1
      await page.evaluate(() => {
        const sf = document.querySelector('#cost-target-search');
        if (sf) {
          sf.value = 'CASE-PG-29';
          sf.dispatchEvent(new Event('input', { bubbles: true }));
        }
      });
      await page.waitForTimeout(250);
      const pSearch = await readState();
      assert.equal(pSearch.count, 1, `${vp.name} search must narrow to 1 card`);
      assert.equal(pSearch.pagerHidden, true, `${vp.name} pager must hide when search yields 1 card`);

      // Clear search and verify KO/EN × dark/light
      await page.evaluate(() => {
        const sf = document.querySelector('#cost-target-search');
        if (sf) {
          sf.value = '';
          sf.dispatchEvent(new Event('input', { bubbles: true }));
        }
      });
      await page.waitForTimeout(250);

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            if (typeof window.NervConsole?.setTheme === 'function') window.NervConsole.setTheme(theme);
            else document.documentElement.dataset.theme = theme;
          }, { lg, theme });
          await page.waitForTimeout(150);
          const s = await readState();
          assert.equal(s.overflow, false, `${vp.name}/${lg}/${theme}: must not overflow horizontally`);
          assert.equal(s.count, 12, `${vp.name}/${lg}/${theme}: must render 12 cards on page 1`);
          assert.equal(s.pagerHidden, false, `${vp.name}/${lg}/${theme}: pager must stay visible`);
        }
      }

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: cost case pagination verified (p1=12 warn-first, p2=12, p3=6, kb-prev=ok, size24=24, 7d-hide=ok, search-hide=ok, ko/en dark/light=ok)`);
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
