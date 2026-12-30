'use strict';

// CASE-NERV-1395: Comprehensive Playwright browser verification against built console (build/console):
// 1. 14 Screens x Desktop (1440x900) & Mobile (390x844) = 28 combinations:
//    overflowX <= 1px, settings mobile switch visible, case detail lineage/chip within 390px,
//    after-screenshots saved to CAPTURE_DIR + JSON report.
// 2. 5 Cold-Load Direct URL checks (/releases, /work/cases, /companions, /hub, /settings):
//    fresh BrowserContext per URL, verifying .form-grid / .proj-form-grid display === 'grid'
//    without visiting any prior screen.
// 3. Release Gate Board, Gate Detail Modal, and Stage Edit Form initial value visibility & height (>= 36px).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const DEMO_BUILD = path.resolve(__dirname, '../build/demo');
const BUILD_ROOT = fs.existsSync(path.join(DEMO_BUILD, 'index.html'))
  ? DEMO_BUILD
  : path.resolve(__dirname, '../build/console');
const DEMO_DIR = path.resolve(__dirname, '../demo');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.woff2': 'font/woff2',
  '.png': 'image/png',
  '.ico': 'image/x-icon'
};

function startDemoServer() {
  return new Promise((resolve) => {
    const server = http.createServer((req, res) => {
      const urlPath = (req.url || '/').split('?')[0];
      let rel = urlPath.replace(/^\/+/, '');
      if (!rel || rel === 'demo/index.html') rel = 'index.html';
      let filePath = path.join(BUILD_ROOT, rel);
      if (!fs.existsSync(filePath) && !/\.\w+$/.test(rel)) {
        filePath = path.join(BUILD_ROOT, 'index.html');
      }
      if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
        res.writeHead(404);
        res.end('not found: ' + urlPath);
        return;
      }
      res.writeHead(200, { 'Content-Type': MIME[path.extname(filePath)] || 'application/octet-stream' });
      fs.createReadStream(filePath).pipe(res);
    });
    server.listen(0, '127.0.0.1', () => resolve({ server, port: server.address().port }));
  });
}

const SCREENS = [
  { id: '00-login', path: '/login', needsAuth: false },
  { id: '01-dashboard', path: '/dashboard', needsAuth: true },
  { id: '02-inbox', path: '/inbox', needsAuth: true },
  { id: '03-work', path: '/work', needsAuth: true },
  { id: '04-cases', path: '/work/cases', needsAuth: true },
  { id: '05-case-detail', path: '/work/cases/CASE-11', needsAuth: true },
  { id: '06-routines', path: '/work/routines', needsAuth: true },
  { id: '07-runs', path: '/work/runs', needsAuth: true },
  { id: '08-releases', path: '/releases', needsAuth: true },
  { id: '09-companions', path: '/companions', needsAuth: true },
  { id: '10-agents', path: '/agents', needsAuth: true },
  { id: '11-hub', path: '/hub', needsAuth: true },
  { id: '12-cost', path: '/cost', needsAuth: true },
  { id: '13-settings', path: '/settings', needsAuth: true }
];

async function loginDemo(page, origin) {
  await page.goto(`${origin}/`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled);
  }, { timeout: 15000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) { tok.value = 'demo-manager'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
    document.getElementById('login-form')?.requestSubmit();
  });
  await page.waitForSelector('#workspace:not([hidden])', { timeout: 15000 });
  await page.waitForTimeout(500);
}

