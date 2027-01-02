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
  let mutations = 0, preview = false;
  const review = ['426','427','NERV-1144','NERV-1145','NERV-1148','NERV-1149','NERV-1150','NERV-1151','STALE-BD4C99DA'];
  const failed = {'81e90605-r2':'427','147cb5bd-r2':'NERV-1144','3171edbc-r2':'NERV-1149','eadcb86e':'NERV-1150','7bd6e1b7':'STALE-BD4C99DA'};
  const legacy = [
    ...review.map(id => ({case_id:'CASE-'+id,state:'coordinating',progress:{state:'review',next:'Compare candidate'},
      peer_work:Object.entries(failed).filter(([,p])=>p===id).map(([key])=>({id:key,to:'ui',child_case:'CASE-peer-'+key,status:'delivered',failed:true,request:'Review UI'}))})),
    ...['415','416','421'].map(id=>({case_id:'CASE-'+id,state:'investigating',progress:{state:'superseded',history:true,target:id==='415'?'CASE-424':'CASE-425'}})),
    ...Object.entries(failed).map(([key,p])=>({case_id:'CASE-peer-'+key,state:'at_risk',parent_case:'CASE-'+p,progress:{state:'failed_handoff',history:true,target:'CASE-'+p}}))
  ].map(c=>({...c,zone:'secure',workspace_id:'nerv',goal:'Review '+c.case_id,assigned_seat:'qa'}));
  legacy[1].dispatch_history = ['assignment','manual','consult_resume'].flatMap((source,i)=>
    ['queued','dispatch','started'].map((phase,k)=>({source,phase,seat_id:'qa',at:'2026-12-29T00:0'+i+':0'+k+'Z',
      request_id:'REQ-'+i,position:k===0?1:0,run_id:k===2?'RUN-TRACE-'+i:''})));
  let fail = false, viewer = false, recovered = false, calls = 0;
  let empty = false, releaseFailure = false, withWorkloads = true, withFailedKpi = false, resume;
  const held = new Promise(resolve => { resume = resolve; });
  const stamp = new Date().toISOString();
  await page.routeWebSocket('**/api/stream?*', socket => socket.onMessage(() => {}));
  await page.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url());
    if (url.origin !== origin) return route.abort();
    if (req.method() !== 'GET' && /^\/api\/(cases|releases|issues)(\/|$)/.test(url.pathname)) mutations++;
    const send = json => route.fulfill({json});
    if (preview && url.pathname === '/api/cases/CASE-427/solve' && req.method()==='POST') {
      assert.equal(req.postDataJSON().seat_id,'qa');
      legacy[1].progress={state:'queued',owner:'qa'};
      legacy[1].queued=true;
      legacy[1].queue_position=1;
      return send({async:true,queued:true,queue_position:1,request_id:'REQ-RECOVERY'});
    }
    if (empty && ['/api/inbox','/api/cases','/api/routines/runs','/api/releases','/api/agents'].includes(url.pathname)) {
      return send({items:[],cases:[],runs:[],routines:[],releases:[],agents:[],companion_workloads:[]});
    }
    if (preview && /^\/api\/cases\/[^/]+$/.test(url.pathname)) {
      return send({cases:legacy.filter(c => c.case_id === url.pathname.split("/").pop())});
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
        if (preview) return send({cases:legacy});
        return send({cases:[
          {case_id:'CASE-337',goal:'Review prod',state:'coordinating',zone:'secure',workspace_id:'nerv',
            dashboard:{held:true,checked:3,attempts:2,last_at:stamp},verification_target:{release_id:'REL-1',stage_id:'prod'}},
          {case_id:'CASE-2',goal:'Testing',zone:'secure',state:'cell_running',assigned_seat:'qa',active_runs:[{run_id:'RUN-2',updated_at:stamp,latest_output:'testing',seat_id:'qa'}]},
          ...Array.from({length:3},(_,i)=>({case_id:'EXPIRED-'+i,state:'investigating',progress:{history:true,state:'superseded'}})),
          ...Array.from({length:5},(_,i)=>({case_id:'DELIVERED-'+i,state:'at_risk',progress:{history:true,state:'failed_handoff'}})),
          ...Array.from({length:9},(_,i)=>({case_id:'WAIT-'+i,state:'coordinating',assigned_seat:'qa',progress:{state:'waiting'}})),
          {case_id:'WRONG',zone:'open',state:'at_risk'}, {case_id:'FOREIGN',workspace_id:'other',state:'at_risk'}
        ]});
      case '/api/routines/runs':
        if (fail) return route.fulfill({status:503,json:{error:'busy'}});
        return send({
          runs:[{run_id:'RUN-HIST-1',routine_id:'R1',seat_id:'bot',status:'succeeded',started_at:stamp,finished_at:stamp}],
          routines:[
            {id:'R1',title:'Daily',enabled:true,seat_id:'bot',next_run_at:stamp},
            ...(withFailedKpi ? [{id:'R-FAIL',title:'Nightly',enabled:true,seat_id:'bot',last_status:'failed',last_run_at:stamp,consecutive_errors:1}] : [])
          ]
        });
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
            {seat_id:'qa', display_name:'조직 분석', status:'running', delegate:'agy', model:'gemini',
              cases_count_24h:1, routines_count_24h:0, current_work:[{kind:'case', id:'CASE-2', title:'Testing', status:'running'}],
              recent_work:[], upcoming_work:[
              {kind:'case',id:'WAIT-0',title:'Cross-check',progress:{state:'waiting',target:'console-build',owner:'qa',next:'Compare candidate'}},
              {kind:'case',id:'WAIT-1',title:'Retry',queue_position:2}]}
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
    // CASE-NERV-1501: Redundant standalone signal strip is removed; Work Flow KPIs + Bottleneck summary live inside cards.
    await board.locator('#companion-workloads-panel').waitFor();
    assert.equal(await board.locator('.dash-signal-strip').count(), 0, 'CASE-NERV-1501: standalone signal strip must be removed');
    const metric = key => board.locator(`.dash-flow a.dash-kpi[data-flow="${key}"]`);
    assert.equal(await board.locator('.dash-flow').count(), 1);
    assert.equal(await board.locator('.dash-flow .dash-metrics a.dash-kpi').count(), 4);
    assert.equal(await metric('running').getAttribute('data-tone'), 'info');
    assert.equal(await metric('delayed').getAttribute('data-tone'), 'warn');
    assert.equal(await metric('failed').getAttribute('data-tone'), 'neutral');
    assert.equal(await metric('scheduled').getAttribute('data-tone'), 'neutral');
    assert.equal(await board.locator('.dash-active-work').count(), 0, 'duplicate activeWork must be omitted when companion_workloads is present');
    const topOrderOk = await page.evaluate(({vw}) => {
      const w = document.querySelector('#companion-workloads-panel')?.getBoundingClientRect();
      const f = document.querySelector('.dash-flow')?.getBoundingClientRect();
      const a = document.querySelector('.dash-actions')?.getBoundingClientRect();
      const r = document.querySelector('.dash-releases')?.getBoundingClientRect();
      if (!w || !f || !a || !r) return false;
      // CASE-NERV-1501: Workloads sits on top; on mobile Action Required promotes above Work Flow & Releases, on desktop Work Flow spans above Actions/Releases.
      return vw <= 880
        ? (w.top < a.top && a.top < f.top && f.top < r.top)
        : (w.top < f.top && f.top < a.top && f.top < r.top);
    }, {vw:width});
    assert.equal(topOrderOk, true, 'unexpected dashboard section order');
    assert.equal(await board.locator('.dash-actions .dash-bottleneck-summary').count(), 1, 'CASE-NERV-1528: pure bottleneck summary must render');
    assert.equal(await board.locator('.dash-actions .dash-bottleneck-kpi').count(), 4, 'CASE-NERV-1528: 4 bottleneck KPI tiles (total, urgent, longest wait, affected)');
    assert.equal(await board.locator('.dash-actions .dash-bottleneck-cat').count(), 3, 'CASE-NERV-1528: 3 bottleneck category breakdown rows');
    assert.equal(await board.locator('.dash-actions .dash-action-quick-btn, .dash-actions .dash-action-retry-btn').count(), 0, 'CASE-NERV-1528: per-row shortcut buttons must be removed');
    assert.equal(await page.locator('.dash-actions article, .dash-actions .dash-row, .dash-actions .dash-bottleneck-row').count(), 0, 'CASE-NERV-1528: individual action rows must be completely removed');
    assert.equal(await board.locator('.dash-actions .dash-actions-overflow-link').count(), 0, 'CASE-NERV-1528: overflow list link must be removed in favor of single header inbox link');
    assert.equal(await board.locator('.dash-actions .dash-section-head a[href*="/inbox"]').count(), 1, 'CASE-NERV-1528: single Decision inbox entry link in header');
    const actionsText = await page.locator('.dash-actions').innerText();
    assert.equal(await board.locator('.dash-actions .dash-bottleneck-kpi[data-metric="affected"] .dash-bottleneck-kpi-val').innerText(), '4');
    assert.match(actionsText, /배포·병합 실패|Deploy\/merge failures/i);
    const actionsClipped = await page.locator('.dash-actions .dash-bottleneck-summary').evaluateAll(cards => cards.some(c => c.scrollWidth > c.clientWidth + 1));
    assert.equal(actionsClipped, false, 'dashboard bottleneck summary must not clip horizontally at width ' + width);
    assert.doesNotMatch(await board.innerText(),/WRONG|FOREIGN|EXPIRED-|DELIVERED-/);
    await board.locator('.workload-deck [aria-expanded="false"]').first().click();
    const workload = await board.locator('#companion-workloads-panel').textContent();
    assert.equal((await board.locator('[data-seat-workload="qa"] .workload-seat-name').textContent()).trim(), "조직 분석");
    assert.match(workload,/조직 분석 · console-build · Compare candidate/);
    assert.match(workload,/#2/);
    assert.match(await page.locator('.dash-releases').innerText(),/v2|REL-2/);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth),true);
    const columns = await page.locator('.dash-grid').evaluate(el => getComputedStyle(el).gridTemplateColumns.split(' ').length);
    assert.equal(columns,width<=430?1:2);
    // CASE-NERV-1528: Single top-priority active release focus board + 1-line compact summary strip for remaining releases
    assert.equal(await page.locator('.dash-release-group[data-release-group="active"]').count(), 1);
    assert.equal(await page.locator('.dash-releases .dash-release-focus').count(), 1, 'CASE-NERV-1528: exactly 1 top-priority active release focus board');
    assert.equal(await page.locator('.dash-releases .dash-release-card').count(), 1, 'CASE-NERV-1528: no multi-card release list');
    assert.equal(await page.locator('.dash-releases .dash-release-metric-card').count(), 3, 'CASE-NERV-1528: focus board shows 3 metric cards (gates, cases, PRs)');
    assert.equal(await page.locator('.dash-releases .dash-release-current-stage').count(), 1);
    assert.equal(await page.locator('.dash-stage-bar .dash-stage-node[data-current="true"]').count(), 1);
    assert.equal(await page.locator('.dash-releases .dash-release-next-action').count(), 1);
    assert.equal(await page.locator('.dash-releases .dash-release-others-strip').count(), 1, 'CASE-NERV-1528: remaining active releases fold into 1-line summary strip');
    assert.ok((await page.locator('.dash-releases .dash-release-other-chip').count()) >= 1, 'CASE-NERV-1528: remaining releases appear as compact version chips');
    assert.equal(await page.locator('.dash-releases .dash-release-more-fold').count(), 0, 'CASE-NERV-1528: old multi-card fold details must be removed');
    assert.equal(await page.locator('.dash-flow .dash-flow-trend[data-flow-trend="7d"]').count(), 1);
    assert.equal(await page.locator('.dash-flow .dash-trend-col').count(), 7);
    // MD3 linear progress + semantic state badge on focus board
    const gateBar = board.locator('.dash-gate-progress md-linear-progress.dash-gate-bar').first();
    assert.equal(await gateBar.getAttribute('data-total'),'4');
    assert.equal(await gateBar.getAttribute('data-passed'),'3');
    assert.equal(await gateBar.getAttribute('data-tone'),'blocked');
    assert.equal(await board.locator('.dash-release-state-badge[data-tone]').count(), 1);
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node').count()) >= 2);
    assert.ok((await board.locator('.dash-stage-bar .dash-stage-node[data-tone="blocked"]').count()) >= 1);
    assert.equal(await board.locator('.dash-rails, .dash-rail-row').count(), 0, 'duplicate companion activity rails must be removed from /dashboard');
    assert.equal(await board.locator('.dash-hill, .dash-hill-svg').count(), 0, 'hill chart must be removed from /dashboard');
    if (width <= 430) {
      const orderOk = await page.evaluate(() => {
        const a = document.querySelector('.dash-actions')?.getBoundingClientRect();
        const r = document.querySelector('.dash-releases')?.getBoundingClientRect();
        return Boolean(a && r && a.top < r.top);
      });
      assert.equal(orderOk, true, 'mobile dashboard must display actions before releases');
      assert.equal(await board.locator('.dash-blocker-desktop-list').first().isVisible(), true);
      assert.equal(await board.locator('.dash-blocker-item').first().isVisible(), true);
    }
    // Verify fallback activeWork when companion_workloads is empty
    withWorkloads = false;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await board.locator('.dash-active-work .dash-view-all-work').waitFor();
    await board.locator('.dash-active-work .dash-action-link').waitFor();
    assert.match(await board.locator('.dash-active-work').textContent(),/qa/);
    assert.match(await board.locator('.dash-active-work .dash-action-link').getAttribute('href'),/work\/runs\/RUN-2/);
    withWorkloads = true;
    await page.locator('.dash-top .dash-refresh-btn').click();
    await board.locator('#companion-workloads-panel').waitFor();
    assert.equal(await board.locator('.workload-kcard-id').filter({hasText:'WAIT-0'}).count(),1);
    assert.doesNotMatch(await board.innerText(),/EXPIRED-|DELIVERED-/);
    assert.equal(mutations,0,'dashboard review and refresh must never initiate recovery writes');
    if (width === 1440 || width === 360) {
      preview = true;
      const goCase = async id => {
        await page.evaluate(id=>window.NervConsole.go('/work/cases/'+id),id);
        await page.locator('[data-case-detail]').first().waitFor();
      };
      assert.equal(new Set(legacy.map(c=>c.case_id)).size,17);
      await goCase('CASE-415');
      await page.getByText('Superseded · CASE-424',{exact:true}).first().waitFor();
      await goCase('CASE-416');
      await page.getByText('Superseded · CASE-425',{exact:true}).first().waitFor();
      await goCase('CASE-peer-81e90605-r2');
      await page.getByText('Failure delivered · CASE-427',{exact:true}).first().waitFor();
      await goCase('CASE-427');
      await page.getByText(/CASE-peer-81e90605-r2.*Work failed/).first().waitFor();
      const trace = page.getByText('Recent execution requests',{exact:true});
      await trace.click();
      for(let i=0;i<3;i++) assert.equal(await page.getByText(new RegExp('RUN-TRACE-'+i)).count(),1);
      await page.reload();
      await login('/work/cases/CASE-427');
      await trace.waitFor();
      assert.equal(await trace.count(),1);
      assert.equal(mutations,0,'preview must not create, solve or publish');
      const submit = page.waitForResponse(r=>r.url().includes('/CASE-427/solve') && r.request().method()==='POST');
      await page.locator('#solve-case-btn').evaluate(el=>{el.click();el.click();});
      await submit;
      await login('/work/cases/CASE-427');
      await page.getByText('Queued #1',{exact:true}).first().waitFor();
      assert.equal(mutations,1,'duplicate click and reload must produce only one solve and no case/PR writes');
      console.log('PASS recovery double submit + reload, solve=1',width);
      preview = false;
      await login('/dashboard');
      await board.waitFor();
      console.log('PASS recovery preview 17, dispatch history and reload; preview writes=0',width);
    }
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
    await board.locator('[data-dash-top-alert]').waitFor({state:'hidden'});
    await board.locator('#dash-sync').filter({hasText:/As of|조회 기준/}).waitFor();
    assert.equal(await page.locator('.dash-actions article').count(), 0);
    assert.equal(await page.locator('.dash-actions .dash-bottleneck-kpi[data-metric="total"] .dash-bottleneck-kpi-val').innerText(), '3');
    assert.doesNotMatch(await board.innerText(),/conflict/);
    if (width === 360 || width === 1440) {
      await page.evaluate(()=>window.NervConsole.go('/dashboard'));
      const refresh = board.locator('.dash-top .dash-refresh-btn');
      releaseFailure = true;
      await refresh.click();
      await board.locator('#dash-sync').filter({hasText:/Refreshing|Loading|갱신 중|불러오는 중/i}).waitFor();
      resume();
      await board.locator('.dash-releases .dash-alert').waitFor();
      assert.equal(await board.locator('.dash-release-group').count(),0);
      releaseFailure = false;
      empty = true;
      await refresh.click();
      await board.locator('[role=alert]:visible').waitFor({state:'detached'});
      await board.locator('#dash-sync').filter({hasText:/As of|조회 기준/}).waitFor();
      assert.equal(await board.locator('.dash-actions article').count(),0);
      assert.equal(await metric('failed').getAttribute('data-tone'), 'neutral', '0 failed KPI must use neutral tone');
      empty = false;
      withFailedKpi = true;
      await refresh.click();
      await metric('failed').and(page.locator('[data-tone="error"]')).waitFor();
      await board.locator('.dash-actions .dash-bottleneck-summary').waitFor();
      // Verify WCAG AA contrast ratios (>= 4.5:1 text, >= 3.0:1 progress indicator) in both light and dark themes
      for (const theme of ['light', 'dark']) {
        await page.emulateMedia({ colorScheme: theme });
        await page.evaluate((th) => { document.documentElement.setAttribute('color-theme', th); }, theme);
        await page.waitForTimeout(80);
        const contrastReport = await page.evaluate(() => {
          const parseColor = (str) => {
            const m = String(str || '').match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
            return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null;
          };
          const resolveHexOrRgb = (val) => {
            const tmp = document.createElement('span');
            tmp.style.color = val;
            document.body.append(tmp);
            const c = getComputedStyle(tmp).color;
            tmp.remove();
            return parseColor(c);
          };
          const relLum = ([r, g, b]) => {
            const f = (v) => { const s = v / 255; return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4); };
            return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
          };
          const ratio = (c1, c2) => {
            const l1 = relLum(c1), l2 = relLum(c2);
            return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
          };
          const results = [];
          for (const kpi of document.querySelectorAll('.dash-flow a.dash-kpi, .dash-signal-grid a.dash-signal-item')) {
            const bg = parseColor(getComputedStyle(kpi).backgroundColor);
            for (const subSel of kpi.dataset.signal ? ['.dash-signal-label', '.dash-signal-count'] : ['.dash-kpi-label', '.dash-kpi-count']) {
              const fg = parseColor(getComputedStyle(kpi.querySelector(subSel)).color);
              results.push({ kind: `kpi:${kpi.dataset.signal || kpi.dataset.flow}:${kpi.dataset.tone}:${subSel}`, ratio: Number(ratio(fg, bg).toFixed(2)), min: 4.5 });
            }
          }
          for (const badge of document.querySelectorAll('.dash-releases .dash-release-state-badge')) {
            const st = getComputedStyle(badge);
            results.push({ kind: `release-badge:${badge.dataset.tone}`, ratio: Number(ratio(parseColor(st.color), parseColor(st.backgroundColor)).toFixed(2)), min: 4.5 });
          }
          for (const tile of document.querySelectorAll('.dash-actions .dash-bottleneck-kpi, .dash-actions .dash-bottleneck-cat[data-zero="false"]')) {
            const st = getComputedStyle(tile);
            results.push({ kind: `bottleneck:${tile.dataset.metric || tile.dataset.category}:${tile.dataset.tone}`, ratio: Number(ratio(parseColor(st.color), parseColor(st.backgroundColor)).toFixed(2)), min: 4.5 });
          }
          for (const bar of document.querySelectorAll('.dash-releases md-linear-progress.dash-gate-bar')) {
            const st = getComputedStyle(bar);
            const active = resolveHexOrRgb(st.getPropertyValue('--md-linear-progress-active-indicator-color').trim());
            const track = resolveHexOrRgb(st.getPropertyValue('--md-linear-progress-track-color').trim());
            if (active && track) {
              results.push({ kind: `gate-bar:${bar.dataset.tone}`, ratio: Number(ratio(active, track).toFixed(2)), min: 3.0 });
            }
          }
          return results;
        });
        assert.ok(contrastReport.length >= 10, `expected >=10 contrast checks in ${theme} theme`);
        const failedContrast = contrastReport.filter(r => r.ratio < r.min);
        assert.deepEqual(failedContrast, [], `WCAG contrast failure in ${theme} theme at width ${width}: ${JSON.stringify(failedContrast)}`);
        console.log(`PASS contrast [${theme} ${width}px] min=${Math.min(...contrastReport.map(r => r.ratio)).toFixed(2)}:1 checks=${contrastReport.length}`);
        if (process.env.ARTIFACT_DIR && (width === 1440 || width === 360)) {
          await page.screenshot({ path: require('node:path').join(process.env.ARTIFACT_DIR, `dashboard-1132-${width}-${theme}.png`), fullPage: false });
        }
      }
      await page.emulateMedia({ colorScheme: 'light' });
      await page.evaluate(() => { document.documentElement.removeAttribute('color-theme'); });
      withFailedKpi = false;
    }
    if (width>430) {
      viewer=true;
      await login('/cases/CASE-2?ws=nerv');
      assert.equal(new URL(page.url()).pathname,'/work/cases/CASE-2');
      const before=calls;
      await page.evaluate(()=>window.NervConsole.go('/dashboard'));
      await board.waitFor();
      assert.equal(calls,before);
      assert.equal(await page.locator('.dash-actions article').count(), 0);
      assert.equal(await page.locator('.dash-actions .dash-bottleneck-kpi[data-metric="total"] .dash-bottleneck-kpi-val').innerText(), '1');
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
