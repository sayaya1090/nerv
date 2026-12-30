'use strict';
// Run after assembleConsole with Playwright and CHROME_PATH available.
const assert = require('node:assert/strict');
const {chromium} = require('playwright');
const {open} = require('./demo-page.cjs');

async function beforeLogin(page) {
  page.on('pageerror', console.error);
  await page.evaluate(() => {
    const fetch = window.fetch.bind(window);
    window.hubReads = [];
    window.fetch = async (input, init) => {
      const url = new URL(input.url || input, location.href);
      if (url.pathname !== '/api/secure/hub') return fetch(input, init);
      window.hubReads.push(url.search);
      if (window.revoked) return new Response('{}', {status:403});
      if (url.searchParams.has('okf_export')) return Response.json({filename:'qa.md',content:'---\ntype: qa\n---\n# QA'});
      const knowledge = [
        {type:'release',uri:'okf/release@v1',title:'R1',status:'current',release_id:'R1',links:[{relation:'qa',uri:'okf/qa@v2',title:'QA'}]},
        {type:'qa',uri:'okf/qa@v2',title:'QA',status:'historical',candidate_sha:'a'.repeat(40)},
        {type:'issue',uri:'okf/problem@v1',title:'<img> problem',status:'current',issues:[{id:'ISS-39',title:'test',pr:'#23',pr_url:'https://github.com/example/test/pull/23'}],fields:{symptom:'endpoint_missing',component:'codex'}}
      ];
      const artifacts = knowledge.map(({title,uri}) => ({
        title, artifact_uri:uri.split('@')[0],version:Number(uri.at(-1)),origin_zone:'secure',content:'# Example'
      }));
      return Response.json({zone:'secure',artifacts,knowledge});
    };
  });
}

(async () => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_PATH});
  try {
    for (const width of [1440,390]) {
      const page = await open(browser,width,{beforeLogin});
      await page.evaluate(() => window.NervConsole.go('/hub'));
      const panel = page.locator('.hub-knowledge');
      await panel.locator(':scope > summary').click();
      await panel.getByText('R1',{exact:true}).first().click();
      await panel.getByRole('button',{name:/QA ·/}).click();
      await panel.getByText('이전 기록',{exact:true}).waitFor();
      assert.equal(await panel.evaluate(el => el.scrollWidth <= el.clientWidth),true);
      const [download] = await Promise.all([page.waitForEvent('download'),panel.getByText('OKF 내보내기').click()]);
      assert.equal(download.suggestedFilename(),'qa.md');
      await panel.getByText('검색 결과로 돌아가기').click();
      await panel.locator('select').selectOption('issue');
      await panel.getByLabel('컴포넌트').fill('codex');
      await panel.getByLabel('증상').fill('endpoint_missing');
      await panel.getByRole('button',{name:'검색',exact:true}).click();
      assert.equal(await panel.getByRole('link',{name:'#23'}).getAttribute('href'),'https://github.com/example/test/pull/23');
      assert.equal(await panel.locator('img').count(),0);
      assert.equal(await page.evaluate(() => window.hubReads.some(x=>x.includes('endpoint_missing'))),false);
      await page.evaluate(() => {window.revoked = true;});
      await panel.getByText('OKF 내보내기').click();
      await panel.getByText(/권한을 확인/).waitFor();
      assert.equal(await panel.locator('.hub-knowledge-row').count(),0);
      await page.evaluate(() => {window.revoked = false;});
      await panel.getByRole('button',{name:'검색',exact:true}).click();
      await panel.getByRole('link',{name:/ISS-39/}).click();
      await page.locator('.issue-triage-row:visible').filter({hasText:'ISS-39'}).waitFor();
      assert.equal(await page.locator('#issue-triage-search').evaluate(el=>el.value),'ISS-39');
      await page.close();
      console.log('PASS Hub OKF',width);
    }
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e);process.exitCode=1; });
