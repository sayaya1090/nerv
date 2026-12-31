// CASE-NERV-1444: Real Chromium browser E2E regression for /releases tabs bar & #rel-new-btn layout.
// Verifies BOTH cold-load (/releases direct entry without loading cases bundle) and navigated entry
// across Desktop (1440x900) & Mobile (390x844), Dark & Light, KO & EN.
'use strict';

const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const UI_ROOT = path.resolve(__dirname, '..');
const DEMO_DIR = path.join(UI_ROOT, 'build/demo');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.wasm': 'application/wasm',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.txt': 'text/plain; charset=utf-8',
};

function startDemoServer() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, res) => {
      const urlPath = decodeURIComponent((req.url || '/').split('?')[0]);
      if (!urlPath.startsWith('/nerv-demo/')) {
        res.writeHead(404);
        res.end('not found');
        return;
      }
      const rel = urlPath.slice('/nerv-demo/'.length) || 'index.html';
      let file = path.join(DEMO_DIR, rel);
      if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) {
        const idx = path.join(file, 'index.html');
        file = fs.existsSync(idx) ? idx : path.join(DEMO_DIR, 'index.html');
      }
      res.writeHead(200, { 'Content-Type': MIME[path.extname(file)] || 'application/octet-stream' });
      fs.createReadStream(file).pipe(res);
    });
    srv.listen(0, '127.0.0.1', () => resolve({ srv, base: `http://127.0.0.1:${srv.address().port}/nerv-demo` }));
  });
}

async function verifyCombo(browser, base, { name, width, height, theme, lang, coldLoad }) {
  const ctx = await browser.newContext({
    viewport: { width, height },
    locale: lang === 'en' ? 'en-US' : 'ko-KR',
    colorScheme: theme,
    hasTouch: width <= 720,
  });
  const page = await ctx.newPage();
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));

  await page.addInitScript(({ t, l }) => {
    try {
      localStorage.setItem('nerv.theme', t);
      localStorage.setItem('nerv.lang', l);
    } catch {}
  }, { t: theme, l: lang });

  const startUrl = coldLoad ? `${base}/releases` : `${base}/`;
  await page.goto(startUrl, { waitUntil: 'domcontentloaded' });
  await page.getByText(lang === 'en' ? 'Try as Manager' : '관리자로 체험', { exact: false }).first().click().catch(async () => {
    await page.locator('.demo-quick md-outlined-button').first().click();
  });

  if (!coldLoad) {
    if (width > 720) {
      await page.locator('#railNav .dest[href$="/releases"]').click();
    } else {
      await page.locator('#railBar md-navigation-tab[data-href$="/releases"]').click();
    }
  }

  await page.locator('.rel-tabs-bar').waitFor({ state: 'visible' });
  await page.locator('#rel-new-btn').waitFor({ state: 'visible' });
  await page.waitForTimeout(250);

  const m = await page.evaluate(() => {
    const view = document.getElementById('nerv-view');
    const bar = document.querySelector('.rel-tabs-bar');
    const tabs = document.querySelector('.rel-tabs');
    const tabBoard = document.getElementById('rel-tab-board');
    const tabProj = document.getElementById('rel-tab-projects');
    const newBtn = document.getElementById('rel-new-btn');
    const rect = (el) => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height), right: Math.round(r.right), bottom: Math.round(r.bottom), cy: Math.round(r.top + r.height / 2) };
    };
    const barCs = bar ? getComputedStyle(bar) : null;
    const casesBundleLoaded = [...document.querySelectorAll('link[rel="stylesheet"]')].some(l => (l.href || '').includes('/packages/cases/bundle.css'));
    return {
      overflowX: document.documentElement.scrollWidth - window.innerWidth,
      casesBundleLoaded,
      barDisplay: barCs?.display || '',
      viewW: view ? Math.round(view.getBoundingClientRect().width) : 0,
      bar: rect(bar),
      tabs: rect(tabs),
      tabBoard: rect(tabBoard),
      tabProj: rect(tabProj),
      newBtn: rect(newBtn),
    };
  });

  assert.ok(m.overflowX <= 1, `[${name}] horizontal overflow ${m.overflowX}px > 1`);
  assert.equal(m.barDisplay, 'flex', `[${name}] .rel-tabs-bar must be display:flex (got ${m.barDisplay})`);
  assert.ok(m.bar.w >= m.viewW - 4, `[${name}] .rel-tabs-bar (${m.bar.w}px) must span full #nerv-view width (${m.viewW}px)`);

  if (width > 720) {
    // Desktop: #rel-new-btn aligned on same row to the right of compact .rel-tabs
    assert.ok(Math.abs(m.newBtn.cy - m.tabs.cy) <= 6, `[${name}] desktop #rel-new-btn (cy=${m.newBtn.cy}) must align on same row as .rel-tabs (cy=${m.tabs.cy})`);
    assert.ok(m.newBtn.x > m.tabs.right, `[${name}] desktop #rel-new-btn (x=${m.newBtn.x}) must sit to the right of .rel-tabs (right=${m.tabs.right})`);
    assert.ok(m.tabBoard.w <= 260 && m.tabProj.w <= 260, `[${name}] desktop tabs must stay compact (<=260px), got board=${m.tabBoard.w}px proj=${m.tabProj.w}px`);
    assert.ok(m.tabs.w < m.bar.w * 0.65, `[${name}] desktop .rel-tabs (${m.tabs.w}px) must not stretch across full bar (${m.bar.w}px)`);
  } else {
    // Mobile: .rel-tabs full width, #rel-new-btn cleanly below without overlap
    assert.ok(m.tabs.w >= m.bar.w - 4, `[${name}] mobile .rel-tabs (${m.tabs.w}px) must span bar width (${m.bar.w}px)`);
    assert.ok(m.newBtn.y >= m.tabs.bottom + 4, `[${name}] mobile #rel-new-btn (y=${m.newBtn.y}) must sit cleanly below .rel-tabs (bottom=${m.tabs.bottom})`);
    assert.ok(m.newBtn.h >= 40, `[${name}] mobile #rel-new-btn height (${m.newBtn.h}px) must be >= 40px`);
  }

  // Verify clicking 배포 스테이지 tab switches active panel cleanly & keyboard focus works
  await page.locator('#rel-tab-projects').click();
  await page.waitForTimeout(150);
  const projSelected = await page.locator('#rel-tab-projects').evaluate(el => el.hasAttribute('active') || el.classList.contains('is-active'));
  assert.equal(projSelected, true, `[${name}] clicking #rel-tab-projects must activate stages tab`);

  await page.locator('#rel-tab-board').focus();
  await page.locator('#rel-tab-board').click();
  await page.locator('#rel-new-btn').waitFor({ state: 'visible' });

  assert.deepEqual(errors, [], `[${name}] unexpected pageerror: ${JSON.stringify(errors)}`);
  await ctx.close();
  return m;
}

