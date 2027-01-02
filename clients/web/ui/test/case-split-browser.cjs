'use strict';
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function verify(browser, width) {
  const page = await open(browser, width);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  try {
    const id = await page.evaluate(() => {
      const id = document.querySelector('[data-panel-key^="card/"]').dataset.panelKey.slice(5);
      const split = {source_ref:'github:a/nerv#1433',connector:'gh',version:'v1', reason:'독립 PR', original:['설정 조회','기능 이관'], parts:[
        {case_id:id, goal:'원본', seat:'core', criteria:['설정 조회'], reuse:'유지'},
        {case_id:'CASE-NERV-1486', goal:'후속', seat:'core', criteria:['기능 이관'], depends_on:[id], reuse:'재검증', create:true}
      ]};
      const real = window.fetch.bind(window);
      window.resolveAttempts = 0;
      window.splitPosts = [];
      window.fetch = async (url, init) => {
        const path = new URL(url, location.href).pathname;
        if (path === '/api/decisions/resolve') {
          window.resolveAttempts++;
          const post = JSON.parse(init.body);
          if (post.option === 'reject_split') {
            window.rejected = post;
            return Response.json({resolved:true});
          }
          if (post.proposal_override && post.proposal_override.split.parts[1].criteria.includes('설정 조회')) {
            return Response.json({error:'duplicate or unknown criterion: 설정 조회'},{status:400});
          }
          if (post.proposal_override && !window.splitConflict) {
            window.splitConflict = true;
            return Response.json({error:'inbox queue shifted'},{status:409});
          }
          window.splitPosts.push(post);
          if (post.proposal_override) {
            Object.assign(split,post.proposal_override.split,{
              approved_version:'v2',decision_id:post.decision_id,approver:'manager',approved_at:'2027-01-02T01:00:00Z',
              remaining:['기능 이관'],recheck:['대상 변경'],sync_pending:'이슈 연결 대기'
            });
            return Response.json({resolved:true,sync_pending:true},{status:202});
          }
          split.sync_pending = '';
          return Response.json({resolved:true});
        }
        const response = await real(url,init);
        if (path === '/api/inbox') {
          const data = await response.json();
          data.snapshot_token = split.approved_version || (window.splitConflict ? 'updated' : 'v1');
          data.items = [{case_id:id,decision_id:'dec_split_test',kind:'case_split',zone:'secure',
            headline:window.rejected ? '분할 검토 갱신' : '분할 검토',risk_tier:'medium',approve_options:['approve_split'],
            options:[{option_id:'approve_split',label:'분할 승인'},{option_id:'reject_split',label:'반려'}],split}];
          if (!window.rejected) {
            const other = structuredClone(data.items[0]);
            other.case_id = other.split.parts[0].case_id = 'CASE-OTHER';
            other.split.parts[1].depends_on = [other.case_id];
            data.items.push({...other,decision_id:'dec_split_reject',headline:'분할 반려 검사'});
          }
          if (split.approved_version) {
            Object.assign(data.items[0],{resolved:true,selected_option:'approve_split',
              options:[{option_id:'approve_split',label:'승인된 분할 연결 재시도'}]});
          }
          if (window.splitPosts.length === 2) data.items = [];
          return Response.json(data);
        }
        if (path === '/api/cases/' + encodeURIComponent(id)) {
          const data = await response.json();
          split.parts[1].pr_urls = ['https://github.com/a/nerv/pull/42'];
          data.cases[0].split = split;
          return Response.json(data);
        }
        return response;
      };
      NervConsole.go('/inbox');
      return id;
    });
    const card = page.locator('[data-decision-id="dec_split_test"]:visible').first();
    await card.getByText('gh · github:a/nerv#1433',{exact:true}).waitFor();
    await card.locator('[data-split-field="issue_url"]').fill('https://github.com/a/nerv/issues/1486');
    await card.locator('[data-split-field="reuse"]').last().fill('독립 QA');
    const toggle = page.locator('#inbox-drawer-toggle');
    const drawer = page.locator('#inbox-drawer [data-decision-id="dec_split_test"]');
    const drawerReuse = drawer.locator('[data-split-field="reuse"]').last();
    await toggle.click();
    await drawerReuse.waitFor();
    assert.equal(await drawerReuse.inputValue(),'재검증');
    await drawerReuse.click();
    await drawerReuse.fill('서랍 초안');
    await drawer.getByText('분할 승인',{exact:true}).first().click();
    await page.locator('#confirm #cancel').click();
    await page.locator('#confirm #apply').waitFor({state:'hidden'});
    assert.equal(await page.evaluate(() => window.resolveAttempts),0);
    assert.equal(await drawerReuse.inputValue(),'서랍 초안');
    await page.locator('#inbox-drawer-close').click();
    await drawer.waitFor({state:'hidden'});
    const reject = page.locator('[data-decision-id="dec_split_reject"]:visible').first();
    await reject.locator('[data-split-field="reason"]').fill('미승인 변경');
    await reject.getByText('반려',{exact:true}).first().click();
    await page.locator('#confirm #apply').click();
    await reject.waitFor({state:'hidden'});
    const rejected = await page.evaluate(() => window.rejected);
    assert.equal(rejected.case_id,'CASE-OTHER');
    assert.equal(rejected.decision_id,'dec_split_reject');
    assert.equal(rejected.proposal_override,undefined);
    await card.getByText('분할 검토 갱신',{exact:true}).first().waitFor();
    assert.equal(await card.locator('[data-split-field="reuse"]').last().inputValue(),'독립 QA');
    assert.equal(await card.locator('[data-split-field="reason"]').inputValue(),'독립 PR');
    await toggle.click();
    await drawer.getByText('분할 검토 갱신',{exact:true}).first().waitFor();
    assert.equal(await drawerReuse.inputValue(),'서랍 초안');
    await page.locator('#inbox-drawer-close').click();
    await drawer.waitFor({state:'hidden'});
    const criteria = card.locator('[data-split-field="criteria"]').last();
    await criteria.click();
    await criteria.fill('설정 조회');
    assert.equal(await criteria.inputValue(),'설정 조회');
    assert.ok((await criteria.boundingBox()).height >= 44);
    await card.getByText('분할 승인',{exact:true}).first().click();
    await page.locator('#confirm #apply').waitFor();
    assert.equal(await page.evaluate(() => window.splitPosts.length),0);
    assert.ok((await page.locator('#confirm-body').innerText()).includes('github:a/nerv#1433'));
    await page.locator('#confirm #apply').click();
    const alert = page.locator('#notice[role="alert"]');
    await alert.filter({hasText:'duplicate or unknown criterion'}).waitFor();
    assert.equal(await criteria.inputValue(),'설정 조회');
    await criteria.click();
    await criteria.fill('기능 이관');
    assert.equal(await criteria.inputValue(),'기능 이관');
    await card.getByText('분할 승인',{exact:true}).first().click();
    await page.locator('#confirm #apply').click();
    await alert.filter({hasText:'inbox queue shifted'}).waitFor();
    assert.equal(await criteria.inputValue(),'기능 이관');
    assert.equal(await card.locator('[data-split-field="reuse"]').last().inputValue(),'독립 QA');
    await card.getByText('분할 승인',{exact:true}).first().click();
    await page.locator('#confirm #apply').click();
    const retry = card.getByText('승인된 분할 연결 재시도',{exact:true}).first();
    await retry.waitFor();
    assert.equal(await card.locator('[data-split-field]').count(),0);
    assert.ok((await card.innerText()).includes('이슈 연결 대기'));
    const post = await page.evaluate(() => window.splitPosts[0]);
    assert.equal(post.snapshot_token,'updated');
    assert.deepEqual(post.proposal_override.split.original,['설정 조회','기능 이관']);
    assert.deepEqual(post.proposal_override.split.parts[1].depends_on,[id]);
    assert.equal(post.option,'approve_split');
    assert.equal(post.proposal_override.split.parts[1].reuse,'독립 QA');
    assert.equal(post.proposal_override.split.version,'v1');
    await retry.click();
    await page.locator('#confirm #apply').click();
    await page.waitForFunction(() => window.splitPosts.length === 2);
    const again = await page.evaluate(() => window.splitPosts[1]);
    assert.equal(again.decision_id,post.decision_id);
    assert.equal(again.option,'approve_split');
    assert.equal(again.snapshot_token,'v2');
    assert.equal(again.proposal_override,undefined);
    await card.waitFor({state:'hidden'});
    await page.evaluate(id => NervConsole.go('/work/cases/' + encodeURIComponent(id)),id);
    const detail = page.locator('[data-case-split="v1"]:visible').first();
    await page.getByText('개요',{exact:true}).first().click();
    await detail.locator('a[href$="/pull/42"]').waitFor();
    await detail.locator('a[href$="/issues/1486"]').waitFor();
    assert.ok(!(await detail.innerText()).includes('이슈 연결 대기'));
    for (const text of ['독립 QA','manager','기능 이관','대상 변경','v2']) assert.ok((await detail.innerText()).includes(text));
    assert.deepEqual(errors,[]);
    console.log('PASS case split drawer isolation, cancel, reject, edit, confirm, 400/409, retry & detail',width);
  } finally { await page.close(); }
}
(async () => {
  const browser = await chromium.launch();
  try { for (const width of [1440,390]) await verify(browser,width); }
  finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
