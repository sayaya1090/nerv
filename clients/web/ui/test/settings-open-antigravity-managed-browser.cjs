'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require('playwright');
const { fillAndCheck, closeDialog } = require('./form-interactions.cjs');

const uiRoot = path.resolve(__dirname, '..');
const demoDist = path.join(uiRoot, 'build', 'demo');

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
  const baseMatch = indexHtml.match(/data-base="([^"]*)"/i);
  const basePath = baseMatch ? baseMatch[1].replace(/\/+$/, '') : '';
  return new Promise(resolve => {
    const server = http.createServer((req, res) => {
      let cleanPath = (req.url || '/').split('?')[0];
      if (basePath && cleanPath.startsWith(basePath)) {
        cleanPath = cleanPath.slice(basePath.length) || '/';
      }
      let filePath = path.join(rootDir, cleanPath === '/' ? 'index.html' : cleanPath);
      if (!filePath.startsWith(rootDir + path.sep)) return res.writeHead(404).end();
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

const SEED_JS = `
;(function seed1504OpenAgy() {
  window.__openAgyReqs = [];
  window.__settingsPosts = [];
  window.__openAgyNextError = '';
  const origFetch = window.fetch;
  window.fetch = async (input, init) => {
    const u = new URL(typeof input === 'string' ? input : input.url, location.href);
    const method = ((init && init.method) || (typeof input !== 'string' && input.method) || 'GET').toUpperCase();
    if (method === 'POST' && u.pathname.endsWith('/api/settings')) {
      window.__settingsPosts.push(JSON.parse(String(init.body)));
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (method === 'POST' && u.pathname.endsWith('/api/settings/open-antigravity')) {
      let body = {};
      try { body = init && init.body ? JSON.parse(String(init.body)) : {}; } catch (_) {}
      window.__openAgyReqs.push(body);
      if (window.__openAgyNextError) {
        const code = window.__openAgyNextError;
        window.__openAgyNextError = '';
        return new Response(JSON.stringify({ error: code }), { status: 400, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'login') {
        return new Response(JSON.stringify({ status: 'login_pending', access_token: 'SECRET-SHOULD-NEVER-RENDER' }), {
          status: 200, headers: { 'Content-Type': 'application/json' }
        });
      }
      if (body.action === 'status') {
        return new Response(JSON.stringify({ status: 'connected' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'test') {
        return new Response(JSON.stringify({ status: 'tested' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'approve') {
        return new Response(JSON.stringify({ status: 'approved' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'refresh') {
        return new Response(JSON.stringify({ status: 'approved' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'revoke') {
        return new Response(JSON.stringify({ status: 'revoked' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
    }
    return origFetch(input, init);
  };
})();
`;

async function checkProfileSave(page, sc) {
  const fill = fields => page.evaluate(values => {
    for (const [field, value] of Object.entries(values)) {
      const el = document.querySelector('#add-ep-' + field);
      el.value = value;
      el.dispatchEvent(new Event(el.matches('md-outlined-select') ? 'change' : 'input', { bubbles: true }));
    }
  }, fields);
  const add = page.locator('#add-ep-btn');
  const save = page.locator('#save-settings-btn');
  const alert = page.locator('#endpoint-validation-error');
  const blocked = async (hint, button = save) => {
    await button.click();
    assert.equal(await alert.isVisible(), true, sc.name + ' missing validation message');
    assert.ok((await alert.innerText()).includes(hint), sc.name + ' expected ' + hint);
    assert.equal(await page.locator('#add-ep-name').evaluate(el => el.value), 'agy-managed-demo');
    assert.equal(await page.evaluate(() => window.__settingsPosts.length), 0);
  };

  // Preserve Codex managed profile alongside open_agy_managed
  await fill({ name: 'codex-managed-demo', 'auth-mode': 'open_codex_managed', zone: 'open',
    url: '', 'auth-env': '', domains: 'chatgpt.com', model: 'gpt-5-codex', harnesses: 'codex', 'approved-secure': 'false' });
  await add.click();

  const badDomain = 'antigravity.google.example';
  await fill({ name: 'agy-managed-demo', model: 'gemini-2.5-pro', domains: badDomain, 'auth-mode': 'open_agy_managed' });
  await blocked('antigravity.google', add);
  await blocked('antigravity.google');
  assert.equal(await page.locator('#add-ep-domains').evaluate(el => el.value), badDomain);

  await fill({ domains: 'ANTIGRAVITY.google ' });
  for (const [field, invalid, valid, hint] of [
    ['zone', 'secure', 'open', 'open'],
    ['approved-secure', 'true', 'false', 'agy'],
    ['url', 'https://example.org/v1', '', 'base_url'],
    ['auth-env', 'DEMO_API_KEY', '', 'auth_env'],
    ['harnesses', 'agy, codex', 'agy', 'agy'],
    ['domains', '', 'ANTIGRAVITY.google ', 'antigravity.google'],
    ['model', '', 'gemini-2.5-pro', sc.lang === 'ko' ? '기본 모델' : 'default model']
  ]) {
    await fill({ [field]: invalid });
    await blocked(hint);
    await fill({ [field]: valid });
  }
  await add.click();
  assert.equal(await page.evaluate(() => window.__settingsPosts.length), 0);
  assert.equal(await alert.isVisible(), false);
  await save.click();
  await page.waitForFunction(() => window.__settingsPosts.length > 0);
  const posts = await page.evaluate(() => window.__settingsPosts);
  assert.equal(posts.length, 1);
  const profiles = posts[0].endpoints.filter(ep => ['codex-managed-demo', 'agy-managed-demo'].includes(ep.name));
  assert.deepEqual(profiles, [
    { name: 'codex-managed-demo', auth_mode: 'open_codex_managed', zone: 'open', allowed_domains: ['chatgpt.com'],
      fallback_model: 'gpt-5-codex', harnesses: ['codex'], approved_for_secure: false },
    { name: 'agy-managed-demo', auth_mode: 'open_agy_managed', zone: 'open', allowed_domains: ['ANTIGRAVITY.google'],
      fallback_model: 'gemini-2.5-pro', harnesses: ['agy'], approved_for_secure: false }
  ]);
  await page.waitForFunction(() => !document.body.classList.contains('has-dirty-form'));
}

async function main() {
  if (!fs.existsSync(path.join(demoDist, 'index.html'))) {
    throw new Error(`demo build not found at ${demoDist}; run demo/build-demo.mjs first`);
  }
  const mockSrc = fs.readFileSync(path.join(demoDist, 'demo-mock.js'), 'utf8');
  const { server, url } = await startStaticServer(demoDist);
  const browser = await chromium.launch({ headless: true });

  const cases = [
    { name: 'desktop-dark-ko', width: 1440, height: 900, theme: 'dark', lang: 'ko' },
    { name: 'mobile-light-en', width: 390, height: 844, theme: 'light', lang: 'en' }
  ];

  try {
    for (const sc of cases) {
      const ctx = await browser.newContext({
        viewport: { width: sc.width, height: sc.height },
        locale: sc.lang === 'ko' ? 'ko-KR' : 'en-US'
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
      await page.route('**/demo-mock.js*', route => route.fulfill({
        contentType: 'application/javascript',
        body: mockSrc + '\n' + SEED_JS
      }));

      await page.goto(url + '/settings#resources', { waitUntil: 'domcontentloaded' });
      const loginBtn = page.locator('[data-demo-role="admin"], .demo-role-card, button, md-filled-button, md-outlined-button').filter({ hasText: /관리자로 체험|Try as Admin/i }).first();
      await loginBtn.waitFor({ state: 'visible', timeout: 8000 });
      await loginBtn.click();
      await page.locator('#workspace').waitFor({ state: 'visible', timeout: 10000 });
      await page.evaluate(() => window.NervConsole && window.NervConsole.go('/settings#resources'));

      const resTab = page.locator('[data-tab="resources"]').first();
      await resTab.waitFor({ state: 'visible', timeout: 10000 });
      await resTab.click();
      await page.locator('#open-agy-managed-panel').waitFor({ state: 'visible', timeout: 10000 });
      await page.locator('#open-codex-managed-panel').waitFor({ state: 'visible', timeout: 10000 });

      const scopeNotice = await page.locator('#open-agy-managed-panel').innerText();
      assert.match(scopeNotice, sc.lang === 'ko' ? /키체인/ : /keychain/i);

      // 1. Verify open_agy_managed defaults apply
      const authModes = await page.evaluate(() => {
        const sel = document.querySelector('#add-ep-auth-mode');
        const opts = Array.from(sel.querySelectorAll('md-select-option')).map(o => o.getAttribute('value'));
        sel.value = 'open_agy_managed';
        sel.dispatchEvent(new Event('change', { bubbles: true }));
        return {
          opts,
          zone: document.querySelector('#add-ep-zone')?.value,
          url: document.querySelector('#add-ep-url')?.value,
          authEnv: document.querySelector('#add-ep-auth-env')?.value,
          domains: document.querySelector('#add-ep-domains')?.value,
          harnesses: document.querySelector('#add-ep-harnesses')?.value,
          approved: document.querySelector('#add-ep-approved-secure')?.value
        };
      });
      assert.ok(authModes.opts.includes('open_agy_managed'), `${sc.name}: must include open_agy_managed`);
      assert.ok(authModes.opts.includes('open_codex_managed'), `${sc.name}: must preserve open_codex_managed`);
      assert.equal(authModes.zone, 'open');
      assert.equal(authModes.url, '');
      assert.equal(authModes.authEnv, '');
      assert.equal(authModes.domains, 'antigravity.google');
      assert.equal(authModes.harnesses, 'agy');
      assert.equal(authModes.approved, 'false');

      // 2. Missing required fields must block POST & approve starts disabled
      await page.locator('#open-agy-login-btn').click();
      assert.equal(await page.evaluate(() => window.__openAgyReqs.length), 0);
      assert.equal(await page.locator('#open-agy-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);

      // 3. Fill 4 required fields and run login -> status -> test -> approve -> refresh -> revoke
      await page.evaluate(() => {
        const set = (id, val) => {
          const el = document.querySelector(id);
          el.value = val;
          el.dispatchEvent(new Event('input', { bubbles: true }));
        };
        set('#open-agy-workspace', 'nerv');
        set('#open-agy-seat', 'open-agy-seat');
        set('#open-agy-profile', 'open-agy');
        set('#open-agy-model', 'gemini-2.5-pro');
      });

      await page.locator('#open-agy-login-btn').click();
      await page.waitForFunction(() => document.querySelector('#open-agy-status')?.textContent.includes('login_pending'));
      const leakCheck = await page.evaluate(() => ({
        dom: document.body.innerText.includes('SECRET-SHOULD-NEVER-RENDER'),
        local: JSON.stringify(localStorage).includes('SECRET-SHOULD-NEVER-RENDER'),
        session: JSON.stringify(sessionStorage).includes('SECRET-SHOULD-NEVER-RENDER')
      }));
      assert.deepEqual(leakCheck, { dom: false, local: false, session: false }, `${sc.name}: must never render or store credentials`);
      assert.equal(await page.locator('#open-agy-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);

      await page.locator('#open-agy-status-btn').click();
      await page.waitForFunction(() => document.querySelector('#open-agy-status')?.textContent.includes('connected'));
      assert.equal(await page.locator('#open-agy-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);

      const repo = page.locator('#add-repo-id input');
      await fillAndCheck(repo, 'draft-repo');
      await fillAndCheck(page.locator('#add-repo-path input'), '/tmp/draft-repo');
      await page.waitForSelector('body.has-dirty-form');

      await page.locator('#open-agy-test-btn').click();
      await page.waitForFunction(() => !document.querySelector('#open-agy-approve-btn').hasAttribute('disabled'));
      assert.equal(await page.locator('#open-agy-status').getAttribute('data-tone'), 'done');
      assert.equal(await repo.inputValue(), 'draft-repo');
      assert.equal(await page.locator('body.has-dirty-form').count(), 1, 'auth test must preserve unrelated dirty form');

      const settingsURL = page.url();
      await page.evaluate(() => window.NervConsole.go('/work'));
      await page.waitForFunction(() => document.getElementById('confirm').open);
      await closeDialog(page.locator('#confirm'), () => page.keyboard.press('Escape'));
      assert.equal(page.url(), settingsURL);

      await page.locator('#open-agy-approve-btn').click();
      await page.waitForFunction(() => document.querySelector('#open-agy-status')?.textContent.includes('approved'));
      assert.equal(await page.locator('#open-agy-status').getAttribute('data-tone'), 'done');

      await page.locator('#open-agy-refresh-btn').click();
      await page.waitForFunction(() => window.__openAgyReqs.length === 5 && !document.querySelector('#open-agy-refresh-btn')?.hasAttribute('disabled'));
      assert.equal(await page.locator('#open-agy-status').getAttribute('data-tone'), 'done');

      await page.locator('#open-agy-revoke-btn').click();
      await page.waitForFunction(() => document.querySelector('#open-agy-status')?.textContent.includes('revoked'));
      assert.equal(await page.locator('#open-agy-status').getAttribute('data-tone'), 'neutral');

      // 4. All 9 contract error codes
      for (const code of [
        'agy_owner_required',
        'agy_scope_denied',
        'agy_unsupported',
        'agy_login_required',
        'agy_refresh_failed',
        'agy_model_unsupported',
        'agy_test_required',
        'agy_busy',
        'agy_failed'
      ]) {
        await page.evaluate(value => { window.__openAgyNextError = value; }, code);
        await page.locator('#open-agy-test-btn').click();
        await page.waitForFunction(value => document.querySelector('#open-agy-status').textContent.includes(value), code);
        assert.equal(await page.locator('#open-agy-status').getAttribute('data-tone'), 'error');
        assert.equal(await page.locator('#open-agy-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);
      }

      const reqs = await page.evaluate(() => window.__openAgyReqs);
      assert.deepEqual(reqs.slice(0, 6).map(r => r.action), ['login', 'status', 'test', 'approve', 'refresh', 'revoke']);
      for (const r of reqs) {
        assert.equal(r.workspace_id, 'nerv');
        assert.equal(r.seat_id, 'open-agy-seat');
        assert.equal(r.profile, 'open-agy');
        assert.equal(r.model, 'gemini-2.5-pro');
      }

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(overflow, false, `${sc.name}: must have 0 horizontal overflow`);
      await checkProfileSave(page, sc);
      assert.deepEqual(pageErrors, [], `${sc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS settings-open-antigravity-managed (${sc.name} ${sc.width}x${sc.height}): login->status->test->approve->refresh->revoke->9errors=ok noLeak=true overflow=false`);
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
