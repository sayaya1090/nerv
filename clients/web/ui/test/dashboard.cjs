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
  let empty = false, releaseFailure = false, withWorkloads = true, resume;
  const held = new Promise(resolve => { resume = resolve; });
  const stamp = new Date().toISOString();
  await page.routeWebSocket('**/api/stream?*', socket => socket.onMessage(() => {}));
  await page.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== origin) return route.abort();
    const send = json => route.fulfill({json});
    if (empty && ['/api/inbox','/api/cases','/api/routines/runs','/api/releases','/api/agents'].includes(url.pathname)) {
      return send({items:[],cases:[],runs:[],routines:[],releases:[],agents:[],companion_workloads:[]});
    }
    switch (url.pathname) {
      case '/auth/options': return send({});
      case '/api/stream/ticket': return send({ticket:'mock'});
      case '/api/menus': return send({
        zone:'secure', workspace:{workspace_id:'nerv',name:'Nerv',role:viewer?'viewer':'admin'},
        workspaces:[{workspace_id:'nerv',name:'Nerv'}],can_operate:!viewer,
        menus:['dashboard',...viewer?[]:['inbox'],'cases','releases','seats','agents','hub'].map(id => ({id,title:id,path:id==='seats'?'/companions':id==='cases'?'/work':'/'+id}))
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
        return send({releases:[
          {release:{release_id:'REL-1',version:'v2',state:'testing',stage_upstreams:{prod:['staging']},stage_states:{staging:'testing'}},
            blocking_upstreams:{prod:'staging'}, readiness:{milestones_total:4,milestones_passed:3,blockers:['staging','gate-2','gate-3']}},
          {release:{release_id:'REL-0',version:'v1',state:'released',deployment_receipts:[{stage_id:'prod',version:'v1',deployed_at:stamp},{stage_id:'staging',version:'v1',deployed_at:stamp}]},
            readiness:{milestones_total:3}, back_merge:recovered ? {status:'merged'} : {status:'blocked',reason:'conflict'}},
          {release:{release_id:'REL-2',version:'v3',state:'planned'}, readiness:{milestones_total:2,milestones_passed:0}}
        ]});
      case '/api/agents':
        return send({
          zone:'secure', workspace_id:'nerv', agents:[],
          companion_workloads: withWorkloads ? [
            {seat_id:'qa', display_name:'QA Bot', status:'running', delegate:'agy', model:'gemini',
              cases_count_24h:1, routines_count_24h:0, current_work:[{kind:'case', id:'CASE-2', title:'Testing', status:'running'}],
              recent_work:[], upcoming_work:[]}
          ] : []
        });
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
    // CASE-NERV-1132: companion workloads at top, flow removed, duplicate activeWork removed when workloads exist
    await board.locator('#companion-workloads-panel').waitFor();
    assert.equal(await board.locator('.dash-flow').count(), 0, 'redundant flow section must be removed from /dashboard');
    assert.equal(await board.locator('.dash-active-work').count(), 0, 'duplicate activeWork must be omitted when companion_workloads is present');
    const topOrderOk = await page.evaluate(() => {
      const w = document.querySelector('#companion-workloads-panel')?.getBoundingClientRect();
      const a = document.querySelector('.dash-actions')?.getBoundingClientRect();
      const r = document.querySelector('.dash-releases')?.getBoundingClientRect();
      return Boolean(w && a && r && w.top < a.top && w.top < r.top);
    });
    assert.equal(topOrderOk, true, 'companion workloads must appear above actions and releases');
    assert.equal(await page.locator('.dash-actions article').count(),4);
    assert.match(await page.locator('.dash-actions article').first().innerText(),/conflict/);
    assert.equal(await page.locator('.dash-actions article').first().getAttribute('data-tone'), 'error');
    assert.match(await board.innerText(),/×2/);
    // CASE-NERV-967: no ×1 or empty — placeholder in actions; meaningful timestamp label present; no card overflow on 360px/1440px
    const actionsText = await page.locator('.dash-actions').innerText();
    assert.doesNotMatch(actionsText,/×1|·\s*—/);
    assert.match(actionsText,/최근 발생|Last occurred/i);
    assert.match(actionsText,/CASE-VERY-LONG-IDENTIFIER-2026-REGRESSION-CHECK/);
    const actionClipped = await page.locator('.dash-actions article').evaluateAll(cards => cards.some(c => c.scrollWidth > c.clientWidth + 1));
    assert.equal(actionClipped,false,'dashboard action card must not clip horizontally at width ' + width);
    assert.doesNotMatch(await board.innerText(),/WRONG|FOREIGN/);
    assert.match(await page.locator('.dash-releases').innerText(),/v1[\s\S]*released/);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth),true);
    const columns = await page.locator('.dash-grid').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length);
    assert.equal(columns,width<=430?1:2);
    assert.equal(await page.locator('.dash-release-group[data-release-group="live"]').count(), 1);
    assert.equal(await page.locator('.dash-release-group[data-release-group="candidates"]').count(), 1);
    // CASE-NERV-1132: MD3 linear progress + semantic state badge + compact overflow fold + mobile blocker chip
    const gateBar = board.locator('.dash-gate-progress md-linear-progress.dash-gate-bar').first();
    assert.equal(await gateBar.getAttribute('data-total'),'4');
    assert.equal(await gateBar.getAttribute('data-passed'),'3');
    assert.equal(await gateBar.getAttribute('data-tone'),'blocked');
    assert.equal(await board.locator('.dash-gate-unknown').count(),1);
    assert.ok((await board.locator('.dash-release-state-badge[data-tone]').count()) >= 2);
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node').count()) >= 2);
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node[data-tone="blocked"]').count()) >= 1);
    assert.equal(await board.locator('.dash-rails, .dash-rail-row').count(), 0, 'duplicate companion activity rails must be removed from /dashboard');
    assert.equal(await board.locator('.dash-hill, .dash-hill-svg').count(), 0, 'hill chart must be removed from /dashboard');
    assert.ok((await board.locator('.dash-release-more-fold').count()) >= 1, 'extra live stages or candidate releases must fold compactly');
    if (width <= 430) {
      const orderOk = await page.evaluate(() => {
        const a = document.querySelector('.dash-actions')?.getBoundingClientRect();
        const r = document.querySelector('.dash-releases')?.getBoundingClientRect();
        return Boolean(a && r && a.top < r.top);
      });
      assert.equal(orderOk, true, 'mobile dashboard must display actions before releases');
      assert.equal(await board.locator('.dash-blocker-mobile-chip').first().isVisible(), true, 'mobile must show compact blocker chip');
      assert.equal(await board.locator('.dash-blocker-desktop-list').first().isVisible(), false, 'mobile must hide verbose desktop blocker lines');
    }
    // Verify fallback activeWork when companion_workloads is empty
    withWorkloads = false;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await board.locator('.dash-active-work .dash-view-all-work').waitFor();
    assert.match(await board.locator('.dash-active-work').textContent(),/qa/);
    assert.match(await board.locator('.dash-active-work .dash-action-link').getAttribute('href'),/work\/runs\/RUN-2/);
    withWorkloads = true;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await board.locator('#companion-workloads-panel').waitFor();
    // Legacy /work/runs?flow=1 list mode still works
    await page.evaluate(() => window.NervConsole.go('/work/runs?flow=1&seat_id=qa&type=case&status=running'));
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
      const refresh = board.locator('.dash-top .dash-refresh-btn');
      releaseFailure = true;
      await refresh.click();
      await board.locator('#dash-sync').filter({hasText:/Refreshing|갱신 중/i}).waitFor();
      resume();
      await board.locator('.dash-releases .dash-alert').waitFor();
      assert.equal(await board.locator('.dash-release-group').count(),0);
      releaseFailure = false;
      empty = true;
      await refresh.click();
      await board.locator('[role=alert]').waitFor({state:'detached'});
      assert.equal(await board.locator('.dash-actions article').count(),0);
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
