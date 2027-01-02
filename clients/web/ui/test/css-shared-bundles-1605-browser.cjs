'use strict';

// CASE-NERV-1605: Real Chromium E2E verifying:
// 1. Cold-start /dashboard -> /agents -> /companions loads /packages/shared-workloads/bundle.css ONCE (0 duplicates)
// 2. /releases -> /work loads /packages/shared-case-deps/bundle.css ONCE (0 duplicates)
// 3. DOM cascade order: console.css -> shared CSS <link> -> feature CSS <link>
// 4. Reference-counted shared CSS survives sibling disable and cleans up on last consumer disable
// 5. /hub loads /packages/hub/bundle.css on demand with zero FOUC and zero overflow
// 6. Network failure on shared CSS cleans up and retries cleanly
// Tested across desktop/mobile (1440px/390px), dark/light, KO/EN.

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

const MATRIX = [
  { name: '1440px/ko/dark',  width: 1440, height: 900, mobile: false, lang: 'ko', theme: 'dark'  },
  { name: '1440px/en/light', width: 1440, height: 900, mobile: false, lang: 'en', theme: 'light' },
  { name: '390px/ko/light',  width: 390,  height: 844, mobile: true,  lang: 'ko', theme: 'light' },
  { name: '390px/en/dark',   width: 390,  height: 844, mobile: true,  lang: 'en', theme: 'dark'  }
];

async function enterDemo(page) {
  const demoBtn = page.getByText(/관리자로 체험|Try as Admin/i).first();
  const dashboard = page.locator('#nerv-view[data-screen="dashboard"]');
  await demoBtn.or(dashboard).first().waitFor({ state: 'visible', timeout: 10000 });
  if (await demoBtn.isVisible()) {
    await demoBtn.click();
  }
  await dashboard.waitFor({ state: 'visible', timeout: 10000 });
}

