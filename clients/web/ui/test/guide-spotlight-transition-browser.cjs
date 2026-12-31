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

  const scenarios = [
    { name: 'desktop-dark-ko-motion', width: 1440, height: 900, theme: 'dark', lang: 'ko', reducedMotion: 'no-preference' },
    { name: 'mobile-light-en-motion', width: 390, height: 844, theme: 'light', lang: 'en', reducedMotion: 'no-preference' },
    { name: 'desktop-dark-ko-reduced', width: 1440, height: 900, theme: 'dark', lang: 'ko', reducedMotion: 'reduce' },
  ];

  try {
    for (const sc of scenarios) {
      const ctx = await browser.newContext({
        viewport: { width: sc.width, height: sc.height },
        locale: sc.lang === 'ko' ? 'ko-KR' : 'en-US',
        reducedMotion: sc.reducedMotion
      });
      const page = await ctx.newPage();
      const pageErrors = [];
      page.on('pageerror', e => pageErrors.push(e.message));
      await page.addInitScript(({ theme, lang }) => {
        try {
          localStorage.setItem('nerv.theme', theme);
          localStorage.setItem('nerv.lang', lang);
        } catch (_) {}
      }, { theme: sc.theme, lang: sc.lang });

      await page.goto(url + '/dashboard', { waitUntil: 'domcontentloaded' });
      const loginBtn = page.locator('[data-demo-role="admin"], .demo-role-card, button, md-filled-button, md-outlined-button').filter({ hasText: /관리자로 체험|Try as Admin/i }).first();
      await loginBtn.waitFor({ state: 'visible', timeout: 8000 });
      await loginBtn.click();
      await page.locator('#workspace').waitFor({ state: 'visible', timeout: 10000 });
      await page.locator('.dash-actions').waitFor({ state: 'visible', timeout: 10000 });
      await page.locator('#page-help-tour').waitFor({ state: 'visible', timeout: 10000 });
      await page.locator('#companion-workloads-panel').waitFor({ state: 'visible', timeout: 10000 });
      await page.waitForTimeout(400);

      // Start multi-step screen help tour
      await page.locator('#page-help-tour').click();
      await page.locator('.guide-overlay-root .guide-spotlight-hole').waitFor({ state: 'visible', timeout: 8000 });

      // Record Step 1 DOM node identity + non-zero geometry
      const step1 = await page.evaluate(() => {
        const root = document.querySelector('.guide-overlay-root');
        const hole = document.querySelector('.guide-spotlight-hole');
        const card = document.querySelector('.guide-coachmark');
        window.__guideRoot1 = root;
        window.__guideHole1 = hole;
        window.__guideCard1 = card;
        window.__guideMinHoleW = Infinity;
        window.__guideMinHoleH = Infinity;
        const r = hole.getBoundingClientRect();
        return {
          width: r.width,
          height: r.height,
          left: r.left,
          top: r.top,
          stepText: (card.querySelector('.guide-coachmark-step')?.textContent || '').trim(),
          holeTransitionDur: getComputedStyle(hole).transitionDuration
        };
      });
      assert.ok(step1.width > 20 && step1.height > 20, `${sc.name}: step 1 spotlight must start non-zero, got ${step1.width}x${step1.height}`);

      // Sample hole bounding box across rAF while advancing from Step 1 -> Step 2
      await page.evaluate(() => {
        window.__guideSampling = true;
        const sample = () => {
          const h = document.querySelector('.guide-spotlight-hole');
          if (h) {
            const b = h.getBoundingClientRect();
            if (b.width < window.__guideMinHoleW) window.__guideMinHoleW = b.width;
            if (b.height < window.__guideMinHoleH) window.__guideMinHoleH = b.height;
          }
          if (window.__guideSampling) requestAnimationFrame(sample);
        };
        requestAnimationFrame(sample);
      });

      await page.locator('.guide-coachmark-close').click();
      await page.waitForTimeout(320);

      const step2 = await page.evaluate(() => {
        window.__guideSampling = false;
        const root = document.querySelector('.guide-overlay-root');
        const hole = document.querySelector('.guide-spotlight-hole');
        const card = document.querySelector('.guide-coachmark');
        const r = hole ? hole.getBoundingClientRect() : null;
        return {
          sameRoot: root === window.__guideRoot1,
          sameHole: hole === window.__guideHole1,
          sameCard: card === window.__guideCard1,
          minW: window.__guideMinHoleW,
          minH: window.__guideMinHoleH,
          width: r ? r.width : 0,
          height: r ? r.height : 0,
          left: r ? r.left : 0,
          top: r ? r.top : 0,
          hasRepositioned: Boolean(card && card.classList.contains('is-repositioned')),
          holeTransitionDur: hole ? getComputedStyle(hole).transitionDuration : '',
          stepText: card ? (card.querySelector('.guide-coachmark-step')?.textContent || '').trim() : '',
          overflow: document.documentElement.scrollWidth > window.innerWidth + 1
        };
      });

      assert.equal(step2.sameRoot, true, `${sc.name}: .guide-overlay-root must be reused across steps`);
      assert.equal(step2.sameHole, true, `${sc.name}: .guide-spotlight-hole must be reused across steps`);
      assert.equal(step2.sameCard, true, `${sc.name}: .guide-coachmark must be reused across steps`);
      assert.ok(step2.minW > 20 && step2.minH > 20, `${sc.name}: spotlight must NEVER collapse to 0x0 during transition (min=${step2.minW}x${step2.minH})`);
      assert.ok(step2.width > 20 && step2.height > 20, `${sc.name}: step 2 spotlight must have non-zero size`);
      assert.notEqual(step2.stepText, step1.stepText, `${sc.name}: step indicator must advance`);
      if (sc.reducedMotion === 'reduce') {
        assert.equal(step2.hasRepositioned, false, `${sc.name}: reduced-motion must not apply reposition transition class`);
        assert.ok(step2.holeTransitionDur === '0s' || step2.holeTransitionDur === '0ms', `${sc.name}: reduced-motion transitionDuration must be 0s, got ${step2.holeTransitionDur}`);
      } else {
        assert.equal(step2.hasRepositioned, true, `${sc.name}: coachmark must gain .is-repositioned on step transition`);
      }
      assert.equal(step2.overflow, false, `${sc.name}: must not overflow horizontally`);

      // Press Escape -> overlay cleanly removed
      await page.keyboard.press('Escape');
      await page.waitForTimeout(100);
      assert.equal(await page.locator('.guide-overlay-root').count(), 0, `${sc.name}: Escape must cleanly remove .guide-overlay-root`);
      assert.deepEqual(pageErrors, [], `${sc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS guide-spotlight-transition (${sc.name} ${sc.width}x${sc.height}): reusedDOM=true minHole=${Math.round(step2.minW)}x${Math.round(step2.minH)} dur=${step2.holeTransitionDur} overflow=false`);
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
