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

function buildScenarioReleases(scenario) {
  const base = [];
  for (let i = 0; i < 91; i++) {
    const ver = i === 0 ? 'v0.2.0' : (i === 50 ? 'v0.10.100' : `v0.10.${i}`);
    base.push({
      archived: i < 80,
      release: {
        release_id: `REL-SKIP-${i}`,
        version: ver,
        state: 'released',
        zone: 'secure',
        target_repo_id: 'orders-service',
        updated_at: `2026-12-01T00:${String(i % 60).padStart(2, '0')}:00Z`,
        deployment_receipts: [{ stage_id: 'prod', version: ver, deployed_at: `2026-12-01T00:${String(i % 60).padStart(2, '0')}:00Z` }],
      },
      readiness: i < 6 ? { blockers: [`stale-gate-${i}`] } : { blockers: [] },
      back_merge: { status: 'skipped', reason: 'no release branch' },
    });
  }
  for (let i = 0; i < 5; i++) {
    const ver = `v0.10.${108 + i}`;
    base.push({
      archived: i < 3,
      release: {
        release_id: `REL-MERGED-${i}`,
        version: ver,
        state: 'released',
        zone: 'secure',
        target_repo_id: 'orders-service',
        updated_at: `2026-12-30T1${i}:00:00Z`,
        deployment_receipts: [{ stage_id: 'prod', version: ver, deployed_at: `2026-12-30T1${i}:00:00Z` }],
      },
      readiness: { blockers: ['stale-after-merge'] },
      back_merge: { status: 'merged' },
    });
  }
  if (scenario === 'single-active') {
    base.push({
      archived: false,
      release: {
        release_id: 'REL-2026.12.31-v0.10.113',
        version: 'v0.10.113',
        state: 'testing',
        zone: 'secure',
        target_repo_id: 'orders-service',
        updated_at: '2026-12-31T10:00:00Z',
      },
      readiness: { blockers: [] },
    });
  } else if (scenario === 'multi-with-backmerge') {
    base.push(
      {
        archived: false,
        release: {
          release_id: 'REL-BM-FAIL',
          version: 'v0.10.110',
          state: 'released',
          zone: 'secure',
          target_repo_id: 'orders-service',
          updated_at: '2026-12-29T10:00:00Z',
        },
        readiness: { blockers: ['stale-readiness'] },
        back_merge: { status: 'failed', reason: 'merge conflict on main', attempts: 2 },
      },
      {
        archived: false,
        release: {
          release_id: 'REL-BM-RUN',
          version: 'v0.10.112',
          state: 'released',
          zone: 'secure',
          target_repo_id: 'orders-service',
          updated_at: '2026-12-30T20:00:00Z',
        },
        back_merge: { status: 'running' },
      },
      {
        archived: false,
        release: {
          release_id: 'REL-2026.12.31-v0.10.113',
          version: 'v0.10.113',
          state: 'testing',
          zone: 'secure',
          target_repo_id: 'orders-service',
          updated_at: '2026-12-31T10:00:00Z',
        },
        readiness: { blockers: [] },
      }
    );
  }
  return base;
}

