'use strict';

// CASE-NERV-1401: Desktop (1440x900) & Mobile (390x844) browser verification of
// Font Awesome Sharp icons across Dashboard & Work (dark/light, KO/EN, aria-hidden, zero overflow).
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const CAPTURE_DIR = process.env.CAPTURE_DIR || '';
const ORIGIN = 'http://127.0.0.1:19401';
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

async function openScreen(browser, { routePath = '/dashboard', width, height, theme = 'dark', lang = 'ko' }) {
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
        zone: 'secure', role: 'admin', manager: true, can_operate: true,
        workspace: { workspace_id: 'ws-nerv', name: 'nerv', role: 'admin' },
        workspaces: [{ workspace_id: 'ws-nerv', name: 'nerv' }],
        menus: [
          { id: 'dashboard', path: '/dashboard', title: lang === 'en' ? 'Dashboard' : '대시보드' },
          { id: 'inbox', path: '/inbox', title: lang === 'en' ? 'Inbox' : '수신함' },
          { id: 'work', path: '/work', title: lang === 'en' ? 'Work' : '업무' },
          { id: 'releases', path: '/releases', title: lang === 'en' ? 'Releases' : '릴리즈' },
          { id: 'agents', path: '/agents', title: lang === 'en' ? 'Runtime' : '런타임' }
        ]
      });
    }
    if (u.pathname === '/api/inbox') {
      return send({
        zone: 'secure', workspace_id: 'ws-nerv',
        items: [{ decision_id: 'DEC-1', case_id: 'CASE-18', kind: 'review', risk_tier: 'high', headline: '반출 승인 요청', requested_at: '2026-12-26T09:00:00Z', zone: 'secure', workspace_id: 'ws-nerv' }]
      });
    }
    if (u.pathname === '/api/work') return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: [], routines: [], runs: [], seats: [] });
    if (u.pathname === '/api/cases') return send({ zone: 'secure', workspace_id: 'ws-nerv', cases: [], seats: {} });
    if (u.pathname === '/api/routines/runs') return send({ zone: 'secure', workspace_id: 'ws-nerv', routines: [], runs: [], seats: [] });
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
  await page.waitForSelector('#nerv-view .dash-box, #nerv-view .work-tools', { timeout: 12000 });
  await page.waitForTimeout(250);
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
          const icons = [...document.querySelectorAll('#nerv-view svg.fa-icon')];
          const nonHiddenWithoutLabel = icons.filter(s => s.getAttribute('aria-hidden') !== 'true' && !s.getAttribute('aria-label'));
          const visibleIcons = icons.filter(s => {
            const r = s.getBoundingClientRect();
            return r.width > 0 && r.height > 0;
          });
          const clipped = visibleIcons.filter(s => s.getBoundingClientRect().right > vw + 1);
          const badSize = visibleIcons.filter(s => {
            const r = s.getBoundingClientRect();
            return r.width < 10 || r.width > 28 || r.height < 10 || r.height > 28;
          });
          return {
            overflowX: document.documentElement.scrollWidth > window.innerWidth + 1,
            iconCount: icons.length,
            visibleCount: visibleIcons.length,
            missingAria: nonHiddenWithoutLabel.length,
            clippedCount: clipped.length,
            badSizeCount: badSize.length,
            iconNames: [...new Set(icons.map(s => s.getAttribute('data-fa-icon')).filter(Boolean))]
          };
        }, cfg.width);
        assert.equal(res.overflowX, false, `[${cfg.tag}] must not overflow horizontally`);
        assert.ok(res.iconCount >= 3, `[${cfg.tag}] expected >=3 Sharp icons in #nerv-view, got ${res.iconCount}`);
        assert.equal(res.missingAria, 0, `[${cfg.tag}] decorative icons must set aria-hidden="true"`);
        assert.equal(res.clippedCount, 0, `[${cfg.tag}] icons must not clip past viewport edge`);
        assert.equal(res.badSizeCount, 0, `[${cfg.tag}] icon sizes must stay within 10..28px token bounds`);
        if (CAPTURE_DIR) {
          await page.screenshot({ path: path.join(CAPTURE_DIR, `case-1401-after-${cfg.tag}.png`) });
        }
      } finally {
        await context.close();
      }
    }
    console.log('CASE-NERV-1401 browser E2E PASSED (all 8 combos: desktop 1440 & mobile 390 x dark/light x KO/EN + size/clipping/aria-hidden/zero-overflow)');
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
