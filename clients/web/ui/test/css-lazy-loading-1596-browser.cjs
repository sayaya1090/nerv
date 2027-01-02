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

async function enterDemo(page) {
  const demoBtn = page.getByText('관리자로 체험', { exact: true });
  if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
    await demoBtn.click();
  }
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html')) ? DEMO_DIR : BUILD_DIR;
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const report = {
    directEntryAndNoFouc: [],
    deduplication: null,
    loadFailureRetry: null,
    permissionRevokeCleanup: null,
    staleI18nGenerationRace: null,
  };

  try {
    // 1. Direct entry + first-render style presence (no FOUC) on desktop (1440px) & mobile (390px)
    const routes = [
      { route: '/cost', pkgId: 'cost', waitSel: '[data-panel-key="cost-sec-seat"] .scheduler-grid', checkStyle: 'grid' },
      { route: '/dashboard', pkgId: 'dashboard', waitSel: '#nerv-view[data-screen="dashboard"] .dash-flow .dash-metrics', checkStyle: 'dash' },
      { route: '/companions', pkgId: 'seats', waitSel: '#nerv-view[data-screen="seats"]', checkStyle: 'screen' },
      { route: '/releases', pkgId: 'releases', waitSel: '#nerv-view[data-screen="releases"]', checkStyle: 'screen' },
      { route: '/work', pkgId: 'cases', waitSel: '#nerv-view[data-screen="cases"]', checkStyle: 'screen' },
    ];

    for (const vp of [
      { name: 'desktop', width: 1440, height: 900 },
      { name: 'mobile', width: 390, height: 844 },
    ]) {
      for (const r of routes) {
        const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
        const page = await ctx.newPage();
        const pageErrors = [];
        page.on('pageerror', (e) => pageErrors.push(e.message));

        await page.goto(url + r.route, { waitUntil: 'domcontentloaded' });
        await enterDemo(page);
        await page.locator(r.waitSel).first().waitFor({ timeout: 12000 });

        const state = await page.evaluate((info) => {
          const link = document.head.querySelector(`link[data-nerv-pkg-css="${info.pkgId}"]`);
          const grid = document.querySelector('[data-panel-key="cost-sec-seat"] .scheduler-grid');
          const dashMetrics = document.querySelector('#nerv-view[data-screen="dashboard"] .dash-flow .dash-metrics');
          const view = document.querySelector('#nerv-view');
          return {
            linkLoaded: Boolean(link && link.dataset.loaded === '1'),
            linkHref: link ? link.getAttribute('href') : '',
            gridDisplay: grid ? getComputedStyle(grid).display : '',
            dashMetricsDisplay: dashMetrics ? getComputedStyle(dashMetrics).display : '',
            viewWidth: view ? Math.round(view.getBoundingClientRect().width) : 0,
            overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
          };
        }, r);

        assert.equal(state.linkLoaded, true, `${vp.name} ${r.route}: expected <link data-nerv-pkg-css="${r.pkgId}" data-loaded="1"> before/at first paint`);
        if (r.checkStyle === 'grid') {
          assert.equal(state.gridDisplay, 'grid', `${vp.name} /cost: .scheduler-grid must be grid`);
        }
        if (r.checkStyle === 'dash') {
          assert.equal(state.dashMetricsDisplay, 'grid', `${vp.name} /dashboard: .dash-flow .dash-metrics must be grid (packages/dashboard/bundle.css applied)`);
        }
        assert.equal(state.overflow, false, `${vp.name} ${r.route}: must not overflow horizontally`);
        assert.deepEqual(pageErrors, [], `${vp.name} ${r.route}: pageErrors=${JSON.stringify(pageErrors)}`);

        report.directEntryAndNoFouc.push({
          vp: vp.name,
          route: r.route,
          pkgId: r.pkgId,
          linkLoaded: state.linkLoaded,
          overflow: state.overflow,
        });
        await ctx.close();
      }
    }

    // 2. Route round-trip + concurrent deduplication (0 duplicate network requests)
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', (e) => pageErrors.push(e.message));
      const cssReqCounts = new Map();
      page.on('request', (req) => {
        const u = req.url();
        const m = u.match(/\/packages\/([^/]+)\/bundle\.css/);
        if (m) cssReqCounts.set(m[1], (cssReqCounts.get(m[1]) || 0) + 1);
      });

      await page.goto(url + '/cost', { waitUntil: 'domcontentloaded' });
      await enterDemo(page);
      await page.locator('[data-panel-key="cost-sec-seat"] .scheduler-grid').waitFor({ timeout: 12000 });

      // Navigate across routes and revisit /cost & /dashboard
      for (const target of ['/dashboard', '/companions', '/releases', '/cost', '/dashboard']) {
        await page.evaluate((p) => {
          window.history.pushState({}, '', p);
          window.dispatchEvent(new PopStateEvent('popstate'));
        }, target);
        await page.waitForTimeout(450);
      }
      // Also trigger concurrent ensureFeaturePackage calls for already-loaded packages (dashboard & seats)
      const dedupRes = await page.evaluate(async () => {
        const [a, b] = await Promise.all([
          window.NervPackageLoader.ensureFeaturePackage('dashboard'),
          window.NervPackageLoader.ensureFeaturePackage('dashboard'),
        ]);
        const [c, d] = await Promise.all([
          window.NervPackageLoader.ensureFeaturePackage('seats'),
          window.NervPackageLoader.ensureFeaturePackage('seats'),
        ]);
        return { a, b, c, d, metrics: window.NervPackageLoader.getMetrics() };
      });

      const countsObj = Object.fromEntries(cssReqCounts.entries());
      for (const [pkg, cnt] of cssReqCounts.entries()) {
        assert.equal(cnt, 1, `Duplicate CSS request detected for ${pkg}: count=${cnt}`);
      }
      assert.equal(dedupRes.a.deduped, true, `expected dedupRes.a.deduped=true, got ${JSON.stringify(dedupRes)}`);
      assert.equal(dedupRes.c.deduped, true, `expected dedupRes.c.deduped=true, got ${JSON.stringify(dedupRes)}`);
      assert.ok(dedupRes.metrics.deduped >= 4, `expected deduped >= 4, got ${dedupRes.metrics.deduped}`);
      assert.deepEqual(pageErrors, [], `dedup pageErrors=${JSON.stringify(pageErrors)}`);
      report.deduplication = { cssReqCounts: countsObj, dedupedMetric: dedupRes.metrics.deduped };
      await ctx.close();
    }

    // 3. Simulated 1st CSS load failure -> retry succeeds (seats split CSS bundle)
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      let seatsCssAttempts = 0;
      await page.route('**/packages/seats/bundle.css*', (route) => {
        seatsCssAttempts++;
        if (seatsCssAttempts === 1) {
          return route.abort('failed');
        }
        return route.continue();
      });

      await page.goto(url + '/dashboard', { waitUntil: 'domcontentloaded' });
      await enterDemo(page);
      await page.locator('#nerv-view[data-screen="dashboard"]').waitFor({ timeout: 12000 });

      const retryResult = await page.evaluate(async () => {
        let firstFailed = false;
        let firstErr = '';
        try {
          await window.NervPackageLoader.ensureFeaturePackage('seats');
        } catch (err) {
          firstFailed = true;
          firstErr = String(err && err.message || err);
        }
        const linkAfterFail = document.head.querySelector('link[data-nerv-pkg-css="seats"]');
        const secondRes = await window.NervPackageLoader.ensureFeaturePackage('seats');
        const linkAfterRetry = document.head.querySelector('link[data-nerv-pkg-css="seats"]');
        return {
          firstFailed,
          firstErr,
          linkRemovedAfterFail: linkAfterFail === null,
          secondLoaded: Boolean(secondRes && secondRes.loaded),
          linkLoadedAfterRetry: Boolean(linkAfterRetry && linkAfterRetry.dataset.loaded === '1'),
          failuresMetric: window.NervPackageLoader.getMetrics().failures,
        };
      });

      assert.equal(seatsCssAttempts, 2, `expected 2 attempts (1 fail + 1 retry), got ${seatsCssAttempts}`);
      assert.equal(retryResult.firstFailed, true, '1st CSS load must reject on network failure');
      assert.equal(retryResult.linkRemovedAfterFail, true, 'failed <link> must be removed from head');
      assert.equal(retryResult.secondLoaded, true, '2nd attempt (retry) must succeed');
      assert.equal(retryResult.linkLoadedAfterRetry, true, 'retried <link> must be mounted with data-loaded="1"');
      assert.ok(retryResult.failuresMetric >= 1);
      report.loadFailureRetry = { seatsCssAttempts, ...retryResult };
      await ctx.close();
    }

    // 4. Permission change / disable cleanup in live browser (seats split CSS bundle)
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      let seatsCssRequestsAfterDisable = 0;
      let trackingDisabled = false;
      page.on('request', (req) => {
        if (trackingDisabled && req.url().includes('/packages/seats/bundle.css')) {
          seatsCssRequestsAfterDisable++;
        }
      });

      await page.goto(url + '/companions', { waitUntil: 'domcontentloaded' });
      await enterDemo(page);
      await page.locator('#nerv-view[data-screen="seats"]').waitFor({ timeout: 12000 });

      trackingDisabled = true;
      const permRes = await page.evaluate(async () => {
        const beforeLoaded = Boolean(document.head.querySelector('link[data-nerv-pkg-css="seats"][data-loaded="1"]'));
        window.NervExtensions.setPluginEnabled('seats', false);
        window.NervPackageLoader.unloadFeaturePackage('seats');
        const linkAfterUnload = document.head.querySelector('link[data-nerv-pkg-css="seats"]');
        const skippedRes = await window.NervPackageLoader.ensureFeaturePackage('seats');
        const unloadsMetric = window.NervPackageLoader.getMetrics().unloads;

        // Re-enable and verify clean reload
        window.NervExtensions.setPluginEnabled('seats', true);
        const reloadRes = await window.NervPackageLoader.ensureFeaturePackage('seats');
        const linkAfterReenable = document.head.querySelector('link[data-nerv-pkg-css="seats"]');
        return {
          beforeLoaded,
          removedOnDisable: linkAfterUnload === null,
          skippedRes,
          unloadsMetric,
          reloadedAfterReenable: Boolean(reloadRes && reloadRes.loaded && linkAfterReenable && linkAfterReenable.dataset.loaded === '1'),
        };
      });

      assert.equal(permRes.beforeLoaded, true);
      assert.equal(permRes.removedOnDisable, true, 'CSS <link> must be removed on disable/revoke');
      assert.equal(permRes.skippedRes.skipped, true);
      assert.equal(permRes.skippedRes.reason, 'disabled');
      assert.ok(permRes.unloadsMetric >= 1);
      assert.equal(permRes.reloadedAfterReenable, true);
      assert.equal(seatsCssRequestsAfterDisable, 1, 'only 1 request expected (after re-enable, 0 while disabled)');
      report.permissionRevokeCleanup = { ...permRes, seatsCssRequestsAfterDisable };
      await ctx.close();
    }

    // 5. Stale delayed i18n race after disable -> re-enable must mount 1 CSS link & apply real styles
    {
      const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', (e) => pageErrors.push(e.message));

      let holdFirstI18n = true;
      let releaseFirstI18n = null;
      const firstI18nArrived = new Promise((resolve) => {
        page.route('**/packages/seats/i18n.*.json*', async (route) => {
          if (holdFirstI18n) {
            holdFirstI18n = false;
            resolve();
            await new Promise((r) => { releaseFirstI18n = r; });
            return route.fulfill({ status: 200, contentType: 'application/json', body: '{"seats.stale_test":"old"}' });
          }
          return route.fulfill({ status: 200, contentType: 'application/json', body: '{"seats.fresh_test":"new"}' });
        });
      });

      await page.goto(url + '/dashboard', { waitUntil: 'domcontentloaded' });
      await enterDemo(page);
      await page.locator('#nerv-view[data-screen="dashboard"]').waitFor({ timeout: 12000 });

      // Start seats load (CSS succeeds quickly, i18n is held)
      await page.evaluate(() => {
        window.__p0Seats = window.NervPackageLoader.ensureFeaturePackage('seats');
      });
      await firstI18nArrived;
      await page.waitForFunction(() => document.head.querySelectorAll('link[data-nerv-pkg-css="seats"][data-loaded="1"]').length === 1);

      // Disable seats while i18n is still in flight -> removes CSS link & bumps generation
      const linksAfterDisable = await page.evaluate(() => {
        window.NervExtensions.setPluginEnabled('seats', false);
        return document.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length;
      });
      assert.equal(linksAfterDisable, 0, 'disable must remove seats CSS link');

      // Release delayed old i18n response & await old promise
      releaseFirstI18n();
      const afterStaleSettle = await page.evaluate(async () => {
        const r0 = await window.__p0Seats;
        return {
          r0,
          linkCount: document.head.querySelectorAll('link[data-nerv-pkg-css="seats"]').length,
          loadedIds: window.NervPackageLoader.getMetrics().loadedIds,
        };
      });
      assert.equal(afterStaleSettle.r0.skipped, true, 'stale load must resolve as skipped/unloaded');
      assert.equal(afterStaleSettle.linkCount, 0, 'stale i18n must not leave any seats CSS link');
      assert.equal(afterStaleSettle.loadedIds.includes('seats'), false, 'stale i18n must not mark seats loaded');

      // Re-enable seats and ensureFeaturePackage -> must NOT dedupe with 0 links; must load 1 link & apply styles
      const afterReenable = await page.evaluate(async () => {
        window.NervExtensions.setPluginEnabled('seats', true);
        const r1 = await window.NervPackageLoader.ensureFeaturePackage('seats');
        const links = Array.from(document.head.querySelectorAll('link[data-nerv-pkg-css="seats"][data-loaded="1"]'));
        const rulesCount = links[0] && links[0].sheet ? links[0].sheet.cssRules.length : 0;
        // Probe a rule from 26-companions-workloads.css (inside packages/seats/bundle.css)
        const probe = document.createElement('div');
        probe.className = 'seat-hub-kpi-grid';
        document.body.appendChild(probe);
        const computedDisplay = getComputedStyle(probe).display;
        probe.remove();
        return {
          r1,
          linkCount: links.length,
          rulesCount,
          computedDisplay,
        };
      });
      assert.equal(afterReenable.r1.loaded, true);
      assert.equal(afterReenable.r1.deduped, false, 're-enabled seats must reload CSS, not return deduped:true');
      assert.equal(afterReenable.linkCount, 1, 're-enabled seats must have exactly 1 loaded CSS link');
      assert.ok(afterReenable.rulesCount > 0, `re-enabled seats stylesheet must have active CSS rules (got ${afterReenable.rulesCount})`);
      assert.equal(afterReenable.computedDisplay, 'grid', `expected .seat-hub-kpi-grid display:grid from seats bundle.css (got ${afterReenable.computedDisplay})`);
      assert.deepEqual(pageErrors, [], `stale race pageErrors=${JSON.stringify(pageErrors)}`);
      report.staleI18nGenerationRace = { linksAfterDisable, afterStaleSettle, afterReenable };
      await ctx.close();
    }

    console.log(JSON.stringify({ status: 'PASS', ...report }, null, 2));
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
