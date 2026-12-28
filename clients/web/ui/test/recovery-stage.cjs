'use strict';

// NERV_TEST_RECOVERY_BROWSER=1 go test ./internal/adapter/web -run TestRecoveryStageRoundTrip -count=1
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {loginTo, makeBaseMenus, origin, resolveStaticAsset} = require('./e2e-console-regressions.cjs');
const [backend, stage, title, drill, access] = process.argv.slice(2);

async function run() {
  assert.equal(new URL(backend).hostname, '127.0.0.1');
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({locale: stage === 'nerv-prod' ? 'ko-KR' : 'en-US'});
    page.setDefaultTimeout(7000);
    const api = '/api/projects/' + stage;
    const headers = {'X-Nerv-Token': 'manager'};
    const read = async () => {
      const res = await page.request.get(backend + '/api/projects?zone=secure', {headers});
      assert.equal(res.status(), 200);
      return (await res.json()).projects;
    };
    await page.routeWebSocket('**/api/stream?*', ws => ws.onMessage(() => ws.send(JSON.stringify({type:'stream.ready', zone:'secure', cursors:{}}))));
    await page.route(origin + '/**', async route => {
      const url = new URL(route.request().url());
      if (url.pathname === api && route.request().method() === 'PUT') {
        return route.fulfill({response: await page.request.put(backend + api, {headers, data: route.request().postDataJSON()})});
      }
      if (url.pathname === '/api/releases') return route.fulfill({json:{zone:'secure', projects:await read(), releases:[], cases:[], issues:[], can_plan_workspace_release:true}});
      if (url.pathname === '/api/menus') return route.fulfill({json:{zone:'secure',manager:true,can_manage:true,can_operate:true,node_admin:true,menus:makeBaseMenus()}});
      if (url.pathname === '/api/stream/ticket') return route.fulfill({json:{ticket:'fixture'}});
      if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/auth/')) return route.fulfill({json:{}});
      return route.fulfill({path: resolveStaticAsset(url.pathname)});
    });
    const open = () => loginTo(page, '/releases/stages/' + stage);
    const policy = page.locator('[data-milestone-id="out-of-band-deploy"] [data-ms-field="test_kind"]');
    const initial = (await read())[0];
    const milestones = initial.milestones;
    milestones[0].test_kind = 'pages';
    const seed = await page.request.put(backend + api, {headers, data:initial});
    assert.equal(seed.status(), 200, await seed.text());
    await open();
    await policy.waitFor({state:'visible'});
    assert.equal(await policy.evaluate(el => el.value), 'pages');
    const mode = page.locator('#proj-back_merge_mode');
    assert.equal(await mode.evaluate(el => el.value), 'disabled');
    await page.locator('#proj-pr_usage').click();
    await page.locator('#proj-pr_usage md-select-option[value="forbidden"]').click();
    milestones[0].test_kind = 'recovery_only';
    for (const explicit of [true, false]) {
      if (!explicit) delete milestones[0].test_kind;
      milestones[0].checklist = explicit ? ['first', 'second'] : [drill, access];
      milestones[0].title = explicit ? 'First edit' : title;
      await page.evaluate(items => window.__nervGuideRx.dispatch([{type:'fill', selector:'#proj-milestones', value:JSON.stringify(items)}]), milestones);
      await page.waitForFunction(t => document.querySelector('[data-milestone-id="out-of-band-deploy"] [data-ms-field="title"]')?.value === t, milestones[0].title);
      assert.equal(await policy.evaluate(el => el.value), 'recovery_only');
      const response = page.waitForResponse(r => r.url().endsWith(api) && r.request().method() === 'PUT');
      await page.locator('#proj-submit-btn').click();
      const res = await response;
      assert.equal(res.status(), 200, await res.text());
      for (const p of [res.request().postDataJSON(), await res.json(), (await read())[0]]) {
        assert.equal(p.back_merge_mode, 'disabled');
        assert.equal(p.pr_usage, 'forbidden');
        assert.equal(p.milestones[0].test_kind, 'recovery_only');
        assert.equal(p.milestones[0].title, milestones[0].title);
        assert.deepEqual(p.milestones[0].checklist, milestones[0].checklist);
        assert.equal(p.milestones[1].milestone_id, 'prod-smoke-rollback');
      }
      await open();
      await policy.waitFor({state:'visible'});
      assert.equal(await policy.evaluate(el => el.value), 'recovery_only');
    }
    console.log('PASS', stage, 'guide → control → PUT → 200 → GET → reload');
  } finally {
    await browser.close();
  }
}
run().catch(err => { console.error(err); process.exitCode = 1; });