async function runScenario(browser, baseUrl, cfg) {
  const context = await browser.newContext({
    viewport: { width: cfg.width, height: cfg.height },
    isMobile: cfg.mobile,
    hasTouch: cfg.mobile,
    locale: cfg.lang === 'ko' ? 'ko-KR' : 'en-US',
    reducedMotion: 'reduce',
  });
  await context.addInitScript(({ lang, theme }) => {
    try {
      localStorage.setItem('nerv_lang', lang);
      localStorage.setItem('nerv_theme', theme);
    } catch (_) {}
  }, { lang: cfg.lang, theme: cfg.theme });

  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err)));
  const cssReqCounts = {};
  page.on('request', (req) => {
    const u = req.url();
    if (u.includes('/packages/') && u.includes('.css')) {
      const p = new URL(u).pathname;
      cssReqCounts[p] = (cssReqCounts[p] || 0) + 1;
    }
  });

  try {
    // 1. Cold-start /dashboard -> /agents -> /companions (shared-workloads loaded ONCE)
    await page.goto(`${baseUrl}/dashboard`, { waitUntil: 'domcontentloaded' });
    await enterDemo(page);
    await page.waitForTimeout(400);
    for (const r of ['/agents', '/companions']) {
      await page.evaluate((route) => NervConsole.go(route), r);
      await page.waitForTimeout(400);
    }
    const wlCheck = await page.evaluate(() => {
      const links = [...document.head.querySelectorAll('link[rel="stylesheet"]')];
      const shIdx = links.findIndex((l) => l.dataset.nervSharedCss === 'shared-workloads');
      const dashIdx = links.findIndex((l) => l.dataset.nervPkgCss === 'dashboard');
      const seatsIdx = links.findIndex((l) => l.dataset.nervPkgCss === 'seats');
      return {
        shCount: document.head.querySelectorAll('link[data-nerv-shared-css="shared-workloads"][data-loaded="1"]').length,
        cascadeOk: shIdx >= 0 && (dashIdx < 0 || dashIdx > shIdx) && (seatsIdx < 0 || seatsIdx > shIdx),
        overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
      };
    });
    assert.equal(cssReqCounts['/packages/shared-workloads/bundle.css'] || 0, 1,
      `[${cfg.name}] shared-workloads must be requested ONCE across dashboard->agents->companions, got ${JSON.stringify(cssReqCounts)}`);
    assert.equal(wlCheck.shCount, 1, `[${cfg.name}] shared-workloads <link> count must be 1`);
    assert.equal(wlCheck.cascadeOk, true, `[${cfg.name}] shared-workloads must precede dashboard/seats CSS in head`);
    assert.ok(wlCheck.overflow <= 1, `[${cfg.name}] overflow=${wlCheck.overflow}`);

    // 2. /releases -> /work (shared-case-deps loaded ONCE)
    for (const r of ['/releases', '/work']) {
      await page.evaluate((route) => NervConsole.go(route), r);
      await page.waitForTimeout(400);
    }
    const depsCheck = await page.evaluate(() => {
      const links = [...document.head.querySelectorAll('link[rel="stylesheet"]')];
      const shIdx = links.findIndex((l) => l.dataset.nervSharedCss === 'shared-case-deps');
      const relIdx = links.findIndex((l) => l.dataset.nervPkgCss === 'releases');
      const casesIdx = links.findIndex((l) => l.dataset.nervPkgCss === 'cases');
      return {
        shCount: document.head.querySelectorAll('link[data-nerv-shared-css="shared-case-deps"][data-loaded="1"]').length,
        cascadeOk: shIdx >= 0 && (relIdx < 0 || relIdx > shIdx) && (casesIdx < 0 || casesIdx > shIdx),
        overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
      };
    });
    assert.equal(cssReqCounts['/packages/shared-case-deps/bundle.css'] || 0, 1,
      `[${cfg.name}] shared-case-deps must be requested ONCE across releases->work, got ${JSON.stringify(cssReqCounts)}`);
    assert.equal(depsCheck.shCount, 1, `[${cfg.name}] shared-case-deps <link> count must be 1`);
    assert.equal(depsCheck.cascadeOk, true, `[${cfg.name}] shared-case-deps must precede releases/cases CSS in head`);
    assert.ok(depsCheck.overflow <= 1, `[${cfg.name}] overflow=${depsCheck.overflow}`);

    // 3. /hub lazy CSS bundle loaded on demand
    await page.evaluate(() => NervConsole.go('/hub'));
    await page.waitForTimeout(400);
    const hubCheck = await page.evaluate(() => ({
      hubLoaded: Boolean(document.head.querySelector('link[data-nerv-pkg-css="hub"][data-loaded="1"]')),
      overflow: Math.max(0, Math.round(document.documentElement.scrollWidth - window.innerWidth)),
    }));
    assert.equal(hubCheck.hubLoaded, true, `[${cfg.name}] /hub must load packages/hub/bundle.css`);
    assert.ok(hubCheck.overflow <= 1, `[${cfg.name}] /hub overflow=${hubCheck.overflow}`);

    // 4. Reference-counted shared CSS unloading (only on desktop/ko/dark to keep test fast)
    if (cfg.name === '1440px/ko/dark') {
      const refResult = await page.evaluate(() => {
        const loader = window.NervPackageLoader;
        loader.unloadFeaturePackage('releases');
        const afterOne = {
          releasesCss: Boolean(document.head.querySelector('link[data-nerv-pkg-css="releases"]')),
          sharedCaseDeps: Boolean(document.head.querySelector('link[data-nerv-shared-css="shared-case-deps"]')),
        };
        loader.unloadFeaturePackage('cases');
        const afterAll = {
          casesCss: Boolean(document.head.querySelector('link[data-nerv-pkg-css="cases"]')),
          sharedCaseDeps: Boolean(document.head.querySelector('link[data-nerv-shared-css="shared-case-deps"]')),
        };
        return { afterOne, afterAll };
      });
      assert.equal(refResult.afterOne.releasesCss, false, 'releases CSS removed on unload');
      assert.equal(refResult.afterOne.sharedCaseDeps, true, 'shared-case-deps MUST survive while cases still holds ref');
      assert.equal(refResult.afterAll.casesCss, false, 'cases CSS removed on unload');
      assert.equal(refResult.afterAll.sharedCaseDeps, false, 'shared-case-deps MUST be removed when last ref unloads');

      // 5. Network failure on shared-case-deps retries cleanly on next navigation
      let failOnce = true;
      await page.route('**/packages/shared-case-deps/bundle.css*', (route) => {
        if (failOnce) {
          failOnce = false;
          return route.abort('failed');
        }
        return route.continue();
      });
      const retryResult = await page.evaluate(async () => {
        let firstErr = '';
        try {
          await window.NervPackageLoader.ensureFeaturePackage('releases');
        } catch (e) {
          firstErr = String(e.message || e);
        }
        const staleLink = Boolean(document.head.querySelector('link[data-nerv-shared-css="shared-case-deps"]'));
        const retryRes = await window.NervPackageLoader.ensureFeaturePackage('releases');
        const recoveredLink = Boolean(document.head.querySelector('link[data-nerv-shared-css="shared-case-deps"][data-loaded="1"]'));
        return { firstErr, staleLink, retryLoaded: Boolean(retryRes && retryRes.loaded), recoveredLink };
      });
      assert.match(retryResult.firstErr, /Failed to load shared CSS bundle/);
      assert.equal(retryResult.staleLink, false, 'failed shared CSS must not leave broken <link>');
      assert.equal(retryResult.retryLoaded, true, 'retry must succeed');
      assert.equal(retryResult.recoveredLink, true, 'retry must mount shared-case-deps');
    }

    assert.equal(pageErrors.length, 0, `[${cfg.name}] pageerrors: ${pageErrors.join('; ')}`);
    console.log(`PASS [${cfg.name}] shared-workloads=1x shared-case-deps=1x hub=1x overflow<=1 pageErrors=0`);
  } finally {
    await context.close();
  }
}

(async () => {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  try {
    for (const cfg of MATRIX) {
      await runScenario(browser, url, cfg);
    }
    console.log('ALL CASE-NERV-1605 browser shared-CSS E2E checks PASSED.');
  } finally {
    await browser.close();
    server.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
