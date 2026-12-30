'use strict';

// Run after assembleConsole with Playwright Chromium. All decision writes are mocked.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

(async () => {
  const browser = await chromium.launch();
  try {
    const page = await open(browser, 1440);
    await page.evaluate(() => {
      const id = document.querySelector('[data-panel-key^="card/"]').dataset.panelKey.slice(5);
      const card = {
        decision_id: 'protected', case_id: id, kind: 'protected_paths', risk_tier: 'high',
        headline: 'Protected path', tried_and_evidence: ['review this workflow'],
        approve_options: ['approve_protected_paths'],
        options: ['approve_protected_paths', 'reject_protected_paths'].map(option_id => ({option_id, label: option_id}))
      };
      const original = window.fetch;
      const mock = window.inlineTest = {snapshot: '', reads: 0, posts: [], evidence: 0};
      window.fetch = async (url, init) => {
        const path = new URL(url, location.origin).pathname;
        if (path === '/api/decisions/evidence') {
          mock.evidence++;
          if (mock.evidence === 1) {
            return Response.json({error: 'already resolved'}, {status: 400});
          }
          return Response.json({evidence_token: 'reviewed'});
        }
        if (path === '/api/decisions/resolve') {
          mock.posts.push(JSON.parse(init.body));
          if (mock.posts.length === 1) {
            mock.snapshot = 'new';
            return Response.json({error: 'queue shifted', snapshot_token: 'never-retry'}, {status: 409});
          }
          return Response.json({resolved: true, decision_id: 'protected'});
        }
        const resp = await original(url, init);
        if (path === '/api/inbox') {
          return Response.json({...await resp.json(), items: [card], snapshot_token: 'inbox-only'});
        }
        if (path !== '/api/cases/' + encodeURIComponent(id)) return resp;
        const data = await resp.json();
        mock.reads++;
        const row = data.cases[0];
        row.decisions = {protected: card};
        row.decision_snapshots = mock.snapshot ? {protected: mock.snapshot} : {};
        return Response.json(data);
      };
      NervConsole.go('/work/cases/' + encodeURIComponent(id));
    });
    const approve = page.locator('[data-inline-decision-option="approve_protected_paths"]');
    const reject = page.locator('[data-inline-decision-option="reject_protected_paths"]');
    await approve.waitFor();
    const advance = async snapshot => {
      const reads = await page.evaluate(s => {
        inlineTest.snapshot = s;
        return inlineTest.reads;
      }, snapshot);
      await approve.click();
      await page.waitForFunction(n => inlineTest.reads > n, reads);
    };
    await advance('stale');
    assert.deepEqual(await page.evaluate(() => [inlineTest.posts.length, inlineTest.evidence]), [0, 0]);
    await advance('old');
    assert.deepEqual(await page.evaluate(() => [inlineTest.posts.length, inlineTest.evidence]), [0, 1]);
    const confirm = async (button = approve) => {
      await button.click();
      await page.locator('#apply').waitFor();
      assert.match(await page.locator('#confirm-body').textContent(), /review this workflow/);
      await page.locator('#apply').click();
      await page.locator('#apply').waitFor({state: 'hidden'});
    };
    await confirm();
    await page.waitForFunction(() => inlineTest.reads >= 4);
    assert.deepEqual(await page.evaluate(() => inlineTest.posts.map(p => p.snapshot_token)), ['old']);
    await confirm();
    await page.waitForFunction(() => inlineTest.posts.length === 2);
    await reject.click();
    await page.waitForFunction(() => inlineTest.posts.length === 3);
    assert.deepEqual(await page.evaluate(() => inlineTest.posts.map(p =>
      [p.option, p.snapshot_token, p.evidence_token || ''])), [
      ['approve_protected_paths', 'old', 'reviewed'],
      ['approve_protected_paths', 'new', 'reviewed'],
      ['reject_protected_paths', 'new', '']
    ]);
    await page.evaluate(() => NervConsole.go('/inbox'));
    await confirm(page.locator('md-outlined-card[data-decision-id="protected"] [data-option-key="approve_protected_paths"] .inbox-option-action > *'));
    await page.waitForFunction(() => inlineTest.posts.length === 4);
    assert.deepEqual(await page.evaluate(() => {
      const p = inlineTest.posts[3];
      return [p.option, p.snapshot_token, p.evidence_token];
    }), ['approve_protected_paths', 'inbox-only', 'reviewed']);
    console.log('PASS inbox approval with its own snapshot');
    console.log('PASS inline missing snapshot, queue conflict, explicit re-confirmation, approval and rejection');
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