(async () => {
  const { srv, base } = await startDemoServer();
  const browser = await chromium.launch();
  try {
    const combos = [
      { name: 'desktop-dark-ko-cold', width: 1440, height: 900, theme: 'dark', lang: 'ko', coldLoad: true },
      { name: 'desktop-light-en-cold', width: 1440, height: 900, theme: 'light', lang: 'en', coldLoad: true },
      { name: 'desktop-dark-ko-nav', width: 1440, height: 900, theme: 'dark', lang: 'ko', coldLoad: false },
      { name: 'desktop-light-ko-cold', width: 1440, height: 900, theme: 'light', lang: 'ko', coldLoad: true },
      { name: 'mobile-dark-ko-cold', width: 390, height: 844, theme: 'dark', lang: 'ko', coldLoad: true },
      { name: 'mobile-light-en-cold', width: 390, height: 844, theme: 'light', lang: 'en', coldLoad: true },
      { name: 'mobile-dark-en-nav', width: 390, height: 844, theme: 'dark', lang: 'en', coldLoad: false },
      { name: 'mobile-light-ko-cold', width: 390, height: 844, theme: 'light', lang: 'ko', coldLoad: true },
    ];
    for (const c of combos) {
      const m = await verifyCombo(browser, base, c);
      console.log(`PASS ${c.name}: bar=${m.bar.w}px tabs=${m.tabs.w}px board=${m.tabBoard.w}px proj=${m.tabProj.w}px newBtn=(x:${m.newBtn.x},y:${m.newBtn.y},cy:${m.newBtn.cy},h:${m.newBtn.h}) overflowX=${m.overflowX}`);
    }
  } finally {
    await browser.close();
    srv.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
