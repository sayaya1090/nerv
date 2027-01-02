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
;(function seed1449OpenCodex() {
  window.__openCodexReqs = [];
  window.__openCodexGetCalls = [];
  window.__openCodexConnections = [];
  window.__settingsPosts = [];
  window.__openCodexNextError = '';
  const origFetch = window.fetch;
  window.fetch = async (input, init) => {
    const u = new URL(typeof input === 'string' ? input : input.url, location.href);
    const method = ((init && init.method) || (typeof input !== 'string' && input.method) || 'GET').toUpperCase();
    if (method === 'GET' && u.pathname.endsWith('/api/settings/open-codex')) {
      window.__openCodexGetCalls.push(u.pathname + u.search);
      return new Response(JSON.stringify({ connections: window.__openCodexConnections || [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' }
      });
    }
    if (method === 'POST' && u.pathname.endsWith('/api/settings')) {
      window.__settingsPosts.push(JSON.parse(String(init.body)));
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
    }
    if (method === 'POST' && u.pathname.endsWith('/api/settings/open-codex')) {
      let body = {};
      try { body = init && init.body ? JSON.parse(String(init.body)) : {}; } catch (_) {}
      window.__openCodexReqs.push(body);
      if (window.__openCodexNextError) {
        const code = window.__openCodexNextError;
        window.__openCodexNextError = '';
        return new Response(JSON.stringify({ error: code }), { status: 400, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'login') {
        return new Response(JSON.stringify({
          status: 'pending',
          verification_url: 'https://auth.openai.com/codex/device',
          user_code: 'ABCD-1234'
        }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'test') {
        return new Response(JSON.stringify({ status: 'ready' }), { status: 200, headers: { 'Content-Type': 'application/json' } });
      }
      if (body.action === 'approve') {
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
    assert.equal(await page.locator('#add-ep-name').evaluate(el => el.value), 'managed-demo');
    assert.equal(await page.evaluate(() => window.__settingsPosts.length), 0);
  };

  // Stage both existing modes. Only the final Save may send the settings request.
  await fill({ name: 'responses-demo', 'auth-mode': '', zone: 'secure',
    url: 'https://api.openai.com/v1', 'auth-env': 'DEMO_API_KEY', domains: 'api.openai.com',
    model: 'gpt-5', harnesses: 'codex', 'approved-secure': 'true' });
  await add.click();
  await fill({ name: 'broker-demo', 'auth-mode': 'open_codex_chatgpt', zone: 'open',
    domains: 'chatgpt.com', harnesses: 'codex', 'approved-secure': 'false' });
  await add.click();
  const original = 'research.example, chatgpt.com.example';
  await fill({ name: 'managed-demo', model: 'gpt-5-codex', domains: original, 'auth-mode': 'open_codex_managed' });
  await blocked('chatgpt.com', add);
  await blocked('chatgpt.com');
  assert.equal(await page.locator('#add-ep-domains').evaluate(el => el.value), original);
  await fill({ domains: 'research.example, CHATGPT.com ' });
  for (const [field, invalid, valid, hint] of [
    ['zone', 'secure', 'open', 'open'],
    ['approved-secure', 'true', 'false', 'codex'],
    ['url', 'https://example.org/v1', '', 'base_url'],
    ['auth-env', 'DEMO_API_KEY', '', 'auth_env'],
    ['harnesses', 'codex, agy', 'codex', 'codex'],
    ['domains', '', 'research.example, CHATGPT.com ', 'chatgpt.com'],
    ['model', '', 'gpt-5-codex', sc.lang === 'ko' ? '기본 모델' : 'default model']
  ]) {
    await fill({ [field]: invalid });
    await blocked(hint);
    await fill({ [field]: valid });
  }
  if (sc.lang === 'ko') {
    await add.click();
    assert.equal(await page.evaluate(() => window.__settingsPosts.length), 0);
    assert.equal(await alert.isVisible(), false);
  }
  assert.ok(await page.locator('body.has-dirty-form').count(), 'draft must still be dirty before Save');
  await save.click();
  await page.waitForFunction(() => window.__settingsPosts.length > 0);
  const posts = await page.evaluate(() => window.__settingsPosts);
  assert.equal(posts.length, 1);
  assert.ok(posts[0].repos.some(r => r.id === 'draft-repo' && r.path === '/tmp/draft-repo'));
  const profiles = posts[0].endpoints.filter(ep => ['managed-demo', 'broker-demo', 'responses-demo'].includes(ep.name));
  assert.deepEqual(profiles, [
    { name: 'responses-demo', zone: 'secure', base_url: 'https://api.openai.com/v1',
      auth_env: 'DEMO_API_KEY', allowed_domains: ['api.openai.com'], fallback_model: 'gpt-5',
      harnesses: ['codex'], approved_for_secure: true },
    { name: 'broker-demo', auth_mode: 'open_codex_chatgpt', zone: 'open', allowed_domains: ['chatgpt.com'],
      harnesses: ['codex'], approved_for_secure: false },
    { name: 'managed-demo', auth_mode: 'open_codex_managed', zone: 'open', allowed_domains: ['research.example', 'CHATGPT.com'],
      fallback_model: 'gpt-5-codex', harnesses: ['codex'], approved_for_secure: false }
  ]);
  console.log(sc.name, 'invalid POST=0, corrected POST=1', JSON.stringify(profiles));
  await page.waitForFunction(() => !document.body.classList.contains('has-dirty-form'));
  await page.evaluate(() => window.NervConsole.go('/work'));
  await page.waitForURL('**/work');
  assert.equal(await page.locator('#confirm').evaluate(el => el.open), false);
  console.log(sc.name, 'settings save cleared dirty state, navigation allowed');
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

      // Switch to resources tab where SettingsNodeConfigPanel endpoints live
      const resTab = page.locator('[data-tab="resources"]').first();
      await resTab.waitFor({ state: 'visible', timeout: 10000 });
      await resTab.click();
      await page.locator('#open-codex-managed-panel').waitFor({ state: 'visible', timeout: 10000 });

      const scopeNotice = await page.locator('#open-codex-managed-panel').innerText();
      assert.match(scopeNotice, sc.lang === 'ko' ? /상업용 또는 호스팅 서비스/ : /commercial or hosted services/);

      // 1. Verify open_codex_managed and open_codex_chatgpt options exist & safe defaults apply
      const authModes = await page.evaluate(() => {
        const sel = document.querySelector('#add-ep-auth-mode');
        const opts = Array.from(sel.querySelectorAll('md-select-option')).map(o => o.getAttribute('value'));
        sel.value = 'open_codex_managed';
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
      assert.ok(authModes.opts.includes('open_codex_chatgpt'), `${sc.name}: must preserve open_codex_chatgpt`);
      assert.ok(authModes.opts.includes('open_codex_managed'), `${sc.name}: must include open_codex_managed`);
      assert.equal(authModes.zone, 'open', `${sc.name}: open_codex_managed must default zone=open`);
      assert.equal(authModes.url, '', `${sc.name}: open_codex_managed must clear base_url`);
      assert.equal(authModes.authEnv, '', `${sc.name}: open_codex_managed must clear auth_env`);
      assert.equal(authModes.domains, 'chatgpt.com', `${sc.name}: open_codex_managed must default domains=chatgpt.com`);
      assert.equal(authModes.harnesses, 'codex', `${sc.name}: open_codex_managed must default harnesses=codex`);
      assert.equal(authModes.approved, 'false', `${sc.name}: open_codex_managed must disable approved_for_secure`);

      // 2. Missing required fields must block POST
      await page.locator('#open-codex-login-btn').click();
      assert.equal(await page.evaluate(() => window.__openCodexReqs.length), 0, `${sc.name}: must not POST when required fields missing`);
      assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), true, `${sc.name}: approve must start disabled`);

      // 3. Fill 4 required fields and run login -> test -> approve -> revoke -> error
      await page.evaluate(() => {
        const set = (id, val) => {
          const el = document.querySelector(id);
          el.value = val;
          el.dispatchEvent(new Event('input', { bubbles: true }));
        };
        set('#open-codex-workspace', 'nerv');
        set('#open-codex-seat', 'open-codex-seat');
        set('#open-codex-profile', 'open-codex');
        set('#open-codex-model', 'gpt-5-codex');
      });

      await page.locator('#open-codex-login-btn').click();
      await page.locator('#open-codex-user-code').waitFor({ state: 'visible', timeout: 5000 });
      const loginState = await page.evaluate(() => ({
        code: document.querySelector('#open-codex-user-code')?.textContent,
        href: document.querySelector('#open-codex-verification-link')?.getAttribute('href'),
        approveDisabled: document.querySelector('#open-codex-approve-btn')?.hasAttribute('disabled'),
        storedInLocal: JSON.stringify(localStorage).includes('ABCD-1234'),
        storedInSession: JSON.stringify(sessionStorage).includes('ABCD-1234')
      }));
      assert.equal(loginState.code, 'ABCD-1234', `${sc.name}: login must show ephemeral user_code`);
      assert.equal(loginState.href, 'https://auth.openai.com/codex/device', `${sc.name}: login must show https verification_url`);
      assert.equal(loginState.approveDisabled, true, `${sc.name}: approve must remain disabled before test`);
      assert.equal(loginState.storedInLocal, false, `${sc.name}: user_code must never be stored in localStorage`);
      assert.equal(loginState.storedInSession, false, `${sc.name}: user_code must never be stored in sessionStorage`);

      const repo = page.locator('#add-repo-id input');
      await fillAndCheck(repo, 'draft-repo');
      await fillAndCheck(page.locator('#add-repo-path input'), '/tmp/draft-repo');
      await page.waitForSelector('body.has-dirty-form');
      await page.locator('#open-codex-test-btn').click();
      await page.waitForFunction(() => !document.querySelector('#open-codex-approve-btn').hasAttribute('disabled'));
      const testState = await page.evaluate(() => ({
        deviceHidden: document.querySelector('#open-codex-device-box')?.hasAttribute('hidden'),
        approveDisabled: document.querySelector('#open-codex-approve-btn')?.hasAttribute('disabled')
      }));
      assert.equal(testState.deviceHidden, true, `${sc.name}: test must clear ephemeral device box`);
      assert.equal(testState.approveDisabled, false, `${sc.name}: ready test must enable approve button`);
      assert.equal(await repo.inputValue(), 'draft-repo');
      assert.equal(await page.locator('body.has-dirty-form').count(), 1, 'auth test cleared unrelated draft');
      const settingsURL = page.url();
      await page.evaluate(() => window.NervConsole.go('/work'));
      await page.waitForFunction(() => document.getElementById('confirm').open);
      assert.match(await page.locator('#confirm-body').textContent(), sc.lang === 'ko' ? /저장하지 않은 변경/ : /unsaved changes/);
      await closeDialog(page.locator('#confirm'), () => page.keyboard.press('Escape'));
      assert.equal(page.url(), settingsURL);
      assert.equal(await repo.inputValue(), 'draft-repo');
      console.log(sc.name, 'auth test preserved draft and leave warning');

      await page.locator('#open-codex-approve-btn').click();
      await page.waitForTimeout(150);
      assert.equal(await page.locator('#open-codex-status').getAttribute('data-tone'), 'done');

      await page.locator('#open-codex-revoke-btn').click();
      await page.waitForTimeout(150);
      assert.equal(await page.locator('#open-codex-status').getAttribute('data-tone'), 'neutral');

      // Generic error handling {error: "codex_auth_required"}
      await page.evaluate(() => { window.__openCodexNextError = 'codex_auth_required'; });
      await page.locator('#open-codex-test-btn').click();
      await page.waitForTimeout(150);
      const errStatus = await page.locator('#open-codex-status').textContent();
      assert.ok((errStatus || '').includes('codex_auth_required'), `${sc.name}: error status must show generic codex_* code, got ${errStatus}`);

      const reqs = await page.evaluate(() => window.__openCodexReqs);
      assert.deepEqual(reqs.map(r => r.action), ['login', 'test', 'approve', 'revoke', 'test']);
      for (const r of reqs) {
        assert.equal(r.workspace_id, 'nerv');
        assert.equal(r.seat_id, 'open-codex-seat');
        assert.equal(r.profile, 'open-codex');
        assert.equal(r.model, 'gpt-5-codex');
      }

      for (const [code, hint] of [
        ['codex_account_unavailable', 'codex_account_unavailable'],
        ['codex_model_unsupported', sc.lang === 'ko' ? '동일하게' : 'same available model'],
        ['codex_auth_unsupported', 'Responses'],
        ['codex_domain_denied', 'chatgpt.com']
      ]) {
        await page.evaluate(value => { window.__openCodexNextError = value; }, code);
        await page.locator('#open-codex-test-btn').click();
        await page.waitForFunction(value => document.querySelector('#open-codex-status').textContent.includes(value), code);
        assert.ok((await page.locator('#open-codex-status').textContent()).includes(hint), sc.name + ' ' + code);
        assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);
      }

      // CASE-NERV-1583: GET /api/settings/open-codex (no query params) multi-connection no-arbitrary-selection,
      // timeout explicit test re-check, field-change approve blocking, and no device code persistence
      const getCalls = await page.evaluate(() => window.__openCodexGetCalls);
      assert.ok(getCalls.length >= 1, `${sc.name}: must call GET /api/settings/open-codex on mount`);
      for (const gc of getCalls) {
        assert.ok(!gc.includes('?'), `${sc.name}: GET /api/settings/open-codex must have no query params, got ${gc}`);
      }
      await page.evaluate(() => {
        window.__openCodexConnections = [
          { workspace_id: 'ws-a', seat_id: 'seat-a', profile: 'prof-a', model: 'gpt-5-codex', status: 'timeout' },
          { workspace_id: 'ws-b', seat_id: 'seat-b', profile: 'prof-b', model: 'gpt-5-codex', status: 'pending' }
        ];
      });
      await page.locator('#open-codex-refresh-btn').click();
      await page.waitForFunction(() => document.querySelectorAll('.open-codex-conn-chip').length === 2);
      // Multiple connections without exact match must NOT arbitrarily select either one
      assert.equal(await page.locator('.open-codex-conn-chip.is-selected').count(), 0, `${sc.name}: must not arbitrarily select among multiple connections`);
      assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);

      // Explicitly select timeout connection -> Approve blocked, Test enabled -> explicit test transitions to ready
      await page.locator('.open-codex-conn-chip[data-conn-key="ws-a|seat-a|prof-a"]').click();
      await page.waitForFunction(() => (document.querySelector('#open-codex-status').textContent || '').includes('timeout'));
      assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);
      assert.equal(await page.locator('#open-codex-test-btn').evaluate(el => el.hasAttribute('disabled')), false);
      await page.locator('#open-codex-test-btn').click();
      await page.waitForFunction(() => (document.querySelector('#open-codex-status').textContent || '').includes('ready'));
      assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), false);

      // Changing a field after ready must immediately block Approve
      await page.locator('#open-codex-model input').fill('gpt-5.3-codex');
      assert.equal(await page.locator('#open-codex-approve-btn').evaluate(el => el.hasAttribute('disabled')), true);

      // Selecting persisted pending connection must NOT re-expose any device code
      await page.locator('.open-codex-conn-chip[data-conn-key="ws-b|seat-b|prof-b"]').click();
      await page.waitForFunction(() => (document.querySelector('#open-codex-status').textContent || '').includes('pending'));
      assert.equal(await page.locator('#open-codex-device-box').isHidden(), true, `${sc.name}: persisted pending must never re-expose device code`);

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      assert.equal(overflow, false, `${sc.name}: must have 0 horizontal overflow`);
      await checkProfileSave(page, sc);
      assert.deepEqual(pageErrors, [], `${sc.name}: pageErrors=${JSON.stringify(pageErrors)}`);
      await ctx.close();
      console.log(`PASS settings-open-codex-managed (${sc.name} ${sc.width}x${sc.height}): login->test->approve->revoke->error=ok ephemeralCodeCleared=true overflow=false`);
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
