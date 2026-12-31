// CASE-NERV-1446: Real Chromium browser E2E regression for #local-login (ID/PW) layout
// when /auth/options enables local account login (without loading any lazy bundles).
// Verifies Desktop (1440x900) & Mobile (390x844) x Dark & Light x KO & EN (8 combos).
'use strict';

const assert = require('node:assert/strict');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const WEBAPP_DIR = path.resolve(__dirname, '../shell-ui/src/main/webapp');
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
};

function startLoginServer() {
  return new Promise((resolve) => {
    const srv = http.createServer((req, res) => {
      const urlPath = decodeURIComponent((req.url || '/').split('?')[0]);
      if (urlPath === '/auth/options') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ local: true, oidc: true }));
        return;
      }
      if (urlPath.startsWith('/api/')) {
        res.writeHead(401, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'unauthorized' }));
        return;
      }
      if (urlPath.startsWith('/i18n/') && urlPath.endsWith('.json')) {
        const lang = urlPath.includes('.en.') ? 'en' : 'ko';
        const i18nFile = path.resolve(WEBAPP_DIR, `../i18n/language.${lang}.json`);
        res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
        res.end(fs.existsSync(i18nFile) ? fs.readFileSync(i18nFile) : '{}');
        return;
      }
      if (urlPath === '/shell/shell.nocache.js') {
        res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8' });
        res.end('window.NervConsole && window.NervConsole.start && window.NervConsole.start();');
        return;
      }
      const rel = urlPath === '/' ? 'index.html' : urlPath.replace(/^\/+/, '');
      let file = path.join(WEBAPP_DIR, rel);
      if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) {
        file = path.join(WEBAPP_DIR, 'index.html');
      }
      res.writeHead(200, { 'Content-Type': MIME[path.extname(file)] || 'application/octet-stream' });
      fs.createReadStream(file).pipe(res);
    });
    srv.listen(0, '127.0.0.1', () => resolve({ srv, base: `http://127.0.0.1:${srv.address().port}` }));
  });
}

async function verifyCombo(browser, base, { name, width, height, theme, lang }) {
  const ctx = await browser.newContext({
    viewport: { width, height },
    locale: lang === 'en' ? 'en-US' : 'ko-KR',
    colorScheme: theme,
    hasTouch: width <= 720,
  });
  const page = await ctx.newPage();
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));

  await page.addInitScript(({ t, l }) => {
    try {
      localStorage.setItem('nerv.theme', t);
      localStorage.setItem('nerv.lang', l);
    } catch {}
  }, { t: theme, l: lang });

  await page.goto(`${base}/`, { waitUntil: 'domcontentloaded' });
  await page.locator('#local-login:not([hidden])').waitFor({ state: 'visible' });
  await page.locator('#local-subject').waitFor({ state: 'visible' });
  await page.locator('#local-password').waitFor({ state: 'visible' });
  await page.waitForTimeout(200);

  const m = await page.evaluate(() => {
    const rect = (el) => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height), bottom: Math.round(r.bottom), right: Math.round(r.right) };
    };
    const localForm = document.getElementById('local-login');
    const tokenForm = document.getElementById('login-form');
    const subj = document.getElementById('local-subject');
    const pass = document.getElementById('local-password');
    const submit = document.getElementById('local-submit');
    const recover = document.getElementById('recover-switch');
    const cs = localForm ? getComputedStyle(localForm) : null;
    const casesLoaded = [...document.querySelectorAll('link[rel="stylesheet"]')].some(l => (l.href || '').includes('/packages/cases/bundle.css'));
    return {
      overflowX: document.documentElement.scrollWidth - window.innerWidth,
      casesLoaded,
      formDisplay: cs?.display || '',
      formGap: cs?.rowGap || '',
      formBorderBottom: parseFloat(cs?.borderBottomWidth || '0') || 0,
      formMarginBottom: parseFloat(cs?.marginBottom || '0') || 0,
      localForm: rect(localForm),
      tokenForm: rect(tokenForm),
      subj: rect(subj),
      pass: rect(pass),
      submit: rect(submit),
      recover: rect(recover),
    };
  });

  assert.equal(m.casesLoaded, false, `[${name}] cases lazy bundle must not be loaded on login screen`);
  assert.ok(m.overflowX <= 1, `[${name}] horizontal overflow ${m.overflowX}px > 1`);
  assert.equal(m.formDisplay, 'grid', `[${name}] #local-login must be display:grid (got ${m.formDisplay})`);
  assert.ok(m.formBorderBottom >= 1, `[${name}] #local-login must render bottom divider`);
  assert.ok(m.formMarginBottom >= 16, `[${name}] #local-login must separate from #login-form (marginBottom=${m.formMarginBottom}px)`);

  // Full width & separate vertical rows with clean vertical gap
  assert.ok(m.subj.w >= m.localForm.w - 2, `[${name}] #local-subject (${m.subj.w}px) must span full #local-login width (${m.localForm.w}px)`);
  assert.ok(m.pass.w >= m.localForm.w - 2, `[${name}] #local-password (${m.pass.w}px) must span full #local-login width (${m.localForm.w}px)`);
  assert.ok(Math.abs(m.pass.x - m.subj.x) <= 1, `[${name}] #local-subject (x=${m.subj.x}) and #local-password (x=${m.pass.x}) must align left`);
  const vGap = m.pass.y - m.subj.bottom;
  assert.ok(vGap >= 10 && vGap <= 32, `[${name}] vertical gap between ID and PW must be 10..32px (got ${vGap}px)`);
  assert.ok(m.tokenForm.y >= m.localForm.bottom + 16, `[${name}] #login-form (y=${m.tokenForm.y}) must sit cleanly below #local-login (bottom=${m.localForm.bottom})`);
  assert.ok(m.submit.h >= 36 && m.recover.h >= 36, `[${name}] action buttons must have >=36px height`);

  // Keyboard focus & input typing check
  await page.locator('#local-subject input').fill('operator@example.com');
  await page.locator('#local-password input').fill('demo-pass');
  assert.equal(await page.locator('#local-subject input').inputValue(), 'operator@example.com');

  assert.deepEqual(errors, [], `[${name}] unexpected pageerror: ${JSON.stringify(errors)}`);
  await ctx.close();
  return { ...m, vGap };
}

(async () => {
  const { srv, base } = await startLoginServer();
  const browser = await chromium.launch();
  try {
    const combos = [
      { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
      { name: 'desktop-light-ko', width: 1440, height: 900, theme: 'light', lang: 'ko' },
      { name: 'desktop-dark-en', width: 1440, height: 900, theme: 'dark', lang: 'en' },
      { name: 'desktop-light-en', width: 1440, height: 900, theme: 'light', lang: 'en' },
      { name: 'mobile-dark-ko', width: 390, height: 844, theme: 'dark', lang: 'ko' },
      { name: 'mobile-light-ko', width: 390, height: 844, theme: 'light', lang: 'ko' },
      { name: 'mobile-dark-en', width: 390, height: 844, theme: 'dark', lang: 'en' },
      { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' },
    ];
    for (const c of combos) {
      const m = await verifyCombo(browser, base, c);
      console.log(`PASS ${c.name}: formW=${m.localForm.w}px subjW=${m.subj.w}px passW=${m.pass.w}px vGap=${m.vGap}px sep=${m.tokenForm.y - m.localForm.bottom}px overflowX=${m.overflowX}`);
    }
  } finally {
    await browser.close();
    srv.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
