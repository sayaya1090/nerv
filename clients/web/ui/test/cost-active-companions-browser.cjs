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
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');

  const CUSTOM_ORDER = ['payments-api', 'new-idle-seat', 'orders-api'];
  const ACTIVE_SEATS_MAP = {
    'orders-api': { seat_id: 'orders-api', display_name: 'Orders API', zone: 'secure' },
    'payments-api': { seat_id: 'payments-api', display_name: 'Payments API', zone: 'secure' },
    'new-idle-seat': { seat_id: 'new-idle-seat', display_name: 'New Idle Seat', zone: 'secure' },
  };
  const USAGE_BY_SEAT = [
    { seat_id: 'legacy-deleted-seat', display_name: 'Deleted Legacy', zone: 'secure', runs_total: 12, tokens_used: 91000, retry_waste_tokens: 5000, gates_passed: 10, gates_total: 12, first_pass_gates: 9, first_pass_gate_rate: 0.75, duration_ms: 210000 },
    { seat_id: 'orders-api', display_name: 'Orders API', zone: 'secure', runs_total: 9, tokens_used: 48200, retry_waste_tokens: 4100, gates_passed: 7, gates_total: 8, first_pass_gates: 7, first_pass_gate_rate: 0.875, duration_ms: 192000 },
    { seat_id: 'payments-api', display_name: 'Payments API', zone: 'secure', runs_total: 4, tokens_used: 21800, retry_waste_tokens: 3600, gates_passed: 3, gates_total: 4, first_pass_gates: 3, first_pass_gate_rate: 0.75, duration_ms: 94000 },
    { seat_id: 'retired-qa-bot', display_name: 'Retired QA', zone: 'secure', runs_total: 7, tokens_used: 33000, retry_waste_tokens: 1200, gates_passed: 6, gates_total: 7, first_pass_gates: 6, first_pass_gate_rate: 0.857, duration_ms: 120000 },
  ];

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
        body: mockSrc + `\n;(function inject1530CostActiveSeats() {
          const origFetch = window.fetch;
          const activeSeatsMap = ${JSON.stringify(ACTIVE_SEATS_MAP)};
          const usageBySeat = ${JSON.stringify(USAGE_BY_SEAT)};
          const customOrder = ${JSON.stringify(CUSTOM_ORDER)};
          window.__forceEmptyActiveSeats = false;
          window.fetch = async (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname.endsWith('/api/me/companion-order')) {
              return new Response(JSON.stringify({
                scope: 'user',
                zone: u.searchParams.get('zone') || 'secure',
                workspace_id: u.searchParams.get('workspace_id') || '',
                seat_ids: customOrder,
                revision: 'rev-1530',
                updated_at: new Date().toISOString()
              }), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            const res = await origFetch(input, init);
            if (u.pathname.endsWith('/api/telemetry/usage') || u.pathname.endsWith('/api/usage')) {
              const data = await res.clone().json();
              data.by_seat = usageBySeat;
              data.total_tokens = 194000;
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            if (u.pathname.endsWith('/api/seats')) {
              const data = await res.clone().json();
              data.seats = window.__forceEmptyActiveSeats ? {} : activeSeatsMap;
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
      await page.locator('[data-panel-key="cost-sec-seat"] .scheduler-grid > [data-panel-key^="cost-seat/"]').first().waitFor({ timeout: 12000 });
      await page.waitForFunction(() => {
        const cards = Array.from(document.querySelectorAll('[data-panel-key="cost-sec-seat"] .scheduler-grid > [data-panel-key^="cost-seat/"]'));
        const ids = cards.map(el => (el.getAttribute('data-panel-key') || '').split('/').pop());
        return ids.length === 3 && ids[0] === 'payments-api' && ids[1] === 'new-idle-seat' && ids[2] === 'orders-api';
      }, null, { timeout: 10000 });

      const readSeatSection = () => page.evaluate(() => {
        const sec = document.querySelector('[data-panel-key="cost-sec-seat"]');
        const cards = sec ? Array.from(sec.querySelectorAll('.scheduler-grid > [data-panel-key^="cost-seat/"]')) : [];
        const ids = cards.map(el => (el.getAttribute('data-panel-key') || '').split('/').pop());
        const idleCard = cards.find(el => (el.getAttribute('data-panel-key') || '').endsWith('/new-idle-seat'));
        const idleBadge = idleCard?.querySelector('[data-tone]')?.textContent?.trim() || '';
        const idleTone = idleCard?.querySelector('[data-tone]')?.getAttribute('data-tone') || '';
        const secText = sec?.innerText || '';
        const kpiText = document.querySelector('.cost-kpi-panel')?.innerText || '';
        const emptyText = sec?.querySelector('.cost-seat-empty')?.textContent?.trim() || '';
        const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        return { ids, idleBadge, idleTone, secText, kpiText, emptyText, overflow };
      });

      const s1 = await readSeatSection();
      assert.deepEqual(s1.ids, ['payments-api', 'new-idle-seat', 'orders-api'], `${vp.name}: must show only active companions in CompanionOrderStore order`);
      assert.equal(s1.secText.includes('legacy-deleted-seat'), false, `${vp.name}: deleted legacy seat must be excluded`);
      assert.equal(s1.secText.includes('Deleted Legacy'), false, `${vp.name}: deleted legacy seat name must be excluded`);
      assert.equal(s1.secText.includes('retired-qa-bot'), false, `${vp.name}: retired seat must be excluded`);
      assert.equal(s1.idleTone, 'neutral', `${vp.name}: active seat with no runs must use neutral tone`);
      assert.ok(s1.idleBadge.length > 0, `${vp.name}: active seat with no runs must display consistent no-runs badge`);
      assert.match(s1.kpiText, /194,000/, `${vp.name}: summary total_tokens must remain accurate`);
      assert.equal(s1.overflow, false, `${vp.name}: must not overflow horizontally`);

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(async ({ lg, theme }) => {
            // Let the initial route finish mounting before switching locale.
            await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
            await Promise.allSettled(document.getAnimations().filter(a =>
              Number.isFinite(a.effect?.getComputedTiming().endTime)).map(a => a.finished));
            await window.NervConsole.setLang(lg);
            document.documentElement.setAttribute('color-theme', theme);
          }, { lg, theme });
          await page.locator('[data-panel-key$="/new-idle-seat"] [data-tone]').filter({
            hasText: lg === 'en' ? /^No runs$/ : /^기록 없음$/,
          }).waitFor({ state: 'visible', timeout: 10000 });
          const m = await readSeatSection();
          assert.deepEqual(m.ids, ['payments-api', 'new-idle-seat', 'orders-api'], `${vp.name}/${lg}/${theme}: active seats order must persist`);
          assert.equal(m.overflow, false, `${vp.name}/${lg}/${theme}: must not overflow horizontally`);
          if (lg === 'ko') assert.equal(m.idleBadge, '기록 없음', `${vp.name}/ko/${theme}: Korean no-runs badge`);
          if (lg === 'en') assert.equal(m.idleBadge, 'No runs', `${vp.name}/en/${theme}: English no-runs badge`);
        }
      }

      // Empty active seats state: /api/seats returns {}, by_seat still has legacy rows -> 0 cards + empty note
      await page.evaluate(() => {
        window.__forceEmptyActiveSeats = true;
        window.NervConsole?.go?.('/work');
      });
      await page.waitForTimeout(200);
      await page.evaluate(() => window.NervConsole?.go?.('/cost'));
      await page.locator('[data-panel-key="cost-sec-seat"] .cost-seat-empty').waitFor({ timeout: 10000 });
      const sEmpty = await readSeatSection();
      assert.deepEqual(sEmpty.ids, [], `${vp.name}: empty active seats must render 0 companion cards`);
      assert.ok(sEmpty.emptyText.length > 0, `${vp.name}: empty active seats must show empty-state guidance`);
      assert.equal(sEmpty.secText.includes('legacy-deleted-seat'), false, `${vp.name}: empty active seats must still exclude legacy seats`);
      assert.equal(sEmpty.overflow, false, `${vp.name}: empty active seats must not overflow`);

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: active companion filtering verified (3 active in custom order, 2 deleted excluded, idle badge ko/en, empty state=ok, dark/light=ok)`);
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
