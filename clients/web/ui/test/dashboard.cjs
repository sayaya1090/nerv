'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {chromium} = require('playwright');
const origin = 'http://127.0.0.1:19286';
const root = path.resolve(__dirname, '../build/console');

async function check(browser, width) {
  const page = await browser.newPage({viewport:{width,height:850}, hasTouch:true, reducedMotion:'reduce'});
  page.setDefaultTimeout(7000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  let fail = false, viewer = false, recovered = false, calls = 0;
  let empty = false, releaseFailure = false, resume;
  const held = new Promise(resolve => { resume = resolve; });
  const stamp = new Date().toISOString();
  await page.routeWebSocket('**/api/stream?*', socket => socket.onMessage(() => {}));
  await page.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== origin) return route.abort();
    const send = json => route.fulfill({json});
    if (empty && ['/api/inbox','/api/cases','/api/routines/runs','/api/releases'].includes(url.pathname)) {
      return send({items:[],cases:[],runs:[],routines:[],releases:[]});
    }
    switch (url.pathname) {
      case '/auth/options': return send({});
      case '/api/stream/ticket': return send({ticket:'mock'});
      case '/api/menus': return send({
        zone:'secure', workspace:{workspace_id:'nerv',name:'Nerv',role:viewer?'viewer':'admin'},
        workspaces:[{workspace_id:'nerv',name:'Nerv'}],can_operate:!viewer,
        menus:['dashboard',...viewer?[]:['inbox'],'cases','releases','seats','hub'].map(id => ({id,title:id,path:id==='seats'?'/companions':id==='cases'?'/work':'/'+id}))
      });
      case '/api/inbox':
        calls++;
        return send({items:[
          ...[1,2].map(i => ({case_id:'CASE-2',decision_id:'D'+i,kind:'review',headline:'Review'})),
          {case_id:'CASE-VERY-LONG-IDENTIFIER-2026-REGRESSION-CHECK',zone:'secure',decision_id:'D-SINGLE',kind:'review',headline:'Single approval'}
        ]});
      case '/api/cases':
        return send({cases:[
          {case_id:'CASE-337',goal:'Review prod',state:'coordinating',zone:'secure',workspace_id:'nerv',
            dashboard:{held:true,checked:3,attempts:2,last_at:stamp},verification_target:{release_id:'REL-1',stage_id:'prod'}},
          {case_id:'CASE-2',goal:'Testing',zone:'secure',state:'cell_running',assigned_seat:'qa',active_runs:[{run_id:'RUN-2',updated_at:stamp,latest_output:'testing',seat_id:'qa'}]},
          {case_id:'WRONG',zone:'open',state:'at_risk'}, {case_id:'FOREIGN',workspace_id:'other',state:'at_risk'}
        ]});
      case '/api/routines/runs':
        if (fail) return route.fulfill({status:503,json:{error:'busy'}});
        return send({runs:[{run_id:'RUN-HIST-1',routine_id:'R1',seat_id:'bot',status:'succeeded',started_at:stamp,finished_at:stamp}],routines:[{id:'R1',title:'Daily',enabled:true,seat_id:'bot',next_run_at:stamp}]});
      case '/api/releases':
        if (releaseFailure) {
          await held;
          return route.fulfill({status:503,json:{error:'busy'}});
        }
        return send({releases:[{release:{release_id:'REL-1',version:'v2',state:'testing',stage_upstreams:{prod:['staging']},stage_states:{staging:'testing'}},
          blocking_upstreams:{prod:'staging'}, readiness:{milestones_total:4,milestones_passed:3,blockers:['staging']}},
          {release:{release_id:'REL-0',version:'v1',state:'released',deployment_receipts:[{stage_id:'prod',version:'v1',deployed_at:stamp}]},
            readiness:{milestones_total:3}, back_merge:recovered ? {status:'merged'} : {status:'blocked',reason:'conflict'}}]});
      case '/api/seats': return send({seats:{}});
    }
    if (url.pathname.startsWith('/api/')) return send({});
    const file = path.join(root,url.pathname);
    return route.fulfill({path:fs.existsSync(file) && fs.statSync(file).isFile()?file:path.join(root,'index.html')});
  });
  async function login(target) {
    await page.goto(origin+target);
    if (await page.locator('#token input').isVisible()) {
      await page.locator('#token input').fill('test-dashboard');
      await page.locator('#token input').press('Enter');
    }
    await page.locator('#workspace:not([hidden])').waitFor();
  }
  try {
    await login('/');
    const board = page.locator('#nerv-view > .dash[data-panel-key="dashboard-shell"]');
    await board.waitFor();
    assert.equal(await page.locator('#nerv-view .dash').count(), 1, 'overview and details share one dashboard root');
    assert.equal(new URL(page.url()).pathname,'/dashboard');
    assert.equal(await page.locator('.dash-actions article').count(),4);
    assert.match(await page.locator('.dash-actions article').first().innerText(),/conflict/);
    assert.match(await board.innerText(),/×2/);
    // CASE-NERV-967: no ×1 or empty — placeholder in actions; meaningful timestamp label present; no card overflow on 360px/1440px
    const actionsText = await page.locator('.dash-actions').innerText();
    assert.doesNotMatch(actionsText,/×1|·\s*—/);
    assert.match(actionsText,/최근 발생|Last occurred/i);
    assert.match(actionsText,/CASE-VERY-LONG-IDENTIFIER-2026-REGRESSION-CHECK/);
    const actionClipped = await page.locator('.dash-actions article').evaluateAll(cards => cards.some(c => c.scrollWidth > c.clientWidth + 1));
    assert.equal(actionClipped,false,'dashboard action card must not clip horizontally at width ' + width);
    assert.doesNotMatch(await board.innerText(),/WRONG|FOREIGN/);
    assert.match(await page.locator('.dash-releases').innerText(),/v1[\s\S]*released[\s\S]*blocked/);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth),true);
    const columns = await page.locator('.dash-grid').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length);
    assert.equal(columns,width<=430?1:2);
    // CASE-NERV-977: KPI 4-col on desktop / 2x2 on mobile, actions above releases on mobile, live/candidate split, active work summary
    const kpiCols = await page.locator('.dash-metrics').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length);
    assert.equal(kpiCols, width <= 430 ? 2 : 4);
    assert.equal(await page.locator('.dash-release-group[data-release-group="live"]').count(), 1);
    assert.equal(await page.locator('.dash-release-group[data-release-group="candidates"]').count(), 1);
    await page.locator('.dash-active-work .dash-view-all-work').waitFor();
    assert.deepEqual(await board.locator('.dash-kpi').evaluateAll(links => links.map(a => a.dataset.flow)),
      ['running','delayed','failed','scheduled']);
    assert.equal(await board.locator('.dash-gate-progress progress').getAttribute('max'),'4');
    assert.equal(await board.locator('.dash-gate-progress progress').getAttribute('value'),'3');
    assert.equal(await board.locator('.dash-gate-unknown').count(),1);
    assert.match(await board.locator('.dash-active-work').textContent(),/qa/);
    assert.match(await board.locator('.dash-active-work .dash-action-link').getAttribute('href'),/work\/runs\/RUN-2/);
    // CASE-NERV-1008 / CASE-NERV-1068: flow ratio bar, 7d trend SVG, release stage lineage bar, companion rails + workload-bar (hill chart removed)
    await board.locator('.dash-flow-ratio a').first().waitFor();
    await board.locator('.dash-trend-svg').waitFor();
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node').count()) >= 2);
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node[data-tone="blocked"]').count()) >= 1);
    assert.ok((await board.locator('.dash-rails .dash-rail-row').count()) >= 2);
    assert.ok((await board.locator('.workload-bar.dash-rail-workload').count()) >= 2);
    assert.equal(await board.locator('.dash-hill, .dash-hill-svg').count(), 0, 'hill chart must be removed from /dashboard');
    const vizClipped = await board.locator('.dash-rail-row, .dash-flow-viz').evaluateAll(els => els.some(e => e.scrollWidth > e.clientWidth + 2));
    assert.equal(vizClipped, false, 'dashboard visualizations must not clip horizontally at width ' + width);
    if (width <= 430) {
      const orderOk = await page.evaluate(() => {
        const a = document.querySelector('.dash-actions')?.getBoundingClientRect();
        const r = document.querySelector('.dash-releases')?.getBoundingClientRect();
        return Boolean(a && r && a.top < r.top);
      });
      assert.equal(orderOk, true, 'mobile dashboard must display actions before releases');
    }
    const pickDashSelect = async (locator, val) => {
      await locator.evaluate((el, v) => {
        el.value = v;
        el.dispatchEvent(new Event('change', {bubbles: true}));
      }, val);
    };
    await pickDashSelect(page.locator('.dash-bar md-outlined-select[name="seat_id"]'), 'qa');
    await page.waitForURL(/seat_id=qa/);
    await pickDashSelect(page.locator('.dash-bar md-outlined-select[name="type"]'), 'case');
    await page.waitForURL(/type=case/);
    await page.locator('.dash-metrics [data-flow="scheduled"] strong').getByText('0').waitFor();
    const running = page.locator('[data-flow="running"]');
    assert.equal(await running.locator('strong').innerText(),'1');
    if (width>430) {await running.focus();await page.keyboard.press('Enter');}
    else await running.tap();
    await page.locator('.dash-flow article').waitFor();
    assert.equal(await page.locator('.dash-flow article').count(),1);
    assert.equal(new URL(page.url()).searchParams.get('ws'),'nerv');
    assert.equal(new URL(page.url()).searchParams.get('seat_id'),'qa');
    await page.locator('.dash-flow article a').last().click();
    await page.waitForURL(url => url.pathname === '/work/runs/RUN-2');
    assert.equal(new URL(page.url()).searchParams.get('ws'),'nerv');
    const runCard = page.locator('.work-view').getByRole('article');
    await runCard.getByText('RUN-2', {exact:true}).waitFor();
    await runCard.getByRole('link', {name:'CASE-2', exact:true}).waitFor();
    await page.goBack();
    await page.locator('.dash-flow article').waitFor();
    assert.equal(new URL(page.url()).searchParams.get('type'),'case');
    await page.goBack();
    await page.locator('.dash-actions').waitFor();
    fail=true;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await page.locator('.dash [role=alert]').waitFor();
    fail=false;
    recovered=true;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await page.locator('.dash [role=alert]').waitFor({state:'detached'});
    assert.equal(await page.locator('.dash-actions article').count(),3);
    assert.doesNotMatch(await board.innerText(),/conflict/);
    if (width === 360 || width === 1440) {
      await page.evaluate(()=>window.NervConsole.go('/dashboard'));
      await board.locator('.dash-kpi[data-flow="scheduled"] strong').getByText('1').waitFor();
      const refresh = board.locator('.dash-top .dash-refresh-btn');
      releaseFailure = true;
      await refresh.click();
      await board.locator('#dash-sync').filter({hasText:/Refreshing|갱신 중/i}).waitFor();
      resume();
      await board.locator('.dash-releases .dash-alert').waitFor();
      assert.equal(await board.locator('.dash-release-group').count(),0);
      releaseFailure = false;
      fail = true;
      await refresh.click();
      await board.locator('.dash-active-work .dash-alert').waitFor();
      assert.deepEqual(await board.locator('.dash-kpi-count').allTextContents(),Array(4).fill('—'));
      assert.equal(await board.locator('.dash-active-row').count(),1);
      fail = false;
      empty = true;
      await refresh.click();
      await board.locator('[role=alert]').waitFor({state:'detached'});
      assert.deepEqual(await board.locator('.dash-kpi-count').allTextContents(),Array(4).fill('0'));
      assert.equal(await board.locator('article').count(),0);
      empty = false;
    }
    if (width>430) {
      viewer=true;
      await login('/cases/CASE-2?ws=nerv');
      assert.equal(new URL(page.url()).pathname,'/work/cases/CASE-2');
      const before=calls;
      await page.evaluate(()=>window.NervConsole.go('/dashboard'));
      await board.waitFor();
      assert.equal(calls,before);
      assert.equal(await page.locator('.dash-actions article').count(),1);
    }
    assert.deepEqual(errors,[]);
    console.log('PASS dashboard',width);
  } catch(err) {
    console.error(page.url(),errors,(await page.locator('#nerv-view').innerText()).slice(0,550));
    throw err;
  } finally { await page.close(); }
}

(async()=>{
  const browser=await chromium.launch({executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH});
  try { for(const width of [1440,360,375,390,430]) await check(browser,width); }
  finally {await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1;});
