'use strict';
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function verify(browser, size) {
  const page = await open(browser, 1440, {beforeLogin: async p => {

    await p.evaluate(() => {
      // Capture the reconciliation timer without replacing performance.mark or rAF.
      window.prTimers = [];
      for (const name of ['setInterval','setTimeout']) {
        const original = window[name];
        window[name] = function (callback, ms, ...args) {
          if (ms === 45000) window.prTimers.push(() => callback(...args));
          return original.call(window, callback, ms, ...args);
        };
      }
      const Socket = window.WebSocket;
      window.WebSocket = function (...args) {
        const socket = new Socket(...args);
        if (socket._deliver) window.prSocket = socket;
        return socket;
      };
    });
  }});
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    await page.evaluate(count => {
      const original = window.fetch;
      const state = window.prTest = {reads: [], writes: [], phase: 'initial'};
      window.fetch = async (...args) => {
        const url = new URL(args[0], location.href);
        if (url.pathname.startsWith('/api/releases') && (args[1]?.method || 'GET') !== 'GET') state.writes.push(url.pathname);
        const resp = await original(...args);
        if (url.pathname !== '/api/releases') return resp;
        state.reads.push(url.search);
        const data = await resp.json();
        const row = data.releases[0];
        state.id = row.release.release_id;
        const phase = state.phase;
        const merged = phase === 'merged';
        const closed = phase === 'closed';
        const prs = Array.from({length: count}, (_, i) => ({
          repo:'acme/app', case_id:'CASE-PR-' + i, number:i+1, state:'open',
          head_branch:'nerv/other', base_branch:'release/test', mergeable:true,
          case_state:'verified', case_completed:true
        }));
        if (phase === 'initial') prs.shift();
        else Object.assign(prs[0], {head_branch:'nerv/' + phase, merged,
          state:merged || closed ? 'closed' : 'open',
          ci_status:phase === 'passed' ? 'passed' : 'running', ci_summary:phase});
        row.pr_report = {pull_requests:prs, merged_count:Number(merged),
          branch_head_sha:merged ? 'a'.repeat(40) : '', open_count:prs.length - Number(merged || closed)};
        if (phase === 'slow') await new Promise(resolve => { state.release = resolve; });
        return Response.json(data);
      };
      state.send = (phase, foreign) => {
        state.phase = phase;
        const now = new Date().toISOString();
        window.prSocket._deliver({type:'release.pr.changed', zone:window.__nervPackageBridge.getZone(),
          workspace_id:foreign ? 'unrelated' : window.__nervPackageBridge.getWorkspaceId(),
          release_id:state.id, provider_at:now, received_at:now, applied_at:now});
      };
      window.NervConsole.go('/releases');
    }, size);
    await page.waitForFunction(() => window.prTest.id && window.prSocket && document.querySelector('#nerv-view[data-screen="releases"]'));
    await page.waitForTimeout(500);
    const reads = await page.evaluate(() => {window.prTest.send('initial',true);return window.prTest.reads.length;});
    await page.waitForTimeout(300);
    assert.equal(await page.evaluate(() => window.prTest.reads.length),reads);
    for (const phase of ['created','updated','passed','closed','merged']) {
      if (phase === 'passed') {
        await page.evaluate(() => window.prTest.send('slow'));
        await page.waitForFunction(() => Boolean(window.prTest.release));
      }
      await page.evaluate(p => {
        performance.clearMarks('nerv.release.pr.paint');
        window.prTest.send(p);
      }, phase);
      await page.waitForFunction(p => {
        const row = [...document.querySelectorAll('.release-pr-row')].find(el => el.textContent.includes('nerv/'+p));
        return row && (p !== 'passed' || row.innerText.includes('CI 통과')) &&
          (p !== 'closed' || row.innerText.includes('Closed')) &&
          (p !== 'merged' || (row.innerText.includes('Merged') && document.querySelector('.release-pr-head')?.title === 'a'.repeat(40))) &&
          performance.getEntriesByName('nerv.release.pr.paint').length;
      }, phase, {timeout:5000});
      const timing = await page.evaluate(() => performance.getEntriesByName('nerv.release.pr.paint').at(-1).detail);
      console.log('simulated',size,phase,JSON.stringify(timing));
      if (phase === 'passed') {
        await page.evaluate(() => window.prTest.release());
        await page.waitForTimeout(100);
        assert.equal(await page.locator('.release-pr-row').filter({hasText:'nerv/slow'}).count(),0);
      }
    }
    const calls = await page.evaluate(() => ({reads:window.prTest.reads,writes:window.prTest.writes}));
    assert.ok(calls.reads.slice(reads).length >= 6);
    for (const q of calls.reads.slice(reads)) {
      assert.equal(new URLSearchParams(q).get('async'),'1');
      assert.equal(new URLSearchParams(q).has('refresh'),false);
    }
    assert.deepEqual(calls.writes,[]);
    // No PR event is sent for these changes. Exercise both recovery paths.
    await page.evaluate(() => { window.prTest.phase = 'periodic'; });
    await page.evaluate(() => window.prTimers.forEach(run => run()));
    await page.locator('.release-pr-row').filter({hasText:'nerv/periodic'}).waitFor({timeout:5000});
    await page.evaluate(() => {
      window.prTest.phase = 'resync';
      window.prSocket._deliver({type:'stream.resync'});
    });
    await page.locator('.release-pr-row').filter({hasText:'nerv/resync'}).waitFor({timeout:5000});
    assert.deepEqual(await page.evaluate(() => window.prTest.writes),[]);
    assert.deepEqual(errors,[]);
    console.log('PASS release-pr-events',size,'PRs');
  } catch(e) {
    console.error(errors,await page.evaluate(() => [window.prTest.reads,window.prTest.phase,window.prSocket.readyState,document.querySelector('.release-pr-row')?.textContent,performance.getEntriesByName('nerv.release.pr.paint').length]));
    throw e;
  } finally { await page.close(); }
}

(async () => {
  const browser = await chromium.launch({headless:true});
  try { for (const size of [1,26]) await verify(browser,size); }
  finally { await browser.close(); }
})().catch(e => {console.error(e); process.exitCode=1;});
