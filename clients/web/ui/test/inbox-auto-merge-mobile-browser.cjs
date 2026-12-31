'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require('playwright');

const uiRoot = path.resolve(__dirname, '..');
const demoDist = path.join(uiRoot, 'demo', 'dist');

function mimeType(filePath) {
  const ext = path.extname(filePath).toLowerCase();
  if (ext === '.html') return 'text/html; charset=utf-8';
  if (ext === '.js' || ext === '.mjs') return 'application/javascript; charset=utf-8';
  if (ext === '.css') return 'text/css; charset=utf-8';
  if (ext === '.json') return 'application/json; charset=utf-8';
  if (ext === '.svg') return 'image/svg+xml';
  if (ext === '.wasm') return 'application/wasm';
  return 'application/octet-stream';
}

function startStaticServer(rootDir) {
  return new Promise(resolve => {
    const server = http.createServer((req, res) => {
      const cleanPath = (req.url || '/').split('?')[0];
      let filePath = path.join(rootDir, cleanPath === '/' ? 'index.html' : cleanPath);
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(rootDir, 'index.html');
      }
      res.writeHead(200, { 'Content-Type': mimeType(filePath) });
      fs.createReadStream(filePath).pipe(res);
    });
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, url: `http://127.0.0.1:${server.address().port}` });
    });
  });
}

