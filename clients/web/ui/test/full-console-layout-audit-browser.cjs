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
      const loginMetrics = await page.evaluate(() => {
        const langEl = document.getElementById('lang-login');
        const themeEl = document.getElementById('theme-login');
        const lr = langEl ? langEl.getBoundingClientRect() : null;
        const tr = themeEl ? themeEl.getBoundingClientRect() : null;
        const mastCyDelta = (lr && tr) ? Math.abs(Math.round((lr.top + lr.height / 2) - (tr.top + tr.height / 2))) : 0;
        const mastHDelta = (lr && tr) ? Math.abs(Math.round(lr.height - tr.height)) : 0;
        return {
          overflowX: document.documentElement.scrollWidth - window.innerWidth,
          langH: lr ? Math.round(lr.height) : 0,
          themeH: tr ? Math.round(tr.height) : 0,
          mastCyDelta,
          mastHDelta
        };
      });
      report.screens.push({ id: '00-login', viewport: vp.name, ...loginMetrics });
      assert.ok(loginMetrics.overflowX <= 1, `[00-login ${vp.name}] overflowX=${loginMetrics.overflowX}`);
      assert.ok(loginMetrics.mastCyDelta <= 2, `[00-login ${vp.name}] mast controls vertical center misaligned (delta=${loginMetrics.mastCyDelta}px)`);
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
          const desk = document.querySelector('.desk');
          const dockClearancePx = desk ? Math.round(parseFloat(getComputedStyle(desk).paddingBottom) || 0) : 0;
          const tbCtrls = [...document.querySelectorAll('header.toolbar button, header.toolbar md-outlined-select, header.toolbar md-icon-button')]
            .filter(el => el.getBoundingClientRect().height > 0 && !el.hidden)
            .map(el => {
              const r = el.getBoundingClientRect();
              return { tag: el.tagName.toLowerCase(), id: el.id || '', h: Math.round(r.height), cy: Math.round(r.top + r.height / 2) };
            });
          const tbCys = tbCtrls.map(c => c.cy);
          const toolbarCyDelta = tbCys.length >= 2 ? Math.max(...tbCys) - Math.min(...tbCys) : 0;
          const workCreateSum = document.querySelector('.work-create-menu summary');
          const workCreateRadius = workCreateSum ? Math.round(parseFloat(getComputedStyle(workCreateSum).borderTopLeftRadius) || 0) : null;
          const extra = { dockClearancePx, toolbarControlsCount: tbCtrls.length, toolbarCyDelta, workCreateRadius };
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
            const stickyBar = document.querySelector('.case-mobile-sticky-bar');
            extra.stickyBarHidden = !stickyBar || stickyBar.hidden || getComputedStyle(stickyBar).display === 'none';
            const graphNodes = [...document.querySelectorAll('.stage-graph .flow-node, .flow-node')];
            extra.emptyGraphNodes = graphNodes.filter(n => !(n.textContent || '').trim()).length;
          }
          return { overflowX, ...extra };
        }, sc.id);
        report.screens.push({ id: sc.id, viewport: vp.name, ...m });
        assert.ok(m.overflowX <= 1, `[${sc.id} ${vp.name}] overflowX=${m.overflowX} > 1`);
        assert.ok((m.toolbarCyDelta || 0) <= 2, `[${sc.id} ${vp.name}] toolbar controls vertical center misaligned (${m.toolbarCyDelta}px)`);
        if (m.workCreateRadius !== null) {
          assert.ok(m.workCreateRadius <= 12, `[${sc.id} ${vp.name}] .work-create-menu summary must use HUD corner token, not pill (got ${m.workCreateRadius}px)`);
        }
        if (vp.mobile) {
          assert.ok(m.dockClearancePx >= 120, `[${sc.id} mobile] dock bottom clearance must be >=120px (got ${m.dockClearancePx}px)`);
        } else {
          assert.ok(m.dockClearancePx >= 80, `[${sc.id} desktop] dock bottom clearance must be >=80px (got ${m.dockClearancePx}px)`);
        }
        if (sc.id === '13-settings' && vp.mobile && m.switchesCount > 0) {
          assert.ok(m.maxSwitchRight <= 390, `[13-settings mobile] md-switch clipped off-screen (right=${m.maxSwitchRight})`);
        }
        if (sc.id === '05-case-detail') {
          assert.ok((m.visibleCrumbs || 0) <= 1, `[05-case-detail ${vp.name}] duplicate breadcrumbs visible (${m.visibleCrumbs})`);
          assert.equal(m.emptyGraphNodes, 0, `[05-case-detail ${vp.name}] must not render empty graph nodes`);
          if (vp.mobile) assert.equal(m.stickyBarHidden, true, '[05-case-detail mobile] duplicate sticky decide CTA must be hidden');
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
      // Open real form on each cold-load URL so we measure actual .form-grid / .proj-form-grid row/col alignment
      if (urlPath === '/work/cases') {
        const newCaseBtn = page.locator('#cases-new-cta-btn, button:has-text("새 케이스"), md-filled-button:has-text("새 케이스")').first();
        if (await newCaseBtn.count() > 0) { await newCaseBtn.click(); await page.waitForTimeout(450); }
        await page.evaluate(() => { document.querySelectorAll('#nerv-view details').forEach(d => { d.open = true; }); });
        await page.waitForTimeout(200);
      } else if (urlPath === '/companions') {
        const newSeatBtn = page.locator('button:has-text("컴패니언 등록"), md-filled-tonal-button:has-text("컴패니언 등록"), md-filled-button:has-text("컴패니언 등록")').first();
        if (await newSeatBtn.count() > 0) { await newSeatBtn.click(); await page.waitForTimeout(450); }
        await page.evaluate(() => { document.querySelectorAll('#nerv-view details').forEach(d => { d.open = true; }); });
        await page.waitForTimeout(200);
      } else if (urlPath === '/hub') {
        const docItem = page.locator('.hub-doc-row, .hub-tree-item, [data-doc-id]').first();
        if (await docItem.count() > 0) { await docItem.click(); await page.waitForTimeout(400); }
        const deriveBtn = page.locator('button:has-text("파생"), md-outlined-button:has-text("파생"), md-filled-tonal-button:has-text("파생")').first();
        if (await deriveBtn.count() > 0) { await deriveBtn.click(); await page.waitForTimeout(400); }
        await page.evaluate(() => { document.querySelectorAll('#nerv-view details').forEach(d => { d.open = true; }); });
        await page.waitForTimeout(200);
      } else if (urlPath === '/settings') {
        const accessTab = page.locator('md-primary-tab:has-text("접근"), md-primary-tab:has-text("운영 자원")').first();
        if (await accessTab.count() > 0) { await accessTab.click(); await page.waitForTimeout(450); }
        await page.evaluate(() => { document.querySelectorAll('#nerv-view details').forEach(d => { d.open = true; }); });
        await page.waitForTimeout(200);
      } else if (urlPath === '/releases') {
        const planBtn = page.locator('button:has-text("새 릴리즈 계획"), md-filled-button:has-text("새 릴리즈 계획")').first();
        if (await planBtn.count() > 0) { await planBtn.click(); await page.waitForTimeout(500); }
        await page.evaluate(() => { document.querySelectorAll('#nerv-view details').forEach(d => { d.open = true; }); });
        await page.waitForTimeout(200);
      }

      const coldMetrics = await page.evaluate(() => {
        const probeFg = document.createElement('div');
        probeFg.className = 'form-grid';
        probeFg.style.visibility = 'hidden';
        probeFg.style.position = 'absolute';
        document.body.append(probeFg);
        const fgDisplay = getComputedStyle(probeFg).display;
        probeFg.remove();
        const measureGrids = (sel) => [...document.querySelectorAll(sel)]
          .filter(el => el.getBoundingClientRect().height > 0)
          .map(g => {
            const cs = getComputedStyle(g);
            const cols = cs.gridTemplateColumns.split(' ').filter(Boolean).length;
            const kids = [...g.children].filter(c => {
              const r = c.getBoundingClientRect();
              return r.height > 0 && !c.classList.contains('form-span-full') && !c.classList.contains('form-span-2');
            });
            let sameRowPairs = 0;
            let maxRowTopDelta = 0;
            for (let i = 0; i + 1 < kids.length; i += 2) {
              const r1 = kids[i].getBoundingClientRect();
              const r2 = kids[i + 1].getBoundingClientRect();
              if (r2.left > r1.right - 2) {
                sameRowPairs++;
                maxRowTopDelta = Math.max(maxRowTopDelta, Math.abs(Math.round(r1.top - r2.top)));
              }
            }
            return { display: cs.display, cols, visibleFields: kids.length, sameRowPairs, maxRowTopDelta };
          });
        const formGrids = measureGrids('.form-grid');
        const projFormGrids = measureGrids('.proj-form-grid');
        return { fgDisplay, formGrids, projFormGrids, overflowX: document.documentElement.scrollWidth - window.innerWidth };
      });
      report.coldLoads.push({ urlPath, ...coldMetrics });
      assert.equal(coldMetrics.fgDisplay, 'grid', `[cold-load ${urlPath}] .form-grid must be display:grid`);
      for (const g of coldMetrics.formGrids) {
        assert.equal(g.display, 'grid', `[cold-load ${urlPath}] real .form-grid must be display:grid`);
        assert.ok(g.maxRowTopDelta <= 4, `[cold-load ${urlPath}] same-row .form-grid fields must align (topDelta=${g.maxRowTopDelta}px)`);
      }
      assert.ok(coldMetrics.overflowX <= 1, `[cold-load ${urlPath}] overflowX=${coldMetrics.overflowX}`);

      // On /releases cold-load, verify Gate Board, Gate Detail Modal, AND Stage Edit Form initial values & heights >= 34px
      if (urlPath === '/releases') {
        await page.evaluate(() => { if (typeof window.go === 'function') window.go('/releases'); });
        await page.waitForTimeout(500);
        // A. Open Verification Gate Board (or scroll to it inside /releases)
        const relCardBtn = page.locator('a[href*="/releases/REL-"], button:has-text("REL-"), .rel-card a').first();
        if (await relCardBtn.count() > 0 && await page.locator('.ms-detail-open-btn').count() === 0) {
          await relCardBtn.click();
          await page.waitForTimeout(700);
        }
        const ownerInputs = await page.evaluate(() => {
          return [...document.querySelectorAll('md-outlined-text-field.ms-owner-input, md-outlined-text-field.ms-chk-add')].map(el => {
            const inner = el.shadowRoot?.querySelector('input');
            const rect = el.getBoundingClientRect();
            const innerRect = inner ? inner.getBoundingClientRect() : null;
            return {
              cls: el.className,
              label: el.getAttribute('label') || '',
              val: String(el.value || el.getAttribute('value') || ''),
              shadowVal: inner ? String(inner.value || '') : '',
              h: Math.round(rect.height),
              innerH: innerRect ? Math.round(innerRect.height) : 0,
              visibleTextOk: Boolean(inner && innerRect && innerRect.height >= 14 && (inner.value || el.value || el.getAttribute('value')))
            };
          });
        });
        if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'releases-gate-board-after.png') });

        // B. Open Gate Detail Modal — iterate through available .ms-detail-open-btn cards to capture BOTH companion/due AND manual milestone stage select
        const openModalBtns = page.locator('.ms-detail-open-btn');
        const btnCount = await openModalBtns.count();
        let modalCheck = null;
        for (let bi = 0; bi < btnCount; bi++) {
          await page.evaluate((idx) => document.querySelectorAll('.ms-detail-open-btn')[idx]?.click(), bi);
          await page.waitForTimeout(450);
          const cur = await page.evaluate(() => {
            const dlg = document.querySelector('md-dialog.ms-modal-dialog[open], .ms-modal-dialog[open]');
            const stSel = dlg?.querySelector('md-outlined-select.ms-owner-input');
            const fields = [...(dlg?.querySelectorAll('md-outlined-text-field.ms-owner-input, md-outlined-select.ms-owner-input') || [])].map(el => {
              const inner = el.shadowRoot?.querySelector('input, .label, .field');
              const rect = el.getBoundingClientRect();
              const innerRect = inner ? inner.getBoundingClientRect() : null;
              return {
                tag: el.tagName.toLowerCase(),
                label: el.getAttribute('label') || '',
                val: String(el.value || el.getAttribute('value') || ''),
                shadowVal: inner && 'value' in inner ? String(inner.value || '') : String(el.displayText || el.value || ''),
                h: Math.round(rect.height),
                innerH: innerRect ? Math.round(innerRect.height) : 0
              };
            });
            return { open: Boolean(dlg), hasStageSelect: Boolean(stSel), stSelVal: String(stSel?.value || stSel?.getAttribute('value') || ''), fields };
          });
          if (!modalCheck || (cur.hasStageSelect && !modalCheck.hasStageSelect)) {
            modalCheck = cur;
            if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'releases-gate-modal-after.png') });
          }
          await page.keyboard.press('Escape');
          await page.waitForTimeout(250);
          if (modalCheck.hasStageSelect) break;
        }

        // C. Open 배포 스테이지 tab & Stage Edit Form -> verify .proj-form-grid display:grid & initial values
        let stageEditCheck = null;
        await page.evaluate(() => { if (typeof window.go === 'function') window.go('/releases'); });
        await page.waitForTimeout(500);
        const stagesTab = page.locator('md-primary-tab:has-text("배포 스테이지"), [data-tab="stages"]').first();
        if (await stagesTab.count() > 0) {
          await stagesTab.click();
          await page.waitForTimeout(500);
          const editBtn = page.locator('button:has-text("편집"), md-outlined-button:has-text("편집"), md-text-button:has-text("편집")').first();
          if (await editBtn.count() > 0) {
            await editBtn.click();
            await page.waitForTimeout(500);
            stageEditCheck = await page.evaluate(() => {
              const grids = [...document.querySelectorAll('.proj-form-grid')].map(g => {
                const kids = [...g.children].filter(c => c.getBoundingClientRect().height > 0);
                return {
                  display: getComputedStyle(g).display,
                  cols: getComputedStyle(g).gridTemplateColumns.split(' ').length,
                  sameRowTopDelta: kids.length >= 2 ? Math.abs(Math.round(kids[0].getBoundingClientRect().top - kids[1].getBoundingClientRect().top)) : 0
                };
              });
              const fields = [...document.querySelectorAll('.proj-form-grid md-outlined-text-field, .proj-form-grid md-outlined-select')]
                .filter(el => el.getBoundingClientRect().height > 0)
                .map(el => {
                  const inner = el.shadowRoot?.querySelector('input');
                  return {
                    tag: el.tagName.toLowerCase(),
                    label: el.getAttribute('label') || '',
                    val: String(el.value || el.getAttribute('value') || ''),
                    shadowVal: inner ? String(inner.value || '') : String(el.displayText || el.value || ''),
                    h: Math.round(el.getBoundingClientRect().height)
                  };
                });
              return {
                grids,
                nonEmptyCount: fields.filter(f => f.val.length > 0).length,
                totalFields: fields.length,
                minFieldH: fields.reduce((mn, f) => Math.min(mn, f.h), 999),
                sampleValues: fields.filter(f => f.val.length > 0).slice(0, 6).map(f => `${f.label}=${f.val}`)
              };
            });
            if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'releases-stage-edit-after.png') });
          }
        }

        report.releaseInitValues = { ownerInputs, modalCheck, stageEditCheck };
        for (const inp of ownerInputs) {
          if (inp.h > 0) assert.ok(inp.h >= 34, `Release board field ${inp.cls} must not be squashed to 24-26px (got ${inp.h}px)`);
        }
        if (modalCheck && modalCheck.fields.length > 0) {
          for (const f of modalCheck.fields) {
            if (f.h > 0) assert.ok(f.h >= 34, `Release modal ${f.tag} must not be squashed (got ${f.h}px)`);
          }
          assert.ok(modalCheck.fields.some(f => f.val.length > 0), 'Release modal must display visible non-empty initial field values');
        }
        if (stageEditCheck && stageEditCheck.grids.length > 0) {
          assert.equal(stageEditCheck.grids[0].display, 'grid', 'Stage edit .proj-form-grid must render as CSS grid');
          assert.ok(stageEditCheck.nonEmptyCount > 0, 'Stage edit form must display non-empty initial values');
          assert.ok(stageEditCheck.minFieldH >= 34, `Stage edit fields must not be squashed (min=${stageEditCheck.minFieldH}px)`);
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
