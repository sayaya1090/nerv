// Run with node test/release-soak.cjs <local static demo URL>.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');

async function run(url, standalone) {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({locale:'ko-KR'});
    const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    const report = {
      advisory:true, deployment_milestone_id:'rollout-orders',stage_id:'orders-staging',
      instance:'test-process', started:'2026-12-28T04:41:32Z',
      from:'2026-12-28T04:41:42Z', to:'2026-12-28T04:41:52Z',
      source:'test only', samples:2, restarts:0, rss_missing:0,
      candidate_sha:'a'.repeat(40),
      authenticated_console_smoke:'a'.repeat(40)+'/smoke-1054',
      rss_first_bytes:1048576, rss_last_bytes:2097152, rss_peak_bytes:2097152,
      ws:{observed:1, opened:1, active:1, normal:0, abnormal:0, write_errors:0},
      sse:{observed:0}, tls:{certificate:2,plain_http:4,timeout:1,eof:1,other:0},
      gaps:['interval_gap']
    };
    if (standalone) delete report.tls;
    const id = standalone ? report.deployment_milestone_id : 'observe-orders';
    if (!standalone) report.soak_milestone_id = id;
    // Inject only in the browser fixture. Never modify the published demo.
    await page.route('**/demo-mock.js*', async route => {
      const response = await route.fetch();
      const body = (await response.text())
        .replace('milestone_id: "m1_unit"', `milestone_id: "${id}"`)
        .replace('const rels = rawRels.map(r => {', 'const rels = rawRels.map(r => { r.soak = {...' +
          JSON.stringify(report) + ', stage_id:window.testStage || "orders-staging", sha:r.release.deployment?.candidate_sha, samples:window.testSamples || 2};');
      await route.fulfill({response, body});
    });
    await page.goto(url);
    await page.getByText('관리자로 체험',{exact:true}).click();
    await page.locator('.dash-actions').waitFor();
    await page.evaluate(() => window.NervConsole.go('/releases'));
    const card = page.locator(`[data-milestone-key*="${id}"]`).first();
    await card.locator('.ms-detail-open-btn').click({timeout:10000});
    const panel = page.locator('#ms-detail-modal [data-soak]');
    await panel.waitFor({timeout:5000});
    const content = await panel.textContent();
    assert.ok(content.includes('후보 SHA') && content.includes(report.authenticated_console_smoke), content);
    for (const expected of ['test-process','표본 없음','1 / 1 / 1 / 0 / 0 / 0',standalone ? 'TLS 미관측' : '2 / 4 / 1 / 1 / 0','관측 공백','참고용']) {
      assert.ok(content.includes(expected), content);
    }
    await panel.evaluate(el => {
      window.soakChanges = 0;
      new MutationObserver(() => window.soakChanges++).observe(el, {childList:true, subtree:true});
    });
    const refresh = () => page.evaluate(() => document.getElementById('refresh').click());
    await refresh();
    await page.waitForTimeout(500);
    assert.equal(await page.evaluate(() => window.soakChanges), 0);
    await page.evaluate(() => window.testSamples = 3);
    await refresh();
    await page.waitForFunction(() => document.querySelector('[data-soak]')?.textContent.includes('3 / 0'), null, {timeout:5000});
    assert.equal(await page.evaluate(() => window.soakChanges), 1);
    await page.evaluate(() => window.testStage = 'orders-other');
    await refresh();
    await page.waitForFunction(() => !document.querySelector('[data-soak]')?.textContent.includes('test-process'), null, {timeout:5000});
    assert.ok(!(await panel.textContent()).includes(report.authenticated_console_smoke));
    assert.deepEqual(errors, []);
    console.log('PASS', id, 'soak: unchanged 0 DOM updates, new sample 1 update, other stage hidden, pageerror 0');
  } finally {
    await browser.close();
  }
}
run(process.argv[2],false).then(() => run(process.argv[2],true)).catch(e => { console.error(e); process.exitCode=1; });
