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
  const { server, url } = await startStaticServer(demoDist);
  const browser = await chromium.launch({ headless: true });

  const cases = [
    { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko', expectEdit: '컴패니언 편집', expectSave: '편집 내용 저장' },
    { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en', expectEdit: 'Edit companion', expectSave: 'Save changes' },
  ];

  try {
    for (const tc of cases) {
      const ctx = await browser.newContext({
        viewport: { width: tc.width, height: tc.height },
        locale: tc.lang === 'ko' ? 'ko-KR' : 'en-US'
      });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.addInitScript(({ theme, lang }) => {
        try {
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.lang', lang);
        } catch (_) {}
      }, { theme: tc.theme, lang: tc.lang });

      await page.goto(url + '/companions', { waitUntil: 'domcontentloaded' });
      const demoBtn = page.locator('[data-demo-role="admin"], .demo-role-card').first();
      if (await demoBtn.isVisible({ timeout: 5000 }).catch(() => false)) {
        await demoBtn.click();
      } else {
        const koBtn = page.getByText('관리자로 체험', { exact: true });
        if (await koBtn.isVisible({ timeout: 2000 }).catch(() => false)) await koBtn.click();
      }

      // 1. Companion list card edit button label
      const cardEditBtn = page.locator('.edit-seat-btn').first();
      await cardEditBtn.waitFor({ state: 'visible', timeout: 10000 });
      const cardLabel = (await cardEditBtn.textContent() || '').trim();
      assert.equal(cardLabel, tc.expectEdit, `${tc.name}: card edit button must show "${tc.expectEdit}"`);
      const listOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(listOverflow, false, `${tc.name}: /companions must not overflow`);

      // 2. Click card edit button -> detail config tab editor summary & submit button must match
      await cardEditBtn.click();
      const editSummary = page.locator('summary.seat-edit-summary').first();
      await editSummary.waitFor({ state: 'visible', timeout: 10000 });
      const summaryLabel = (await editSummary.textContent() || '').trim();
      assert.equal(summaryLabel, tc.expectEdit, `${tc.name}: detail config tab summary.seat-edit-summary must match card button "${tc.expectEdit}", got "${summaryLabel}"`);
      assert.equal(summaryLabel, cardLabel, `${tc.name}: card button and detail summary must be identical`);

      const saveBtn = page.locator('.seat-edit-box md-filled-button, .seat-edit-actions md-filled-button').filter({ hasText: tc.expectSave }).first();
      await saveBtn.waitFor({ state: 'visible', timeout: 5000 });
      const saveLabel = (await saveBtn.textContent() || '').trim();
      assert.equal(saveLabel, tc.expectSave, `${tc.name}: editor submit button must show "${tc.expectSave}"`);

      const detailOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(detailOverflow, false, `${tc.name}: /companions/{id}/edit must not overflow`);
      assert.deepEqual(pageErrors, [], `${tc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS companion-edit-label (${tc.name} ${tc.width}x${tc.height}): card="${cardLabel}" summary="${summaryLabel}" save="${saveLabel}" overflow=false`);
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
