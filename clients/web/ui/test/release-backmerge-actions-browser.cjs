'use strict';

// Run after assembleConsole. Intercept the demo gateway before login.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function beforeLogin(page, role) {
  await page.evaluate(role => {
    const original = window.fetch;
    const state = window.bmTest = {
      posts: [], reads: 0, gate: {
        intent: 'bm-fixture', attempt: 2, candidate_sha: 'a'.repeat(40),
        status: 'behind', pending: false, retry_at: Math.floor(Date.now() / 1000) + 300,
      },
    };
    window.fetch = async (url, opts = {}) => {
      const path = new URL(url, location.href).pathname;
      if (path.includes('/back-merge/')) {
        state.posts.push({
          path, method: opts.method, body: JSON.parse(opts.body),
          workspace: new Headers(opts.headers).get('X-Nerv-Workspace'),
        });
        return new Promise(resolve => {
          state.reply = (code, patch) => {
            Object.assign(state.gate, patch);
            resolve(Response.json(code === 200 ? state.gate : {error: 'internal-fixture-error'}, {
              status: code, headers: {'Retry-After': '2'},
            }));
          };
        });
      }
      const response = await original(url, opts);
      if (path === '/api/menus') {
        const data = await response.json();
        if (role === 'viewer') data.can_manage = false;
        data.workspace = {workspace_id: 'orders-service', name: 'Orders', role};
        return Response.json(data);
      }
      if (path !== '/api/releases') return response;
      const data = await response.json();
      const row = data.releases[0];
      data.can_manage_workspace_targets = role === 'admin';
      state.reads++;
      state.id = row.release.release_id;
      row.release.state = 'back_merging';
      row.release.back_merge_policy = {back_merge_mode: 'actions'};
      row.release.deployment.candidate_sha = state.gate.candidate_sha;
      row.release.back_merge_milestone = state.gate;
      row.back_merge = {status: 'waiting'};
      return Response.json(data);
    };
  }, role);
}

async function scenario(browser, width, lang, role = 'admin') {
  const page = await open(browser, width, {beforeLogin: p => beforeLogin(p, role)});
  const labels = require('../releases-ui/src/main/i18n/language.' + lang + '.json');
  const label = key => labels['releases.backMerge.' + key];
  const panel = page.locator('.rel-backmerge-panel');
  const wait = panel.locator('[data-bm-slot="wait"]');
  const feedback = panel.locator('[data-bm-slot="action-status"]');
  const observe = panel.locator('[data-bm-action="observe"]');
  const retry = panel.locator('[data-bm-action="retry"]');
  const refresh = async status => {
    await page.evaluate(status => {
      Object.assign(window.bmTest.gate, {status, pending: false});
      document.querySelector('#refresh').click();
    }, status);
    await page.locator('.rel-backmerge-panel[data-bm-state="' + status + '"]').waitFor();
  };
  async function start(button, action, count) {
    const box = await button.boundingBox();
    assert.ok(box && box.height >= 40 && box.x >= 0 && box.x + box.width <= width, JSON.stringify(box));
    await button.focus();
    await page.keyboard.press('Enter');
    await page.waitForFunction(n => window.bmTest.posts.length >= n, count);
    assert.equal(await button.getAttribute('aria-busy'), 'true');
    assert.equal(await button.isDisabled(), true);
    assert.equal(await feedback.getAttribute('role'), 'status');
    assert.equal(await button.innerText(), label(action === 'observe' ? 'observing' : 'retrying'));
    await button.evaluate(el => el.click());
    const {posts, id} = await page.evaluate(() => window.bmTest);
    assert.equal(posts.length, count);
    assert.deepEqual(posts.at(-1), {
      method: 'POST', path: '/api/releases/' + id + '/back-merge/' + action,
      workspace: 'orders-service', body: {intent: 'bm-fixture', candidate_sha: 'a'.repeat(40), attempt: 2},
    });
  }
  try {
    if (lang === 'en') await page.evaluate(() => NervConsole.setLang('en'));
    await page.evaluate(() => NervConsole.go('/releases'));
    await wait.waitFor();
    assert.match(await wait.textContent(), /\d+/);
    if (role !== 'admin') {
      assert.equal(await panel.locator('[data-bm-action]').count(), 0);
      await refresh('run_failed');
      assert.equal(await panel.locator('[data-bm-action]').count(), 0);
      console.log('PASS read-only back-merge', role);
      return;
    }
    assert.ok((await wait.textContent()).includes(label('manual')));
    await panel.getByRole('button', {name: label('observe'), exact: true}).waitFor();
    assert.equal(await retry.count(), 0);
    await start(observe, 'observe', 1);
    const reads = await page.evaluate(() => {
      window.bmTest.reply(200, {status: 'ci_running', observe_after: Math.floor(Date.now() / 1000) + 8});
      return window.bmTest.reads;
    });
    await page.waitForFunction(before => window.bmTest.reads > before, reads);
    await page.locator('[data-bm-state="ci_running"]').waitFor();
    await feedback.getByText(label('checked'), {exact: true}).waitFor();
    assert.equal(await observe.isDisabled(), true);
    assert.match(await observe.innerText(), /[678]/);
    await panel.locator('[data-bm-action="observe"]:enabled').waitFor({timeout: 12000});
    await start(observe, 'observe', 2);
    await page.evaluate(() => window.bmTest.reply(429, {}));
    await feedback.getByText(label('rateLimit'), {exact: true}).waitFor();
    assert.equal(await feedback.getAttribute('role'), 'alert');
    assert.equal(await observe.isDisabled(), true);
    await panel.locator('[data-bm-action="observe"]:enabled').waitFor({timeout: 4000});
    for (const status of ['actor_unknown', 'dispatch_absent', 'run_failed']) {
      await refresh(status);
      await panel.getByRole('button', {name: label('retryAction'), exact: true}).waitFor();
      assert.equal(await observe.count(), 0);
    }
    await start(retry, 'retry', 3);
    await page.evaluate(() => window.bmTest.reply(409, {}));
    await feedback.getByText(label('stale'), {exact: true}).waitFor();
    assert.equal(await feedback.getAttribute('role'), 'alert');
    await start(retry, 'retry', 4);
    await page.evaluate(() => window.bmTest.reply(500, {}));
    await feedback.getByText(label('actionError'), {exact: true}).waitFor();
    assert.equal(await feedback.getAttribute('role'), 'alert');
    await start(retry, 'retry', 5);
    await page.evaluate(() => window.bmTest.reply(200, {status: 'queued', attempt: 3, pending: true}));
    await observe.waitFor();
    assert.equal(await retry.count(), 0);
    await refresh('merged');
    assert.equal(await panel.locator('[data-bm-action]').count(), 0);
    console.log('PASS back-merge actions', width, lang);
  } finally {
    await page.close();
  }
}

(async () => {
  const browser = await chromium.launch();
  try {
    await Promise.all([scenario(browser, 390, 'ko', 'viewer'), scenario(browser, 1440, 'en', 'operator'),
      ...[1440, 390].flatMap(width => ['ko', 'en'].map(lang => scenario(browser, width, lang)))]);
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