async function main() {
  const rootDir = fs.existsSync(path.join(DEMO_DIR, 'index.html'))
    ? DEMO_DIR
    : (fs.existsSync(path.join(FALLBACK_DEMO_DIR, 'index.html')) ? FALLBACK_DEMO_DIR : BUILD_DIR);
  const basePath = rootDir === DEMO_DIR ? '/nerv-demo' : '';
  const { server, url } = await startStaticServer(rootDir);
  const browser = await chromium.launch({ headless: true });
  const mockSrc = fs.readFileSync(path.resolve(__dirname, '../demo/demo-mock.js'), 'utf8');

  const datasets = {
    'single-active': buildScenarioReleases('single-active'),
    'zero-active': buildScenarioReleases('zero-active'),
    'multi-with-backmerge': buildScenarioReleases('multi-with-backmerge'),
  };

  try {
    for (const vp of [
      { name: 'desktop-1440', width: 1440, height: 900 },
      { name: 'mobile-390', width: 390, height: 844 },
    ]) {
      const ctx = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, locale: 'ko-KR' });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', err => pageErrors.push(err.message));

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function inject1537Releases() {
          const origFetch = window.fetch;
          const sets = ${JSON.stringify(datasets)};
          window.__rel1537Scenario = 'single-active';
          window.fetch = async (input, init) => {
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (u.pathname.endsWith('/api/releases')) {
              const sc = window.__rel1537Scenario;
              if (sc === 'error-500') {
                return new Response(JSON.stringify({ error: 'releases backend unavailable' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
              }
              const res = await origFetch(input, init);
              const data = await res.clone().json();
              data.releases = sets[sc] || [];
              data.warnings = [];
              return new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } });
            }
            return origFetch(input, init);
          };
        })();`,
      }));

      await page.goto(url + basePath + '/dashboard', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.getByText('관리자로 체험', { exact: true });
      if (await demoBtn.isVisible({ timeout: 3000 }).catch(() => false)) {
        await demoBtn.click();
      }
      await page.locator('.dash-releases .dash-release-focus-version').waitFor({ timeout: 12000 });
      await page.waitForTimeout(300);

      const readRelState = () => page.evaluate(() => {
        const sec = document.querySelector('.dash-releases');
        const counts = Array.from(sec?.querySelectorAll('.dash-section-count') || []).map(el => el.textContent.trim());
        const focusVer = sec?.querySelector('.dash-release-focus-version')?.textContent?.trim() || '';
        const others = Array.from(sec?.querySelectorAll('.dash-release-other-ver') || []).map(el => el.textContent.trim());
        const hasEmpty = Boolean(sec?.querySelector('.dash-release-empty'));
        const recentLive = Array.from(sec?.querySelectorAll('.dash-release-recent-live .dash-release-ver') || []).map(el => el.textContent.trim());
        const hasError = Boolean(sec?.querySelector('.dash-error-state'));
        const text = sec?.innerText || '';
        const overflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        return { counts, focusVer, others, hasEmpty, recentLive, hasError, text, overflow };
      });

      // Scenario 1: 96 completed (91 skipped + 5 merged) + 1 active v0.10.113
      const s1 = await readRelState();
      assert.deepEqual(s1.counts, ['1'], `${vp.name} single-active: must show count 1 and 0 blocked (got ${JSON.stringify(s1.counts)})`);
      assert.equal(s1.focusVer, 'v0.10.113', `${vp.name} single-active: top focus version must be v0.10.113`);
      assert.deepEqual(s1.others, [], `${vp.name} single-active: must not show others strip`);
      assert.deepEqual(s1.recentLive, [], `${vp.name} single-active: must not show recent-live strip while active release exists`);
      assert.equal(s1.text.includes('v0.2.0'), false, `${vp.name} single-active: archived v0.2.0 must not appear`);
      assert.equal(s1.text.includes('v0.10.100'), false, `${vp.name} single-active: skipped v0.10.100 must not appear`);
      assert.equal(s1.overflow, false, `${vp.name} single-active: overflow`);

      // Scenario 2: 0 active releases -> empty state + recent-live summary
      await page.evaluate(() => {
        window.__rel1537Scenario = 'zero-active';
        window.NervConsole?.go?.('/work');
      });
      await page.waitForTimeout(200);
      await page.evaluate(() => window.NervConsole?.go?.('/dashboard'));
      await page.locator('.dash-releases .dash-release-empty').waitFor({ timeout: 10000 });
      await page.waitForTimeout(200);
      const s2 = await readRelState();
      assert.deepEqual(s2.counts, [], `${vp.name} zero-active: count badge must be absent`);
      assert.equal(s2.focusVer, '', `${vp.name} zero-active: no focus card`);
      assert.equal(s2.hasEmpty, true, `${vp.name} zero-active: empty state visible`);
      assert.ok(s2.recentLive.includes('v0.10.112'), `${vp.name} zero-active: recent live summary must show latest deployed v0.10.112 (got ${JSON.stringify(s2.recentLive)})`);
      assert.equal(s2.overflow, false, `${vp.name} zero-active: overflow`);

      // Scenario 3: multiple active + failed/running back-merges
      await page.evaluate(() => {
        window.__rel1537Scenario = 'multi-with-backmerge';
        window.NervConsole?.go?.('/work');
      });
      await page.waitForTimeout(200);
      await page.evaluate(() => window.NervConsole?.go?.('/dashboard'));
      await page.locator('.dash-releases .dash-release-others-strip').waitFor({ timeout: 10000 });
      await page.waitForTimeout(200);
      const s3 = await readRelState();
      assert.equal(s3.counts[0], '3', `${vp.name} multi: must count 3 active/backmerge releases (got ${JSON.stringify(s3.counts)})`);
      assert.match(s3.counts[1] || '', /1/, `${vp.name} multi: blocked badge must count only 1 failed back-merge, excluding 96 historical releases (got ${JSON.stringify(s3.counts)})`);
      assert.equal(s3.focusVer, 'v0.10.110', `${vp.name} multi: failed back-merge v0.10.110 must rank first`);
      assert.deepEqual(s3.others, ['v0.10.113', 'v0.10.112'], `${vp.name} multi: others must list v0.10.113 then v0.10.112`);
      assert.equal(s3.overflow, false, `${vp.name} multi: overflow`);

      for (const lg of ['ko', 'en']) {
        for (const theme of ['dark', 'light']) {
          await page.evaluate(({ lg, theme }) => {
            if (typeof window.NervConsole?.setLang === 'function') window.NervConsole.setLang(lg);
            document.documentElement.setAttribute('color-theme', theme);
          }, { lg, theme });
          await page.waitForTimeout(120);
          const sTheme = await readRelState();
          assert.equal(sTheme.focusVer, 'v0.10.110', `${vp.name}/${lg}/${theme}: focus version must persist`);
          assert.equal(sTheme.overflow, false, `${vp.name}/${lg}/${theme}: overflow`);
        }
      }

      // Scenario 4: /api/releases 500 error -> inline error state + retry
      await page.evaluate(() => {
        window.__rel1537Scenario = 'error-500';
        window.NervConsole?.go?.('/work');
      });
      await page.waitForTimeout(200);
      await page.evaluate(() => window.NervConsole?.go?.('/dashboard'));
      await page.locator('.dash-releases .dash-error-state').waitFor({ timeout: 10000 });
      await page.waitForTimeout(200);
      const s4 = await readRelState();
      assert.equal(s4.hasError, true, `${vp.name} error-500: must show error state`);
      assert.equal(s4.overflow, false, `${vp.name} error-500: overflow`);

      assert.deepEqual(pageErrors, [], `${vp.name}: unexpected pageerror: ${pageErrors.join('; ')}`);
      await ctx.close();
      console.log(`PASS ${vp.name}: 1537 release filtering verified (96->1 v0.10.113, 0->recent-live v0.10.112, multi+backmerge=3, error-500=ok)`);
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
