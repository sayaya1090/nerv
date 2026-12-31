'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require('playwright');

const uiRoot = path.resolve(__dirname, '..');
const demoDist = fs.existsSync(path.join(uiRoot, 'build', 'demo', 'index.html'))
  ? path.join(uiRoot, 'build', 'demo')
  : path.join(uiRoot, 'demo', 'dist');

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
  const indexHtml = fs.readFileSync(path.join(rootDir, 'index.html'), 'utf8');
  const baseMatch = indexHtml.match(/data-base="([^"]+)"/i) || indexHtml.match(/<base\s+href="([^"]+)"/i);
  const basePath = baseMatch ? baseMatch[1].replace(/\/+$/, '') : '';
  return new Promise(resolve => {
    const server = http.createServer((req, res) => {
      let cleanPath = (req.url || '/').split('?')[0];
      if (basePath && cleanPath.startsWith(basePath)) {
        cleanPath = cleanPath.slice(basePath.length) || '/';
      }
      let filePath = path.join(rootDir, cleanPath === '/' ? 'index.html' : cleanPath);
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        filePath = path.join(rootDir, 'index.html');
      }
      res.writeHead(200, { 'Content-Type': mimeType(filePath) });
      fs.createReadStream(filePath).pipe(res);
    });
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, url: `http://127.0.0.1:${server.address().port}${basePath}` });
    });
  });
}

function isStrictlyBetween(v, a, b, eps = 2) {
  const lo = Math.min(a, b) + eps;
  const hi = Math.max(a, b) - eps;
  return v > lo && v < hi;
}

function fmtRect(r) {
  return `(${Math.round(r.left)},${Math.round(r.top)} ${Math.round(r.width)}x${Math.round(r.height)})`;
}

async function measureTransition(page, buttonSelector, label, sc) {
  const from = await page.evaluate(() => {
    const h = document.querySelector('.guide-spotlight-hole');
    const c = document.querySelector('.guide-coachmark');
    const r = h.getBoundingClientRect();
    window.__guideFrames = [];
    window.__guideSampling = true;
    const sample = () => {
      const cur = document.querySelector('.guide-spotlight-hole');
      if (cur) {
        const b = cur.getBoundingClientRect();
        window.__guideFrames.push({ left: b.left, top: b.top, width: b.width, height: b.height });
      }
      if (window.__guideSampling) requestAnimationFrame(sample);
    };
    requestAnimationFrame(sample);
    return {
      left: r.left,
      top: r.top,
      width: r.width,
      height: r.height,
      stepText: (c.querySelector('.guide-coachmark-step')?.textContent || '').trim()
    };
  });

  await page.locator(buttonSelector).click();
  await page.waitForTimeout(360);

  const res = await page.evaluate(() => {
    window.__guideSampling = false;
    const root = document.querySelector('.guide-overlay-root');
    const hole = document.querySelector('.guide-spotlight-hole');
    const card = document.querySelector('.guide-coachmark');
    const r = hole ? hole.getBoundingClientRect() : null;
    const frames = window.__guideFrames || [];
    let minW = Infinity;
    let minH = Infinity;
    for (const f of frames) {
      if (f.width < minW) minW = f.width;
      if (f.height < minH) minH = f.height;
    }
    return {
      sameRoot: root === window.__guideRoot1,
      sameHole: hole === window.__guideHole1,
      sameCard: card === window.__guideCard1,
      minW,
      minH,
      frames,
      to: r ? { left: r.left, top: r.top, width: r.width, height: r.height } : null,
      hasRepositioned: Boolean(card && card.classList.contains('is-repositioned')),
      holeTransitionDur: hole ? getComputedStyle(hole).transitionDuration : '',
      stepText: card ? (card.querySelector('.guide-coachmark-step')?.textContent || '').trim() : '',
      overflow: document.documentElement.scrollWidth > window.innerWidth + 1
    };
  });

  assert.equal(res.sameRoot, true, `${sc.name} [${label}]: .guide-overlay-root must be reused`);
  assert.equal(res.sameHole, true, `${sc.name} [${label}]: .guide-spotlight-hole must be reused`);
  assert.equal(res.sameCard, true, `${sc.name} [${label}]: .guide-coachmark must be reused`);
  assert.ok(res.to && res.to.width > 20 && res.to.height > 20, `${sc.name} [${label}]: settled target rect must be non-zero`);
  assert.ok(res.minW > 20 && res.minH > 20, `${sc.name} [${label}]: spotlight must NEVER collapse to 0x0 (min=${res.minW}x${res.minH})`);
  assert.notEqual(res.stepText, from.stepText, `${sc.name} [${label}]: step badge must change`);
  assert.equal(res.overflow, false, `${sc.name} [${label}]: must not overflow horizontally`);

  const deltaTop = Math.abs(res.to.top - from.top);
  const deltaHeight = Math.abs(res.to.height - from.height);
  assert.ok(deltaTop > 100 && deltaHeight > 100,
    `${sc.name} [${label}]: targets must have distinct position & size (from=${fmtRect(from)}, to=${fmtRect(res.to)})`);

  const midFrame = res.frames.find(f =>
    isStrictlyBetween(f.top, from.top, res.to.top) &&
    isStrictlyBetween(f.height, from.height, res.to.height)
  );

  if (sc.reducedMotion === 'reduce') {
    assert.equal(res.hasRepositioned, false, `${sc.name} [${label}]: reduced-motion must not apply .is-repositioned`);
    assert.ok(res.holeTransitionDur === '0s' || res.holeTransitionDur === '0ms',
      `${sc.name} [${label}]: reduced-motion transitionDuration must be 0s, got ${res.holeTransitionDur}`);
    assert.equal(Boolean(midFrame), false,
      `${sc.name} [${label}]: reduced-motion must jump immediately without intermediate interpolation`);
  } else {
    assert.equal(res.hasRepositioned, true, `${sc.name} [${label}]: coachmark must gain .is-repositioned`);
    assert.ok(midFrame,
      `${sc.name} [${label}]: expected intermediate interpolated frame between from=${fmtRect(from)} and to=${fmtRect(res.to)}, frames=${JSON.stringify(res.frames.map(fmtRect))}`);
  }

  return { from, mid: midFrame || null, to: res.to, minW: res.minW, minH: res.minH, dur: res.holeTransitionDur };
}

