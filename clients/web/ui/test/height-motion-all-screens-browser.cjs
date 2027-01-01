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

async function assertNoStaleHeightLocks(page, label) {
  const stale = await page.evaluate(() => {
    const bad = [];
    for (const el of document.querySelectorAll('.nerv-height-animating, [style*="height:"]')) {
      const cls = el.className || '';
      if (el.classList.contains('nerv-height-animating')) {
        bad.push({ tag: el.tagName, cls, height: el.style.height, overflow: el.style.overflow });
      }
    }
    const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
    return { bad, overflow };
  });
  assert.deepEqual(stale.bad, [], `${label}: stale .nerv-height-animating locks remain: ${JSON.stringify(stale.bad)}`);
  assert.equal(stale.overflow, false, `${label}: horizontal overflow detected`);
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });

  try {
    // 1. Desktop (1440) + Mobile (360, 390) normal motion across key screens
    for (const vp of [
      { name: 'desktop-1440', width: 1440, height: 900 },
      { name: 'mobile-390', width: 390, height: 844 },
      { name: 'mobile-360', width: 360, height: 780 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      await page.goto(url + basePath + '/dashboard', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('#nerv-view .dash-box').first().waitFor({ timeout: 12000 });
      await page.waitForTimeout(350);

      // Verify console-wide selector coverage + interrupt safety directly on NervSectionMotion
      const engineCheck = await page.evaluate(async () => {
        const M = window.NervSectionMotion;
        if (!M) return { ok: false, reason: 'missing NervSectionMotion' };
        const probes = [
          'flow-panel', 'card', 'cost-section', 'cost-results', 'work-list',
          'case-detail-section', 'rel-card', 'inbox-card', 'inbox-drawer-body',
          'agents-results', 'hub-list', 'settings-section'
        ];
        const missing = [];
        for (const cls of probes) {
          const el = document.createElement('div');
          el.className = cls;
          if (!M.isHeightAnimatableSection(el)) missing.push(cls);
        }
        // Test rapid interrupt cleanup
        const host = document.createElement('div');
        host.className = 'flow-panel';
        host.style.width = '300px';
        const inner = document.createElement('div');
        inner.style.height = '80px';
        host.appendChild(inner);
        document.body.appendChild(host);
        const s1 = M.animateHeightChange(host, () => { inner.style.height = '220px'; }, { durationMs: 140, allowDuringFormEdit: true });
        await new Promise(r => setTimeout(r, 40));
        const midClass = host.classList.contains('nerv-height-animating');
        const s2 = M.animateHeightChange(host, () => { inner.style.height = '120px'; }, { durationMs: 140, allowDuringFormEdit: true });
        await new Promise(r => setTimeout(r, 280));
        const after = {
          height: host.style.height,
          overflow: host.style.overflow,
          transition: host.style.transition,
          animating: host.classList.contains('nerv-height-animating'),
          rectH: Math.round(host.getBoundingClientRect().height),
        };
        host.remove();
        return { ok: missing.length === 0, missing, s1, midClass, s2, after };
      });
      assert.equal(engineCheck.ok, true, `${vp.name}: missing selectors ${JSON.stringify(engineCheck.missing)}`);
      assert.equal(engineCheck.s1, true, `${vp.name}: first height animation must start`);
      assert.equal(engineCheck.midClass, true, `${vp.name}: mid-flight class must be active`);
      assert.equal(engineCheck.s2, true, `${vp.name}: interrupt re-interpolation must start`);
      assert.equal(engineCheck.after.height, '', `${vp.name}: inline height must clear after animation`);
      assert.equal(engineCheck.after.overflow, '', `${vp.name}: inline overflow must clear after animation`);
      assert.equal(engineCheck.after.transition, '', `${vp.name}: inline transition must clear after animation`);
      assert.equal(engineCheck.after.animating, false, `${vp.name}: animating class must clear`);

      // /cost: filter interaction animates height & cleans up
      await page.evaluate(() => window.NervConsole?.go?.('/cost'));
      await page.locator('[data-panel-key="cost-sec-seat"]').waitFor({ timeout: 12000 });
      await page.waitForTimeout(300);
      await page.locator('#cost-period-7d').click();
      await page.waitForTimeout(450);
      await assertNoStaleHeightLocks(page, `${vp.name}/cost-7d`);

      // /work: expand/collapse inline runs panel animates card height & cleans up
      await page.evaluate(() => window.NervConsole?.go?.('/work'));
      await page.locator('#nerv-view .work-view').waitFor({ timeout: 12000 });
      await page.waitForTimeout(400);
      const expandBtn = page.locator('.work-expand-runs-btn').first();
      if (await expandBtn.isVisible({ timeout: 2000 }).catch(() => false)) {
        await expandBtn.click();
        await page.waitForTimeout(450);
        await assertNoStaleHeightLocks(page, `${vp.name}/work-expand`);
        await expandBtn.click();
        await page.waitForTimeout(450);
        await assertNoStaleHeightLocks(page, `${vp.name}/work-collapse`);
      }

      // /releases, /companions, /settings: verify no stale locks or overflow across KO/EN × dark/light
      for (const route of ['/releases', '/companions', '/settings']) {
        await page.evaluate((r) => window.NervConsole?.go?.(r), route);
        await page.waitForTimeout(400);
        await assertNoStaleHeightLocks(page, `${vp.name}${route}`);
      }

      // KO/EN × dark/light check on /cost
      await page.evaluate(() => window.NervConsole?.go?.('/cost'));
      await page.locator('[data-panel-key="cost-sec-seat"]').waitFor({ timeout: 12000 });
      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            document.documentElement.setAttribute('color-theme', theme);
          }, { lg, theme });
          await page.waitForTimeout(150);
          await assertNoStaleHeightLocks(page, `${vp.name}/${lg}/${theme}`);
        }
      }

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: console-wide height motion & cleanup verified`);
    }

    // 2. prefers-reduced-motion: reduce must skip height animation immediately with zero inline locks
    const reducedCtx = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      locale: 'ko-KR',
      reducedMotion: 'reduce',
    });
    const rPage = await reducedCtx.newPage();
    await rPage.goto(url + basePath + '/dashboard', { waitUntil: 'domcontentloaded' });
    const demoBtn = rPage.getByText('관리자로 체험', { exact: true });
    if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
      await demoBtn.click();
    }
    await rPage.locator('#nerv-view .dash-box').first().waitFor({ timeout: 12000 });
    const reducedResult = await rPage.evaluate(() => {
      const M = window.NervSectionMotion;
      const host = document.createElement('div');
      host.className = 'flow-panel';
      const inner = document.createElement('div');
      inner.style.height = '60px';
      host.appendChild(inner);
      document.body.appendChild(host);
      const started = M.animateHeightChange(host, () => { inner.style.height = '200px'; }, { allowDuringFormEdit: true });
      const innerH = Math.round(inner.getBoundingClientRect().height);
      const res = {
        started,
        height: host.style.height,
        overflow: host.style.overflow,
        animating: host.classList.contains('nerv-height-animating'),
        rectH: Math.round(host.getBoundingClientRect().height),
        innerH,
      };
      host.remove();
      return res;
    });
    assert.equal(reducedResult.started, false, 'reduced-motion must skip height animation');
    assert.equal(reducedResult.height, '', 'reduced-motion must leave inline height empty');
    assert.equal(reducedResult.overflow, '', 'reduced-motion must leave inline overflow empty');
    assert.equal(reducedResult.animating, false, 'reduced-motion must not set animating class');
    assert.equal(reducedResult.innerH, 200, 'reduced-motion must still apply DOM mutation immediately');
    assert.ok(reducedResult.rectH >= 200, 'reduced-motion host height must reflect expanded content immediately');
    await reducedCtx.close();
    console.log('PASS reduced-motion: immediate transition with zero inline locks verified');
  } finally {
    await browser.close();
    server.close();
  }
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
