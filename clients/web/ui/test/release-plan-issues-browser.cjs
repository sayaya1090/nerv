'use strict';

// Run with Playwright after assembleConsole. Only the APIs are mocked.
const {chromium} = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.resolve(__dirname, '../build/console');
const origin = 'http://127.0.0.1:4341';

async function check(browser, edit, switchTargets = false) {
  const context = await browser.newContext({locale: 'ko-KR', viewport: {width: edit ? 390 : 1440, height: 900}});
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  const checks = [], writes = [];
  const issue = {issue_id: 'ISS-1340', status: 'open'};
  const release = {release_id: 'REL-1341', version: 'v0.10.109', title: 'Example', state: 'planned',
    project_id: 'build', target_ids: ['build'], included_cases: ['CASE-1340'], included_issues: ['ISS-1340']};
  const unavailable = {code: 'release_issue_unavailable', error: 'Unavailable'};
  const unlinked = {code: 'release_issue_unlinked', issue_ids: ['ISS-1340'], error: 'Unlinked'};
  let mode = 'unlinked';
  await page.routeWebSocket('**/api/stream?*', () => {});
  await page.route('**/*', route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) return route.abort();
    const send = (json, status=200) => route.fulfill({status, json});
    switch (url.pathname) {
      case '/auth/options': return send({});
      case '/api/stream/ticket': return send({ticket:'test'});
      case '/api/menus': return send({zone:'secure', role:'admin', manager:true, can_operate:true,
        workspace:{workspace_id:'alpha',name:'Alpha',role:'admin'}, workspaces:[{workspace_id:'alpha',name:'Alpha'}],
        menus:[{id:'releases', title:'Releases', path:'/releases'}]});
      case '/api/releases/validate-issues':
        checks.push(req.postDataJSON());
        if (mode === 'workspace' || mode === 'zone' || mode === 'missing') return send(unavailable,400);
        if (mode === 'offline') return route.abort('failed');
        if (mode === 'unlinked') return send(unlinked,400);
        return send({valid:true});
      case '/api/releases/REL-1341':
      case '/api/releases':
        if (req.method() !== 'GET') {
          writes.push({method:req.method(), body:req.postDataJSON()});
          return mode === 'race' ? send(unlinked,400) : send({release});
        }
        return send({zone:'secure', can_plan_workspace_release:true, can_operate_workspace_release:true,
          can_manage_workspace_targets:true, next_release_id:'REL-1341', next_version:release.version,
          today:'2026-12-30', releases:edit ? [{release}] : [], issues:[issue,
            {issue_id:'ISS-OK',status:'in_case',active_case_id:'CASE-OK'}],
          release_suggestions:{
            test:{next_release_id:'REL-1341',next_version:'v0.10.110'},
            other:{next_release_id:'REL-other',next_version:'v0.30.10'}
          },
          projects:[{project_id:'build',name:'Build',repo_id:'test',environment:'staging',enabled:true},
            {project_id:'second',name:'Second',repo_id:'other',environment:'staging',enabled:true}],
          cases:[{case_id:'CASE-1340',title:'Approval pending',status:'triage',repo_id:'test'},{case_id:'CASE-OK',state:'done',goal:'Other',repo_id:'test'}]});
    }
    if (url.pathname.startsWith('/api/')) return send({zone:'secure', seats:[], cases:[], items:[]});
    const file = path.join(root, url.pathname);
    return route.fulfill({path:fs.existsSync(file) && fs.statSync(file).isFile() ? file : path.join(root,'index.html')});
  });
  await page.goto(origin + (edit ? '/releases/REL-1341/edit' : '/releases/new'));
  if (await page.locator('#token input').isVisible()) {
    await page.locator('#token input').fill('test-1341');
    await page.locator('#token input').press('Enter');
  }
  const input = page.locator('#new-rel-issues');
  const alert = page.locator('#new-rel-issue-error');
  const submit = page.locator('#submit-new-release');
  await input.waitFor({state:'attached'});
  const read = field => page.locator('#new-rel-'+field).evaluate(el=>el.value);
  assert.equal(await read('version'),edit ? release.version : 'v0.10.110');
  if (switchTargets) {
    const switchRepo = async repo => {
      await page.locator('button[data-node-id="p-wh:'+repo+'"]').click();
      await page.locator('div[data-node-id="p-wh:'+repo+'"]').waitFor();
    };
    await switchRepo('other');
    assert.equal(await read('version'),'v0.30.10');
    assert.equal(await read('id'),'REL-other');
    assert.equal(await read('branch'),'release/v0.30.10');
    await page.locator('#new-rel-version').evaluate(el=>{
      el.value='v1.0.0';
      el.dispatchEvent(new Event('input',{bubbles:true}));
    });
    await switchRepo('test');
    assert.equal(await read('version'),'v1.0.0');
    assert.equal(await read('id'),'REL-1341');
    assert.deepEqual(errors,[]);
    assert.equal(writes.length,0);
    await context.close();
    console.log('PASS repository switch, automatic ID/branch and manual version');
    return;
  }
  assert.equal(await input.evaluate(el=>el.value),edit ? issue.issue_id : '');
  const chip = page.locator('.rel-case-chip[data-case-id="CASE-OK"]');
  if (!edit) {
    await chip.click();
    assert.equal(await input.evaluate(el=>el.value),'ISS-OK');
    mode = 'offline';
    await page.evaluate(()=>{
      for (const [id,value] of Object.entries({title:'Suggested issues',rollback:'v1'})) {
        const el = document.getElementById('new-rel-'+id);
        el.value=value;
        el.dispatchEvent(new Event('input',{bubbles:true}));
      }
    });
    await submit.click();
    await alert.waitFor({state:'visible'});
    assert.equal(checks.shift().issues_csv,'ISS-OK');
    assert.equal(writes.length,0);
    await chip.click();
    assert.equal(await input.evaluate(el=>el.value),'');
    assert.equal(await page.locator('#new-rel-cases').evaluate(el=>el.value),'');
  }
  const csv = 'ISS-OK, ISS-1340';
  if (!edit) {
    await input.evaluate(el=>{el.closest('details').open=true;});
    await page.evaluate(value=>window.__nervGuideRx.dispatch([{type:'fill',selector:'#new-rel-issues',value}]),csv);
    await page.waitForFunction(value=>document.getElementById('new-rel-issues').value===value,csv);
    assert.equal(checks.length,0);
    assert.equal(writes.length,0);
  }
  await page.evaluate(({value,edit})=>{
    for (const [field,v] of Object.entries({title:'Preserve my fields',rollback:'v1',...(edit?{issues:value}:{}),cases:'CASE-1340'})) {
      const el=document.getElementById('new-rel-'+field);
      el.value=v;
      el.dispatchEvent(new Event('input',{bubbles:true}));
    }
  },{value:csv,edit});
  let generic;
  for (mode of ['unlinked','workspace','zone','missing','offline','race']) {
    await submit.click();
    await alert.waitFor({state:'visible'});
    const text = await alert.innerText();
    if (mode === 'unlinked' || mode === 'race') {
      assert.match(text,/ISS-1340/);
      assert.match(text,/제안|proposal/);
      assert.doesNotMatch(text,/ISS-OK/);
    } else {
      assert.doesNotMatch(text,/ISS-|proposal|제안/);
      generic ??= text;
      assert.equal(text,generic);
    }
    assert.equal(await input.evaluate(el=>el.value),csv);
    assert.equal(await page.locator('#new-rel-title').evaluate(el=>el.value),'Preserve my fields');
    assert.equal(writes.length,mode === 'race' ? 1 : 0);
  }
  await chip.click();
  assert.match(await page.locator('#new-rel-cases').evaluate(el=>el.value),/CASE-OK/);
  assert.equal(await input.evaluate(el=>el.value),csv);
  await page.locator('.rel-picker-actions').locator('button, md-outlined-button, md-text-button').first().click();
  assert.match(await page.locator('#new-rel-cases').evaluate(el=>el.value),/CASE-OK/);
  assert.equal(await input.evaluate(el=>el.value),csv);
  mode = 'linked';
  await submit.click();
  await page.waitForURL(url => !/new|edit/.test(url.pathname));
  assert.equal(checks.length,7);
  for (const check of checks) {
    assert.equal(check.issues_csv,csv);
    assert.equal(check.zone,'secure');
    if (edit) assert.equal(check.project_id,'build');
  }
  assert.equal(writes.length,2);
  assert.equal(writes[1].method,edit?'PATCH':'POST');
  assert.equal(writes[1].body.issues_csv,csv);
  assert.deepEqual(errors,[]);
  await context.close();
  console.log('PASS',edit?'edit mobile':'create desktop');
}

(async()=>{
  const browser = await chromium.launch({executablePath:process.env.CHROME_BIN});
  try {
    await check(browser,false,true);
    await check(browser,false);
    await check(browser,true);
  } finally { await browser.close(); }
})().catch(e=>{console.error(e);process.exitCode=1;});