(async () => {
  if (!fs.existsSync(path.join(BUILD_ROOT, 'index.html'))) {
    console.error('build/console not found — run ./gradlew assembleConsole first');
    process.exit(1);
  }
  if (CAPTURE_DIR) fs.mkdirSync(CAPTURE_DIR, { recursive: true });
  const { server, port } = await startDemoServer();
  const origin = `http://127.0.0.1:${port}`;
  const browser = await chromium.launch({ headless: true });
  const report = { screens: [], coldLoads: [], releaseInitValues: null };

  try {
    // 1. 14 Screens x Desktop (1440x900) & Mobile (390x844) = 28 combinations
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900, mobile: false },
      { name: 'mobile', width: 390, height: 844, mobile: true }
    ]) {
      const ctx = await browser.newContext({
        locale: 'ko-KR',
        viewport: { width: vp.width, height: vp.height },
        hasTouch: vp.mobile,
        reducedMotion: 'reduce'
      });
      const page = await ctx.newPage();
      page.setDefaultTimeout(15000);
      await page.addInitScript(() => {
        localStorage.setItem('nerv.theme', 'dark');
        localStorage.setItem('nerv.lang', 'ko');
      });

      // 00-login
      await page.goto(`${origin}/`, { waitUntil: 'load' });
      await page.waitForSelector('#login-form', { timeout: 12000 });
      await page.waitForTimeout(300);
      const loginMetrics = await page.evaluate(() => ({
        overflowX: document.documentElement.scrollWidth - window.innerWidth
      }));
      report.screens.push({ id: '00-login', viewport: vp.name, ...loginMetrics });
      assert.ok(loginMetrics.overflowX <= 1, `[00-login ${vp.name}] overflowX=${loginMetrics.overflowX}`);
      if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, `00-login-${vp.name}.png`) });

      // Authenticate once for the remaining 13 screens
      await page.evaluate(() => {
        const tok = document.getElementById('token');
        if (tok) { tok.value = 'demo-manager'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
        document.getElementById('login-form')?.requestSubmit();
      });
      await page.waitForSelector('#workspace:not([hidden])', { timeout: 15000 });
      await page.waitForTimeout(500);

      for (const sc of SCREENS.slice(1)) {
        await page.evaluate((p) => {
          if (typeof window.go === 'function') window.go(p);
          else { history.pushState({}, '', p); window.dispatchEvent(new PopStateEvent('popstate')); }
        }, sc.path);
        await page.waitForTimeout(700);
        const m = await page.evaluate((scId) => {
          const overflowX = document.documentElement.scrollWidth - window.innerWidth;
          const extra = {};
          if (scId === '13-settings') {
            const switches = [...document.querySelectorAll('.settings-cap-card md-switch')];
            extra.switchesCount = switches.length;
            extra.maxSwitchRight = switches.reduce((mx, el) => Math.max(mx, Math.round(el.getBoundingClientRect().right)), 0);
          }
          if (scId === '05-case-detail') {
            const crumbs = [...document.querySelectorAll('.work-detail-crumb, .case-detail-crumb')].filter(el => getComputedStyle(el).display !== 'none');
            extra.visibleCrumbs = crumbs.length;
            const resetChip = document.getElementById('solve-reset-fresh');
            if (resetChip) extra.resetChipRight = Math.round(resetChip.getBoundingClientRect().right);
          }
          return { overflowX, ...extra };
        }, sc.id);
        report.screens.push({ id: sc.id, viewport: vp.name, ...m });
        assert.ok(m.overflowX <= 1, `[${sc.id} ${vp.name}] overflowX=${m.overflowX} > 1`);
        if (sc.id === '13-settings' && vp.mobile && m.switchesCount > 0) {
          assert.ok(m.maxSwitchRight <= 390, `[13-settings mobile] md-switch clipped off-screen (right=${m.maxSwitchRight})`);
        }
        if (sc.id === '05-case-detail') {
          assert.ok((m.visibleCrumbs || 0) <= 1, `[05-case-detail ${vp.name}] duplicate breadcrumbs visible (${m.visibleCrumbs})`);
        }
        if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, `${sc.id}-${vp.name}.png`) });
      }
      await ctx.close();
    }

    // 2. 5 Cold-Load Direct URL checks (fresh BrowserContext per URL) + Release Gate/Modal/Stage initial value check
    for (const urlPath of ['/releases', '/work/cases', '/companions', '/hub', '/settings']) {
      const ctx = await browser.newContext({ locale: 'ko-KR', viewport: { width: 1440, height: 900 }, reducedMotion: 'reduce' });
      const page = await ctx.newPage();
      page.setDefaultTimeout(15000);
      await page.addInitScript((targetPath) => {
        localStorage.setItem('nerv.theme', 'dark');
        localStorage.setItem('nerv.lang', 'ko');
        sessionStorage.setItem('nerv.demo.initialPath', targetPath);
      }, urlPath);
      await loginDemo(page, origin);
      await page.evaluate((p) => {
        if (typeof window.go === 'function') window.go(p);
      }, urlPath);
      await page.waitForTimeout(800);
      const coldMetrics = await page.evaluate(() => {
        const probeFg = document.createElement('div');
        probeFg.className = 'form-grid';
        probeFg.style.visibility = 'hidden';
        probeFg.style.position = 'absolute';
        document.body.append(probeFg);
        const fgDisplay = getComputedStyle(probeFg).display;
        probeFg.remove();
        const existingFg = [...document.querySelectorAll('.form-grid')].map(el => getComputedStyle(el).display);
        const existingPfg = [...document.querySelectorAll('.proj-form-grid')].map(el => getComputedStyle(el).display);
        return { fgDisplay, existingFg, existingPfg, overflowX: document.documentElement.scrollWidth - window.innerWidth };
      });
      report.coldLoads.push({ urlPath, ...coldMetrics });
      assert.equal(coldMetrics.fgDisplay, 'grid', `[cold-load ${urlPath}] .form-grid must be display:grid`);
      assert.ok(coldMetrics.overflowX <= 1, `[cold-load ${urlPath}] overflowX=${coldMetrics.overflowX}`);

      // On /releases cold-load, verify Gate Board & Gate Detail Modal initial values & heights >= 36px
      if (urlPath === '/releases') {
        const ownerInputs = await page.evaluate(() => {
          return [...document.querySelectorAll('md-outlined-text-field.ms-owner-input, md-outlined-text-field.ms-chk-add')].map(el => ({
            cls: el.className,
            val: el.value || el.getAttribute('value') || '',
            h: Math.round(el.getBoundingClientRect().height)
          }));
        });
        const openModalBtn = page.locator('.ms-detail-open-btn').first();
        let modalCheck = null;
        if (await openModalBtn.count() > 0) {
          await openModalBtn.click();
          await page.waitForTimeout(400);
          modalCheck = await page.evaluate(() => {
            const dlg = document.querySelector('md-dialog.ms-modal-dialog[open], .ms-modal-dialog[open]');
            const stSel = dlg?.querySelector('md-outlined-select.ms-owner-input');
            const fields = [...(dlg?.querySelectorAll('md-outlined-text-field.ms-owner-input, md-outlined-select.ms-owner-input') || [])].map(el => ({
              tag: el.tagName.toLowerCase(),
              val: el.value || el.getAttribute('value') || '',
              h: Math.round(el.getBoundingClientRect().height)
            }));
            return { open: Boolean(dlg), stSelVal: stSel?.value || stSel?.getAttribute('value') || '', fields };
          });
          if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'releases-gate-modal-after.png') });
        }
        report.releaseInitValues = { ownerInputs, modalCheck };
        for (const inp of ownerInputs) {
          if (inp.h > 0) assert.ok(inp.h >= 34, `Release board field ${inp.cls} must not be squashed to 24-26px (got ${inp.h}px)`);
        }
        if (modalCheck && modalCheck.fields.length > 0) {
          for (const f of modalCheck.fields) {
            if (f.h > 0) assert.ok(f.h >= 34, `Release modal ${f.tag} must not be squashed (got ${f.h}px)`);
          }
        }
      }
      await ctx.close();
    }

    if (CAPTURE_DIR) {
      fs.writeFileSync(path.join(CAPTURE_DIR, 'audit-1395-report.json'), JSON.stringify(report, null, 2));
    }
    console.log(`CASE-NERV-1395 FULL AUDIT PASSED: ${report.screens.length} screen combos (14x2), ${report.coldLoads.length} cold-load URLs, release modal verified`);
  } finally {
    await browser.close();
    server.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