async function main() {
  if (!fs.existsSync(path.join(demoDist, 'index.html'))) {
    throw new Error(`demo/dist not found at ${demoDist}; run demo/build-demo.mjs first`);
  }
  const mockSrc = fs.readFileSync(path.join(demoDist, 'demo-mock.js'), 'utf8');
  const { server, url } = await startStaticServer(demoDist);
  const browser = await chromium.launch({ headless: true });

  const viewports = [
    { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko', isMobile: true },
    { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en', isMobile: true },
    { name: 'mobile-360-dark-ko', width: 360, height: 800, theme: 'dark', lang: 'ko', isMobile: true },
    { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko', isMobile: false },
  ];

  try {
    for (const vp of viewports) {
      const ctx = await browser.newContext({
        viewport: { width: vp.width, height: vp.height },
        locale: vp.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.addInitScript(({ theme, lang }) => {
        try {
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.lang', lang);
        } catch (_) {}
      }, { theme: vp.theme, lang: vp.lang });

      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + `\n;(function seed1459CaseProposal() {
          const origFetch = window.fetch;
          window.fetch = async (input, init) => {
            const res = await origFetch(input, init);
            const u = new URL(typeof input === 'string' ? input : input.url, location.href);
            if (!res.ok || u.pathname !== '/api/inbox') return res;
            const body = await res.json();
            const propId = 'dec-prop-1459';
            const caseId = 'CASE-1459-TEST';
            body.items = [
              {
                decision_id: propId,
                case_id: caseId,
                kind: 'case_propose',
                state: 'pending',
                headline: 'Auto-merge mobile margin check',
                summary: 'Auto-merge mobile margin check',
                options: [{ option_id: 'admit_case', label: '승인' }],
                created_at: '2026-12-31T01:00:00Z'
              },
              ...(body.items || [])
            ];
            body.proposal_drafts = Object.assign({}, body.proposal_drafts || {}, {
              [propId]: { goal: 'Check auto-merge toggle layout', max_minutes: 45, target_release_id: '', auto_merge_on_verify: false }
            });
            return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
          };
        })();`
      }));

      // Cold start directly on /inbox (packages/projects/bundle.css must NOT be loaded)
      await page.goto(url + '/inbox', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.locator('[data-demo-role="admin"], .demo-role-card').first();
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      } else {
        const koBtn = page.getByText('관리자로 체험', { exact: true });
        if (await koBtn.isVisible({ timeout: 2000 }).catch(() => false)) await koBtn.click();
      }

      const card = page.locator('[data-decision-id="dec-prop-1459"]');
      await card.waitFor({ timeout: 10000 });
      const details = card.locator('details.case-proposal-edit-details');
      await details.locator('> summary').click();
      const toggle = details.locator('.case-auto-merge-toggle.is-compact');
      await toggle.waitFor({ state: 'visible', timeout: 5000 });

      const metrics = await page.evaluate(() => {
        const projectsBundleLoaded = Array.from(document.querySelectorAll('link[rel="stylesheet"]'))
          .some(l => (l.getAttribute('href') || '').includes('packages/projects/'));
        const cardEl = document.querySelector('[data-decision-id="dec-prop-1459"]');
        const groupEl = cardEl.querySelector('.case-release-options-group');
        const toggleEl = cardEl.querySelector('.case-auto-merge-toggle.is-compact');
        const leadEl = toggleEl.querySelector('.case-auto-merge-lead');
        const switchEl = toggleEl.querySelector('md-switch');
        const gcs = getComputedStyle(groupEl);
        const tcs = getComputedStyle(toggleEl);
        const tRect = toggleEl.getBoundingClientRect();
        const lRect = leadEl.getBoundingClientRect();
        const sRect = switchEl.getBoundingClientRect();
        return {
          projectsBundleLoaded,
          groupDisplay: gcs.display,
          groupRowGap: parseFloat(gcs.rowGap) || 0,
          groupMarginTop: parseFloat(gcs.marginTop) || 0,
          groupMarginBottom: parseFloat(gcs.marginBottom) || 0,
          toggleDisplay: tcs.display,
          togglePaddingTop: parseFloat(tcs.paddingTop) || 0,
          togglePaddingLeft: parseFloat(tcs.paddingLeft) || 0,
          toggleMarginTop: parseFloat(tcs.marginTop) || 0,
          toggleMarginBottom: parseFloat(tcs.marginBottom) || 0,
          toggleColumnGap: parseFloat(tcs.columnGap) || 0,
          toggleBorderTopWidth: parseFloat(tcs.borderTopWidth) || 0,
          tRect: { x: tRect.x, y: tRect.y, width: tRect.width, height: tRect.height, right: tRect.right },
          lRect: { right: lRect.right, width: lRect.width },
          sRect: { x: sRect.x, y: sRect.y, width: sRect.width, height: sRect.height, right: sRect.right },
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1,
        };
      });

      assert.equal(metrics.projectsBundleLoaded, false, `${vp.name}: packages/projects/bundle.css must NOT be needed on /inbox cold start`);
      assert.equal(metrics.groupDisplay, 'grid', `${vp.name}: .case-release-options-group must be display:grid`);
      assert.equal(metrics.toggleDisplay, 'flex', `${vp.name}: .case-auto-merge-toggle must be display:flex`);
      assert.ok(metrics.togglePaddingTop >= 8, `${vp.name}: paddingTop must be >= 8px, got ${metrics.togglePaddingTop}`);
      assert.ok(metrics.togglePaddingLeft >= 10, `${vp.name}: paddingLeft must be >= 10px, got ${metrics.togglePaddingLeft}`);
      assert.ok(metrics.toggleColumnGap >= 8, `${vp.name}: columnGap must be >= 8px, got ${metrics.toggleColumnGap}`);
      assert.ok(metrics.toggleBorderTopWidth >= 1, `${vp.name}: borderTopWidth must be >= 1px, got ${metrics.toggleBorderTopWidth}`);
      assert.ok(metrics.sRect.width > 0 && metrics.sRect.right <= metrics.tRect.right + 1,
        `${vp.name}: md-switch must stay inside toggle bounds: switch=${JSON.stringify(metrics.sRect)}, toggle=${JSON.stringify(metrics.tRect)}`);
      assert.ok(metrics.sRect.x >= metrics.lRect.right - 1,
        `${vp.name}: md-switch must not overlap lead copy: leadRight=${metrics.lRect.right}, switchX=${metrics.sRect.x}`);
      const centerDelta = Math.abs((metrics.sRect.y + metrics.sRect.height / 2) - (metrics.tRect.y + metrics.tRect.height / 2));
      assert.ok(centerDelta <= 6, `${vp.name}: md-switch must stay vertically centered within toggle (delta=${centerDelta.toFixed(2)}px)`);
      if (vp.isMobile) {
        assert.ok(metrics.groupRowGap >= 8, `${vp.name}: mobile group rowGap must be >= 8px, got ${metrics.groupRowGap}`);
        assert.ok(metrics.groupMarginTop >= 4 && metrics.groupMarginBottom >= 4,
          `${vp.name}: mobile group vertical margin must be >= 4px, got top=${metrics.groupMarginTop}, bottom=${metrics.groupMarginBottom}`);
        assert.ok(metrics.toggleMarginTop >= 2 && metrics.toggleMarginBottom >= 2,
          `${vp.name}: mobile toggle vertical margin must be >= 2px, got top=${metrics.toggleMarginTop}, bottom=${metrics.toggleMarginBottom}`);
      }
      assert.equal(metrics.overflow, false, `${vp.name}: must have 0 horizontal overflow`);
      assert.deepEqual(pageErrors, [], `${vp.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS inbox-auto-merge-mobile (${vp.name} ${vp.width}x${vp.height}): flex padding=${metrics.togglePaddingTop}/${metrics.togglePaddingLeft}px gap=${metrics.toggleColumnGap}px margin=${metrics.toggleMarginTop}px centerDelta=${centerDelta.toFixed(1)}px overflow=false`);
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