async function main() {
  if (!fs.existsSync(path.join(demoDist, 'index.html'))) {
    throw new Error(`demo build not found at ${demoDist}; run demo/build-demo.mjs first`);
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

      // Start 3-step dashboard tour: Step 1 (#nerv-view) -> Step 2 (#companion-workloads-panel) -> Step 3 (#agent-dock)
      await page.locator('#page-help-tour').click();
      await page.locator('.guide-overlay-root .guide-spotlight-hole').waitFor({ state: 'visible', timeout: 8000 });

      const step1 = await page.evaluate(() => {
        const root = document.querySelector('.guide-overlay-root');
        const hole = document.querySelector('.guide-spotlight-hole');
        const card = document.querySelector('.guide-coachmark');
        window.__guideRoot1 = root;
        window.__guideHole1 = hole;
        window.__guideCard1 = card;
        const r = hole.getBoundingClientRect();
        return { left: r.left, top: r.top, width: r.width, height: r.height };
      });
      assert.ok(step1.width > 20 && step1.height > 20, `${sc.name}: step 1 spotlight must start non-zero`);

      // Advance Step 1 -> Step 2 (#companion-workloads-panel)
      await page.locator('.guide-coachmark-close').click();
      await page.waitForTimeout(320);

      // Measure Next transition: Step 2 (#companion-workloads-panel) -> Step 3 (#agent-dock)
      const nextRes = await measureTransition(page, '.guide-coachmark-close', 'next S2->S3', sc);

      // Measure Previous transition: Step 3 (#agent-dock) -> Step 2 (#companion-workloads-panel)
      const prevRes = await measureTransition(page, '.guide-coachmark-prev', 'prev S3->S2', sc);

      // Press Escape -> overlay cleanly removed
      await page.keyboard.press('Escape');
      await page.waitForTimeout(100);
      assert.equal(await page.locator('.guide-overlay-root').count(), 0, `${sc.name}: Escape must cleanly remove .guide-overlay-root`);
      assert.deepEqual(pageErrors, [], `${sc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(
        `PASS guide-spotlight-transition (${sc.name} ${sc.width}x${sc.height}): ` +
        `next=${fmtRect(nextRes.from)}->${nextRes.mid ? fmtRect(nextRes.mid) : 'instant'}->${fmtRect(nextRes.to)} | ` +
        `prev=${fmtRect(prevRes.from)}->${prevRes.mid ? fmtRect(prevRes.mid) : 'instant'}->${fmtRect(prevRes.to)} ` +
        `reusedDOM=true dur=${nextRes.dur} overflow=false`
      );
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
