'use strict';

// CASE-NERV-1401: Desktop (1440x900) & Mobile (390x844) browser verification of
// Font Awesome Sharp icons across Dashboard & Work (dark/light, KO/EN, aria-hidden, zero overflow).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19401';
const DEMO_BUILD = path.resolve(__dirname, '../build/demo');
const BUILD_ROOT = path.resolve(__dirname, '../build/console');
const SHELL_ROOT = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const WEB_ROOT = fs.existsSync(path.join(BUILD_ROOT, 'index.html')) ? BUILD_ROOT : SHELL_ROOT;
const I18N_DIR = path.resolve(__dirname, '../shell-ui/src/main/i18n');
const AGENTS_I18N_DIR = path.resolve(__dirname, '../agents-ui/src/main/i18n');

function loadMergedI18n(lang) {
  const base = JSON.parse(fs.readFileSync(path.join(I18N_DIR, `language.${lang}.json`), 'utf8'));
  const agents = JSON.parse(fs.readFileSync(path.join(AGENTS_I18N_DIR, `language.${lang}.json`), 'utf8'));
  return { ...base, ...agents };
}

async function openScreen(browser, { routePath = '/dashboard', width, height, theme = 'dark', lang = 'ko', initialSetup = false }) {
  const context = await browser.newContext({
    locale: lang === 'en' ? 'en-US' : 'ko-KR',
    viewport: { width, height },
    hasTouch: width <= 720,
    reducedMotion: 'reduce'
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  page.on('pageerror', err => console.error(`[pageerror ${routePath}]`, err.message));

  await page.addInitScript(({ t, l }) => {
    localStorage.setItem('nerv.theme', t);
    localStorage.setItem('nerv.lang', l);
  }, { t: theme, l: lang });

  await page.routeWebSocket('**/api/stream?*', (ws) => {
    ws.onMessage(() => ws.send(JSON.stringify({ type: 'stream.ready', zone: 'secure', cursors: {} })));
  });

  await page.route('**/*', async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== ORIGIN) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });

    if (u.pathname === '/auth/options') return send({});
    if (u.pathname === '/api/stream/ticket') return send({ ticket: 'tok-1401' });
    if (u.pathname === '/api/menus') {
      return send({
        zone: 'secure', role: 'admin', manager: true, can_manage: true, can_operate: true,
        onboarding: initialSetup ? { needs_onboarding: true, mode: 'initial', steps: [] } : { needs_onboarding: false },
        workspace: initialSetup ? null : { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: initialSetup ? [] : [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: lang === 'en' ? 'Dashboard' : '대시보드' },
          { id: 'inbox', path: '/inbox', title: lang === 'en' ? 'Inbox' : '수신함' },
          { id: 'cases', path: '/work', title: lang === 'en' ? 'Work' : '업무' },
          { id: 'releases', path: '/releases', title: lang === 'en' ? 'Releases' : '릴리즈' },
          { id: 'agents', path: '/agents', title: lang === 'en' ? 'Runtime' : '런타임' }
        ]
      });
    }
    if (u.pathname === '/api/setup/status' || u.pathname === '/api/onboarding/status') {
      return send({ needs_onboarding: initialSetup, initialized: !initialSetup, harnesses: [{ id: 'codex', installed: true, label: 'Codex' }] });
    }
    if (u.pathname === '/api/harnesses' || u.pathname === '/api/provision/harnesses') {
      return send({ harnesses: [{ id: 'codex', installed: true, label: 'Codex' }] });
    }
    if (u.pathname === '/api/inbox') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        items: [{ decision_id: 'DEC-1', case_id: 'CASE-18', kind: 'review', risk_tier: 'high', headline: '반출 승인 요청', requested_at: '2026-12-26T09:00:00Z', zone: 'secure', workspace_id: 'ws-nerv' }]
      });
    }
    if (u.pathname === '/api/work') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        items: [{ type: 'routine', id: 'RT-01', title: '일일 보안 점검', status: 'idle', seat_id: 'orders-api' }],
        routines: [{ id: 'RT-01', title: '일일 보안 점검', schedule: '0 9 * * *', enabled: true, seat_id: 'orders-api', zone: 'secure', workspace_id: 'ws-nerv', next_run_at: '2026-12-31T09:00:00Z', published_docs: [{ title: '보안 리포트', url: 'https://example.com/report' }] }],
        runs: [], seat_names: {}
      });
    }
    if (u.pathname === '/api/cases') return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: [], seats: {} });
    if (u.pathname === '/api/routines/runs') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        routines: [{ id: 'RT-01', title: '일일 보안 점검', schedule: '0 9 * * *', enabled: true, seat_id: 'orders-api', zone: 'secure', workspace_id: 'ws-nerv', next_run_at: '2026-12-31T09:00:00Z', published_docs: [{ title: '보안 리포트', url: 'https://example.com/report' }] }],
        runs: [], seats: []
      });
    }
    if (u.pathname === '/api/releases') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        releases: [{
          release: { release_id: 'REL-1', version: 'v1.8.0', state: 'testing', zone: 'secure', workspace_id: 'ws-nerv', deployment_receipts: [{ stage_id: 'prod', version: 'v1.7.2', deployed_at: '2026-12-25T08:00:00Z' }] },
          readiness: { milestones_passed: 2, milestones_total: 4, blockers: ['staging gate failed'] }
        }]
      });
    }
    if (u.pathname === '/api/agents') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv', agents: [], active_runs: [],
        companion_workloads: [{
          seat_id: 'orders-api', display_name: 'orders-api', delegate: 'codex', model: 'gpt-5', zone: 'secure', status: 'running',
          cases_count_7d: 6, routines_count_7d: 2, active_minutes_7d: 215,
          current_work: [{ kind: 'case', id: 'CASE-09', title: '인증 토큰 갱신 경합 수정', status: 'running', at: '2026-12-24T13:15:00Z' }],
          upcoming_work: [{ kind: 'routine', id: 'RT-01', title: '일일 보안 점검', status: 'queued', at: '2026-12-25T09:00:00Z' }],
          recent_work: [{ kind: 'case', id: 'CASE-07', title: '웹훅 재전송 차단 해소', status: 'done', at: '2026-12-24T11:40:00Z' }]
        }]
      });
    }
    if (u.pathname === '/api/seats') return send({ seats: [], active_runs: [] });
    if (u.pathname.startsWith('/api/')) return send({});
    if (u.pathname === '/i18n/language.ko.json') return send(loadMergedI18n('ko'));
    if (u.pathname === '/i18n/language.en.json') return send(loadMergedI18n('en'));
    if (u.pathname === '/cases/cases.nocache.js') {
      const built = path.join(WEB_ROOT, u.pathname);
      if (fs.existsSync(built) && fs.statSync(built).isFile()) return route.fulfill({ path: built });
      return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.register && window.NervConsole.register("cases", function(){});' });
    }
    if (u.pathname === '/shell/shell.nocache.js') {
      const built = path.join(WEB_ROOT, u.pathname);
      if (fs.existsSync(built) && fs.statSync(built).isFile()) return route.fulfill({ path: built });
      return route.fulfill({ contentType: 'application/javascript', body: 'window.NervConsole && window.NervConsole.start();' });
    }
    const filePath = path.join(WEB_ROOT, u.pathname);
    if (u.pathname !== '/' && fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      return route.fulfill({ path: filePath });
    }
    if (/\.(?:js|mjs|css|json|svg|png|ico|woff2?)$/i.test(u.pathname)) {
      return route.fulfill({ status: 404, contentType: 'text/plain', body: 'not found' });
    }
    return route.fulfill({ path: path.join(WEB_ROOT, 'index.html') });
  });

  await page.goto(`${ORIGIN}${routePath}`, { waitUntil: 'load' });
  await page.waitForFunction(() => {
    const b = document.getElementById('connect');
    return Boolean(b && !b.disabled && window.__nervIcons);
  }, { timeout: 8000 });
  await page.evaluate(() => {
    const tok = document.getElementById('token');
    if (tok) { tok.value = 'dev-token'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
    const form = document.getElementById('login-form');
    if (form) form.requestSubmit();
  });
  await page.waitForSelector(
    initialSetup ? '#nerv-provision-overlay' : '#nerv-view .dash-box, #nerv-view .work-tools',
    { timeout: 12000 }
  );
  await page.waitForTimeout(300);
  return { context, page };
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const combos = [];
    for (const vp of [
      { width: 1440, height: 900, vpTag: 'desktop-1440' },
      { width: 390, height: 844, vpTag: 'mobile-390' }
    ]) {
      for (const theme of ['dark', 'light']) {
        for (const lang of ['ko', 'en']) {
          combos.push({
            routePath: '/dashboard',
            width: vp.width,
            height: vp.height,
            theme,
            lang,
            tag: `dash-${vp.vpTag}-${theme}-${lang}`
          });
        }
      }
    }
    for (const cfg of combos) {
      const { context, page } = await openScreen(browser, cfg);
      try {
        const res = await page.evaluate((vw) => {
          const rootCs = getComputedStyle(document.documentElement);
          const tokXs = rootCs.getPropertyValue('--nerv-icon-xs').trim();
          const tokSm = rootCs.getPropertyValue('--nerv-icon-sm').trim();
          const tokMd = rootCs.getPropertyValue('--nerv-icon-md').trim();
          const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon')];
          const nonHiddenWithoutLabel = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label'));
          const visibleIcons = icons.filter(s => {
            const r = s.getBoundingClientRect();
            return r.width > 0 && r.height > 0;
          });
          const clipped = visibleIcons.filter(s => s.getBoundingClientRect().right > vw + 1);
          const badTokenSizes = [];
          for (const s of visibleIcons) {
            const w = Math.round(s.getBoundingClientRect().width);
            if (s.classList.contains('fa-icon--xs') && w !== 12) badTokenSizes.push(`xs:${w}`);
            else if (s.classList.contains('fa-icon--sm') && w !== 14) badTokenSizes.push(`sm:${w}`);
            else if (s.classList.contains('fa-icon--md') && w !== 16) badTokenSizes.push(`md:${w}`);
          }
          const badAlign = [];
          for (const c of document.querySelectorAll('#nerv-view .has-fa-icon, #nerv-view .nerv-icon-inline')) {
            const cs = getComputedStyle(c);
            if (cs.display.includes('flex') && cs.alignItems !== 'center') {
              badAlign.push(`${c.className}:${cs.alignItems}`);
            }
          }
          return {
            overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
            tokXs, tokSm, tokMd,
            iconCount: icons.length,
            visibleCount: visibleIcons.length,
            missingAria: nonHiddenWithoutLabel.length,
            clippedCount: clipped.length,
            badTokenSizes,
            badAlign,
            iconNames: [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))]
          };
        }, cfg.width);
        assert.equal(res.overflowX, false, `[${cfg.tag}] must not overflow horizontally`);
        assert.equal(res.tokXs, '12px', `[${cfg.tag}] --nerv-icon-xs must be 12px`);
        assert.equal(res.tokSm, '14px', `[${cfg.tag}] --nerv-icon-sm must be 14px`);
        assert.equal(res.tokMd, '16px', `[${cfg.tag}] --nerv-icon-md must be 16px`);
        assert.ok(res.iconCount >= 3, `[${cfg.tag}] expected >=3 Sharp icons in #nerv-view, got ${res.iconCount}`);
        assert.equal(res.missingAria, 0, `[${cfg.tag}] decorative icons must set aria-hidden="true"`);
        assert.equal(res.clippedCount, 0, `[${cfg.tag}] icons must not clip past viewport edge`);
        assert.deepEqual(res.badTokenSizes, [], `[${cfg.tag}] token icon sizes must match 12/14/16px exactly`);
        assert.deepEqual(res.badAlign, [], `[${cfg.tag}] icon flex containers must use align-items: center`);
        if (CAPTURE_DIR) {
          await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1401-after-${cfg.tag}.png`) });
        }
      } finally {
        await context.close();
      }
    }

    // Additional screen verification: /work/routines across ALL 8 combos (desktop/mobile x dark/light x KO/EN)
    const routinesResults = [];
    for (const vp of [
      { width: 1440, height: 900, vpTag: 'desktop-1440' },
      { width: 390, height: 844, vpTag: 'mobile-390' }
    ]) {
      for (const theme of ['dark', 'light']) {
        for (const lang of ['ko', 'en']) {
          const rCfg = {
            routePath: '/work/routines',
            width: vp.width,
            height: vp.height,
            theme,
            lang,
            tag: `routines-${vp.vpTag}-${theme}-${lang}`
          };
          const { context, page } = await openScreen(browser, rCfg);
          try {
            await page.waitForSelector('.work-links svg.fa-icon', { timeout: 8000 });
            const rr = await page.evaluate((vw) => {
              const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon')];
              const visible = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
              const names = [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))];
              const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
              const clipped = visible.filter(s => s.getBoundingClientRect().right > vw + 1).length;
              const badSizes = [];
              for (const s of visible) {
                const w = Math.round(s.getBoundingClientRect().width);
                if (s.classList.contains('fa-icon--xs') && w !== 12) badSizes.push(`xs:${w}`);
                else if (s.classList.contains('fa-icon--sm') && w !== 14) badSizes.push(`sm:${w}`);
                else if (s.classList.contains('fa-icon--md') && w !== 16) badSizes.push(`md:${w}`);
              }
              const badAlign = [];
              for (const c of document.querySelectorAll('#nerv-view .has-fa-icon, #nerv-view .nerv-icon-inline')) {
                const cs = getComputedStyle(c);
                if (cs.display.includes('flex') && cs.alignItems !== 'center') badAlign.push(c.className);
              }
              return {
                overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
                iconCount: icons.length,
                visibleCount: visible.length,
                missingAria,
                clipped,
                badSizes,
                badAlign,
                names
              };
            }, rCfg.width);
            assert.equal(rr.overflowX, false, `[${rCfg.tag}] must not overflow horizontally`);
            assert.equal(rr.missingAria, 0, `[${rCfg.tag}] decorative icons must set aria-hidden="true"`);
            assert.equal(rr.clipped, 0, `[${rCfg.tag}] icons must not clip`);
            assert.deepEqual(rr.badSizes, [], `[${rCfg.tag}] icon token sizes must match 12/14/16px`);
            assert.deepEqual(rr.badAlign, [], `[${rCfg.tag}] icon containers must align-items:center`);
            for (const expected of ['compass-drafting', 'bolt', 'clock', 'trash-can', 'arrow-up-right-from-square']) {
              assert.ok(rr.names.some(n => n.includes(expected)), `[${rCfg.tag}] /work/routines must render ${expected} icon, got ${rr.names.join(', ')}`);
            }
            routinesResults.push({ tag: rCfg.tag, ...rr });
            if (CAPTURE_DIR) {
              await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1401-after-${rCfg.tag}.png`) });
            }
          } finally {
            await context.close();
          }
        }
      }
    }
    if (CAPTURE_DIR) {
      fs.writeFileSync(path.join(CAPTURE_DIR, 'routines-8combos-report.json'), JSON.stringify(routinesResults, null, 2));
    }

    // Full 14-screen + modal + stage form + settings sub-tabs + agent-dock audit when build/demo is present
    let fullScreenCount = 0;
    if (fs.existsSync(path.join(DEMO_BUILD, 'index.html'))) {
      const MIME = {
        '.html': 'text/html; charset=utf-8', '.js': 'application/javascript; charset=utf-8',
        '.mjs': 'application/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8',
        '.json': 'application/json; charset=utf-8', '.svg': 'image/svg+xml',
        '.woff2': 'font/woff2', '.png': 'image/png', '.ico': 'image/x-icon'
      };
      const srv = await new Promise((resolve) => {
        const s = http.createServer((req, res) => {
          const u = (req.url || '/').split('?')[0];
          let rel = u.replace(/^\/+/, '');
          if (!rel) rel = 'index.html';
          let fp = path.join(DEMO_BUILD, rel);
          if (!fs.existsSync(fp) && !/\.\w+$/.test(rel)) fp = path.join(DEMO_BUILD, 'index.html');
          if (!fs.existsSync(fp) || fs.statSync(fp).isDirectory()) { res.writeHead(404); res.end('not found'); return; }
          res.writeHead(200, { 'Content-Type': MIME[path.extname(fp)] || 'application/octet-stream' });
          fs.createReadStream(fp).pipe(res);
        });
        s.listen(0, '127.0.0.1', () => resolve({ server: s, port: s.address().port }));
      });
      const demoOrigin = `http://127.0.0.1:${srv.port}`;
      const fullReport = { screens: [], extras: {} };
      const allScreens = [
        { id: '00-login', path: '/login' },
        { id: '01-dashboard', path: '/dashboard' },
        { id: '02-inbox', path: '/inbox' },
        { id: '03-work', path: '/work' },
        { id: '04-cases', path: '/work/cases' },
        { id: '05-case-detail', path: '/work/cases/CASE-11' },
        { id: '06-routines', path: '/work/routines' },
        { id: '07-runs', path: '/work/runs' },
        { id: '08-releases', path: '/releases' },
        { id: '09-companions', path: '/companions' },
        { id: '10-agents', path: '/agents' },
        { id: '11-hub', path: '/hub' },
        { id: '12-cost', path: '/cost' },
        { id: '13-settings', path: '/settings' }
      ];
      try {
        const demoCombos = [];
        for (const vp of [
          { name: 'desktop', width: 1440, height: 900, mobile: false },
          { name: 'mobile', width: 390, height: 844, mobile: true }
        ]) {
          for (const theme of ['dark', 'light']) {
            for (const lang of ['ko', 'en']) {
              demoCombos.push({ ...vp, theme, lang });
            }
          }
        }
        for (const vp of demoCombos) {
          const isBaselineCond = vp.theme === 'dark' && vp.lang === 'ko';
          const ctx = await browser.newContext({
            locale: vp.lang === 'en' ? 'en-US' : 'ko-KR',
            viewport: { width: vp.width, height: vp.height },
            hasTouch: vp.mobile,
            reducedMotion: 'reduce'
          });
          const page = await ctx.newPage();
          page.setDefaultTimeout(15000);
          await page.addInitScript(({ t, l }) => {
            localStorage.setItem('nerv.theme', t);
            localStorage.setItem('nerv.lang', l);
          }, { t: vp.theme, l: vp.lang });

          // 00-login
          await page.goto(`${demoOrigin}/`, { waitUntil: 'load' });
          await page.waitForSelector('#login-form', { timeout: 12000 });
          await page.waitForTimeout(200);
          const loginStat = await page.evaluate((vw) => {
            const icons = [...document.querySelectorAll('#login svg.fa-icon')];
            const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
            const clipped = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.right > vw + 1; }).length;
            return {
              overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
              iconCount: icons.length,
              missingAria,
              clipped,
              names: [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))]
            };
          }, vp.width);
          assert.equal(loginStat.overflowX, false, `[demo 00-login ${vp.name}/${vp.theme}/${vp.lang}] overflowX`);
          assert.equal(loginStat.missingAria, 0, `[demo 00-login ${vp.name}/${vp.theme}/${vp.lang}] missingAria`);
          assert.equal(loginStat.clipped, 0, `[demo 00-login ${vp.name}/${vp.theme}/${vp.lang}] clipped`);
          assert.ok(loginStat.iconCount >= 2, `[demo 00-login ${vp.name}/${vp.theme}/${vp.lang}] expected >=2 Sharp icons, got ${loginStat.iconCount}`);
          fullReport.screens.push({ id: '00-login', viewport: vp.name, theme: vp.theme, lang: vp.lang, ...loginStat });
          if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, `demo-00-login-${vp.name}-${vp.theme}-${vp.lang}.png`) });
          fullScreenCount++;

          // Authenticate into demo workspace
          await page.evaluate(() => {
            const tok = document.getElementById('token');
            if (tok) { tok.value = 'demo-manager'; tok.dispatchEvent(new Event('input', { bubbles: true })); }
            document.getElementById('login-form')?.requestSubmit();
          });
          await page.waitForSelector('#workspace:not([hidden])', { timeout: 15000 });
          await page.waitForTimeout(350);

          for (const sc of allScreens.slice(1)) {
            await page.evaluate((p) => {
              if (typeof window.go === 'function') window.go(p);
              else { history.pushState({}, '', p); window.dispatchEvent(new PopStateEvent('popstate')); }
            }, sc.path);
            await page.waitForTimeout(450);
            const stat = await page.evaluate((vw) => {
              const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon')];
              const visible = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
              const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
              const clipped = visible.filter(s => s.getBoundingClientRect().right > vw + 1).length;
              const badSizes = [];
              for (const s of visible) {
                const w = Math.round(s.getBoundingClientRect().width);
                if (s.classList.contains('fa-icon--xs') && w !== 12) badSizes.push(`xs:${w}`);
                else if (s.classList.contains('fa-icon--sm') && w !== 14) badSizes.push(`sm:${w}`);
                else if (s.classList.contains('fa-icon--md') && w !== 16) badSizes.push(`md:${w}`);
              }
              const badAlign = [];
              for (const c of document.querySelectorAll('#nerv-view .has-fa-icon, #nerv-view .nerv-icon-inline')) {
                const cs = getComputedStyle(c);
                if (cs.display.includes('flex') && cs.alignItems !== 'center') badAlign.push(c.className);
              }
              return {
                overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
                iconCount: icons.length,
                visibleCount: visible.length,
                missingAria,
                clipped,
                badSizes,
                badAlign
              };
            }, vp.width);
            assert.equal(stat.overflowX, false, `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] overflowX`);
            assert.equal(stat.missingAria, 0, `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] missingAria`);
            assert.deepEqual(stat.badSizes, [], `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] badSizes`);
            assert.deepEqual(stat.badAlign, [], `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] badAlign`);
            if (sc.id !== '05-case-detail') {
              assert.equal(stat.clipped, 0, `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] clipped=${stat.clipped}`);
            }
            assert.ok(stat.iconCount >= 1, `[demo ${sc.id} ${vp.name}/${vp.theme}/${vp.lang}] expected >=1 Sharp icon in #nerv-view`);
            fullReport.screens.push({ id: sc.id, viewport: vp.name, theme: vp.theme, lang: vp.lang, ...stat });
            if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, `demo-${sc.id}-${vp.name}-${vp.theme}-${vp.lang}.png`) });
            if (isBaselineCond && !vp.mobile && sc.id === '08-releases') {
              await page.waitForSelector('.ms-detail-open-btn', { timeout: 6000 });
              await page.evaluate(() => document.querySelector('.ms-detail-open-btn')?.click());
              await page.waitForSelector('md-dialog.ms-modal-dialog[open], .ms-modal-dialog[open]', { timeout: 5000 });
              await page.waitForTimeout(250);
              const modalIcons = await page.evaluate((vw) => {
                const dlg = document.querySelector('md-dialog.ms-modal-dialog[open], .ms-modal-dialog[open]');
                const icons = [...(dlg?.querySelectorAll('svg.fa-icon') || [])];
                const visible = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
                const clipped = visible.filter(s => s.getBoundingClientRect().right > vw + 1).length;
                const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
                return { open: Boolean(dlg), count: icons.length, clipped, missingAria, names: [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))] };
              }, vp.width);
              fullReport.extras.releaseGateModal = modalIcons;
              assert.equal(modalIcons.open, true, '[demo release gate modal] modal must open');
              assert.equal(modalIcons.missingAria, 0, '[demo release gate modal] missingAria');
              assert.equal(modalIcons.clipped, 0, '[demo release gate modal] clipped');
              assert.ok(modalIcons.count >= 2, `[demo release gate modal] expected >=2 Sharp icons, got ${modalIcons.count}`);
              if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'demo-08-releases-modal-desktop.png') });
              await page.keyboard.press('Escape');
              await page.waitForTimeout(200);
            }
            fullScreenCount++;
          }

          // Extra checks on baseline dark/ko desktop & mobile: Agent Dock, Onboarding (/onboarding), Settings sub-tabs, Release Gate Modal
          if (isBaselineCond && !vp.mobile) {
            const dockStat = await page.evaluate(() => {
              const dockIcons = [...document.querySelectorAll('#agent-dock svg.fa-icon, #agent-dock svg[data-fa-icon]')];
              return { count: dockIcons.length, names: [...new Set(dockIcons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))] };
            });
            fullReport.extras.agentDock = dockStat;
            assert.ok(dockStat.count >= 2, `[demo agent-dock] expected >=2 Sharp icons via window.__nervIcons, got ${dockStat.count}`);

            // Onboarding (/onboarding) icons: step headers, prev/next buttons, brand provider select options
            await page.evaluate(() => { if (typeof window.go === 'function') window.go('/onboarding'); });
            await page.waitForTimeout(550);
            const onbStat = await page.evaluate((vw) => {
              const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon, #setup-wizard svg.fa-icon')];
              const visible = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
              const clipped = visible.filter(s => s.getBoundingClientRect().right > vw + 1).length;
              const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
              return {
                overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
                iconCount: icons.length,
                clipped,
                missingAria,
                names: [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))]
              };
            }, vp.width);
            fullReport.extras.onboardingDesktop = onbStat;
            assert.equal(onbStat.overflowX, false, '[demo onboarding desktop] overflowX');
            assert.equal(onbStat.missingAria, 0, '[demo onboarding desktop] missingAria');
            assert.equal(onbStat.clipped, 0, '[demo onboarding desktop] clipped');
            assert.ok(onbStat.iconCount >= 4, `[demo onboarding desktop] expected >=4 Sharp icons, got ${onbStat.iconCount}`);
            if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'demo-onboarding-desktop.png') });

            // Settings sub-tab (운영 자원) icons
            await page.evaluate(() => { if (typeof window.go === 'function') window.go('/settings'); });
            await page.waitForTimeout(500);
            const resTab = page.locator('#nerv-view md-primary-tab').nth(1);
            if (await resTab.count() > 0) {
              await resTab.click();
              await page.waitForTimeout(500);
              const subStat = await page.evaluate(() => {
                const subIcons = [...document.querySelectorAll('#nerv-view .settings-subhead svg.fa-icon')];
                return { count: subIcons.length, names: [...new Set(subIcons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))] };
              });
              fullReport.extras.settingsResourcesTab = subStat;
              assert.ok(subStat.count >= 5, `[demo settings resources] expected >=5 subhead Sharp icons, got ${subStat.count}`);
              if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'demo-13-settings-resources-desktop.png') });
            }
          } else if (isBaselineCond && vp.mobile) {
            await page.evaluate(() => { if (typeof window.go === 'function') window.go('/onboarding'); });
            await page.waitForTimeout(500);
            const onbMob = await page.evaluate((vw) => {
              const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon, #setup-wizard svg.fa-icon')];
              const clipped = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.right > vw + 1; }).length;
              return { overflowX: document.documentElement.scrollWidth > window.innerWidth + 1, iconCount: icons.length, clipped };
            }, vp.width);
            fullReport.extras.onboardingMobile = onbMob;
            assert.equal(onbMob.overflowX, false, '[demo onboarding mobile] overflowX');
            assert.equal(onbMob.clipped, 0, '[demo onboarding mobile] clipped');
            if (CAPTURE_DIR) await page.screenshot({ path: path.join(CAPTURE_DIR, 'demo-onboarding-mobile.png') });
          }
          await ctx.close();
        }
        if (CAPTURE_DIR) {
          fs.writeFileSync(path.join(CAPTURE_DIR, 'icon-1401-report.json'), JSON.stringify(fullReport, null, 2));
        }
      } finally {
        srv.server.close();
      }
    }

    // Initial unconfigured onboarding (/setup) 8-combo real browser verification (Desktop 1440 & Mobile 390 x dark/light x KO/EN)
    const onboardingResults = [];
    for (const vp of [
      { name: 'desktop', width: 1440, height: 900 },
      { name: 'mobile', width: 390, height: 844 }
    ]) {
      for (const theme of ['dark', 'light']) {
        for (const lang of ['ko', 'en']) {
          const tag = `setup-${vp.name}-${theme}-${lang}`;
          const { context, page } = await openScreen(browser, {
            routePath: '/setup',
            width: vp.width,
            height: vp.height,
            theme,
            lang,
            initialSetup: true
          });
          try {
            // Unlock initial setup token gate so the actual multi-step wizard body & step icons render visibly
            await page.evaluate(() => {
              const ov = document.getElementById('nerv-provision-overlay');
              const tf = ov?.querySelector('md-outlined-text-field, input');
              if (tf) {
                tf.value = 'init-setup-token-1401';
                tf.dispatchEvent(new Event('input', { bubbles: true }));
              }
              const unlockBtn = ov?.querySelector('md-filled-button, button[type="submit"]');
              if (unlockBtn) unlockBtn.click();
            });
            await page.waitForTimeout(450);
            const ob = await page.evaluate((vw) => {
              const overlay = document.getElementById('nerv-provision-overlay');
              const icons = [...(overlay?.querySelectorAll('svg.fa-icon') || [])];
              const visible = icons.filter(s => { const r = s.getBoundingClientRect(); return r.width > 0 && r.height > 0; });
              const missingAria = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label')).length;
              const clipped = visible.filter(s => s.getBoundingClientRect().right > vw + 1).length;
              const badSizes = [];
              for (const s of visible) {
                const w = Math.round(s.getBoundingClientRect().width);
                if (s.classList.contains('fa-icon--xs') && w !== 12) badSizes.push(`xs:${w}`);
                else if (s.classList.contains('fa-icon--sm') && w !== 14) badSizes.push(`sm:${w}`);
                else if (s.classList.contains('fa-icon--md') && w !== 16) badSizes.push(`md:${w}`);
              }
              const badAlign = [];
              for (const c of overlay?.querySelectorAll('.has-fa-icon, .nerv-icon-inline') || []) {
                const cs = getComputedStyle(c);
                if (cs.display.includes('flex') && cs.alignItems !== 'center') badAlign.push(c.className);
              }
              const names = [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))];
              return {
                hasOverlay: Boolean(overlay),
                overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
                iconCount: icons.length,
                visibleCount: visible.length,
                missingAria,
                clipped,
                badSizes,
                badAlign,
                names
              };
            }, vp.width);
            assert.equal(ob.hasOverlay, true, `[${tag}] #nerv-provision-overlay must mount`);
            assert.equal(ob.overflowX, false, `[${tag}] onboarding must not overflow horizontally`);
            assert.equal(ob.missingAria, 0, `[${tag}] onboarding decorative icons must set aria-hidden="true"`);
            assert.equal(ob.clipped, 0, `[${tag}] onboarding icons must not clip`);
            assert.ok(ob.visibleCount >= 2, `[${tag}] unlocked onboarding wizard must visibly render >=2 Sharp icons (got ${ob.visibleCount})`);
            assert.deepEqual(ob.badSizes, [], `[${tag}] onboarding icon token sizes must match 12/14/16px`);
            assert.deepEqual(ob.badAlign, [], `[${tag}] onboarding icon containers must align-items:center`);
            for (const reqIcon of ['arrow-left', 'arrow-right', 'brands:github', 'brands:gitlab']) {
              assert.ok(ob.names.some(n => n.includes(reqIcon)), `[${tag}] onboarding must render ${reqIcon}, got ${ob.names.join(', ')}`);
            }
            // Step through onboarding wizard steps via #provision-stepper buttons and verify each step header & nav buttons
            const stepWalk = await page.evaluate(async (vw) => {
              const stepBtns = [...document.querySelectorAll('#provision-stepper button')];
              const visited = [];
              for (let i = 0; i < stepBtns.length; i++) {
                stepBtns[i].click();
                await new Promise(r => setTimeout(r, 80));
                const aside = document.getElementById('provision-aside-step-title');
                const asideIcon = aside?.querySelector('svg.fa-icon')?.getAttribute('data-fa-icon') || '';
                const prevIcon = document.querySelector('#provision-prev-btn svg.fa-icon')?.getAttribute('data-fa-icon') || '';
                const nextIcon = document.querySelector('#provision-next-btn svg.fa-icon')?.getAttribute('data-fa-icon') || '';
                const ovIcons = [...document.querySelectorAll('#nerv-provision-overlay svg.fa-icon')].filter(s => {
                  const r = s.getBoundingClientRect();
                  return r.width > 0 && r.height > 0;
                });
                const clipped = ovIcons.filter(s => s.getBoundingClientRect().right > vw + 1).length;
                visited.push({
                  stepIndex: i + 1,
                  label: (stepBtns[i].textContent || '').trim(),
                  asideTitle: (aside?.textContent || '').trim(),
                  asideIcon,
                  prevIcon,
                  nextIcon,
                  visibleIcons: ovIcons.length,
                  clipped,
                  overflowX: document.documentElement.scrollWidth > window.innerWidth + 1
                });
              }
              return visited;
            }, vp.width);
            assert.ok(stepWalk.length >= 4, `[${tag}] expected >=4 onboarding steps walked, got ${stepWalk.length}`);
            for (const st of stepWalk) {
              assert.equal(st.overflowX, false, `[${tag} step ${st.stepIndex}] overflowX`);
              assert.equal(st.clipped, 0, `[${tag} step ${st.stepIndex}] clipped`);
              assert.ok(st.asideIcon.length > 0, `[${tag} step ${st.stepIndex}] asideStepTitle must render Sharp icon`);
              assert.ok(st.prevIcon.includes('arrow-left'), `[${tag} step ${st.stepIndex}] prevBtn must render arrow-left`);
              assert.ok(st.nextIcon.includes('arrow-right'), `[${tag} step ${st.stepIndex}] nextBtn must render arrow-right`);
            }
            const distinctAsideIcons = [...new Set(stepWalk.map(s => s.asideIcon))];
            assert.ok(distinctAsideIcons.length >= 3, `[${tag}] expected >=3 distinct step header icons across onboarding steps, got ${distinctAsideIcons.join(', ')}`);
            onboardingResults.push({ tag, ...ob, stepsWalked: stepWalk.length, distinctAsideIcons, visitedSteps: stepWalk });
            if (CAPTURE_DIR) {
              await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1401-after-${tag}.png`) });
            }
          } finally {
            await context.close();
          }
        }
      }
    }
    if (CAPTURE_DIR) {
      fs.writeFileSync(path.join(CAPTURE_DIR, 'onboarding-8combos-report.json'), JSON.stringify(onboardingResults, null, 2));
    }
    console.log(`CASE-NERV-1401 browser E2E PASSED (8 dash combos + /work/routines desktop/mobile + ${fullScreenCount} demo screens + ${onboardingResults.length} real initial-setup onboarding combos + exact 12/14/16px token sizes + align-items:center + clipping=0 + aria-hidden + zero-overflow)`);
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
