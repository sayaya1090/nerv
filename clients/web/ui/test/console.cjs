// Run from the repository root after make console-build. Requires Playwright Chromium.
const {chromium} = require('playwright');
const {spawn, execFileSync} = require('node:child_process');
const {mkdtempSync, mkdirSync, appendFileSync, writeFileSync, readFileSync, rmSync, existsSync} = require('node:fs');
const {tmpdir} = require('node:os');
const {join,resolve} = require('node:path');
const {once} = require('node:events');
const repo=resolve(__dirname,'../../../..');
const assert = require('node:assert/strict');

async function run() {
  const state=mkdtempSync(join(tmpdir(),'nerv-ui-test-'));
  const env={...process.env,NERV_DATA_DIR:state};
  const web=join(state,'nerv-web'), cli=join(state,'nerv');
  let server,browser;
  try {
    for(const [out,src] of [[web,'./cmd/nerv-web'],[cli,'./cmd/nerv']])
      execFileSync('go',['build','-o',out,src],{cwd:repo});
    execFileSync(cli,['case','new','-id','CASE-UI','-goal','콘솔 회귀 검증'],{env});
    const hash=text=>require('node:crypto').createHash('sha256').update(text).digest('hex');
    const ledgerDir=join(state,'ledger','secure');
    mkdirSync(ledgerDir,{recursive:true});
    appendFileSync(join(ledgerDir,'global.jsonl'),JSON.stringify({
      schema_version:1,seq:1,stream:'global',type:'artifact.published',zone:'secure',
      data:{artifact_uri:'test/sample',version:1,sha256:hash('원본'),origin_zone:'secure',title:'Sample'}
    })+'\n');
    execFileSync(cli,['declass','-case','CASE-UI','-id','dec_ui','-src','test/sample@v1','-summary','공개 요약'],{env});
    const port=process.env.NERV_UI_TEST_PORT || '18493', url='http://127.0.0.1:'+port;
    server=spawn(web,['-addr','127.0.0.1:'+port,'-static',join(repo,'clients/web/ui/build/console')],{env,stdio:['ignore','pipe','inherit']});
    await Promise.race([once(server.stdout,'data'),once(server,'exit').then(()=>{throw Error('server exited');})]);
    const tokens=JSON.parse(readFileSync(join(state,'web-session.token')));
    if(existsSync(join(state,'web-open.token'))) Object.assign(tokens,JSON.parse(readFileSync(join(state,'web-open.token'))));
    browser=await chromium.launch();
    const errors=[];
    async function login(value,path='/') {
      const page=await browser.newPage();
      page.on('pageerror',err=>errors.push(err.message));
      await page.exposeFunction('recordViolation',directive=>errors.push('CSP '+directive));
      await page.addInitScript(()=>document.addEventListener('securitypolicyviolation',e=>window.recordViolation(e.effectiveDirective)));
      await page.goto(url+path);
      await page.locator('#token').fill(value);
      await page.locator('#connect').click();
      await page.locator('#workspace').waitFor();
      return page;
    }
    const manager=await login(tokens.secure_token);
    const observer=await login(tokens.secure_token);
    await observer.getByText('반출 거절',{exact:true}).waitFor();
    await manager.locator('pre').getByText('공개 요약',{exact:true}).waitFor();
    await manager.getByText('(권장) 공개본 허브 게시 승인',{exact:true}).click();
    // A file in place of the destination directory interrupts the first Hub write.
    const openRoot=join(state,'hub','open');
    mkdirSync(openRoot,{recursive:true});
    const obstruction=join(openRoot,'test');
    writeFileSync(obstruction,'');
    const failed=manager.waitForResponse(r=>r.url().endsWith('/api/decisions/resolve'));
    await manager.locator('#apply').click();
    assert.equal((await failed).status(),400);
    rmSync(obstruction);
    await manager.locator('#refresh').click();
    await manager.getByText('승인된 공개본 게시 재시도',{exact:true}).click();
    await manager.locator('#apply').click();
    await observer.getByText('대기 중인 결정이 없습니다.').waitFor();
    await manager.locator('nav [href="/cases"]').click();
    await manager.getByText('상세 보기',{exact:true}).click();
    await manager.getByText('증거 확보',{exact:true}).waitFor();
    assert.match(manager.url(),/\/cases\/CASE-UI$/);
    for (const route of ['hub','seats','releases','agents']) {
      await manager.locator('nav [href="/'+route+'"]').click();
      await manager.locator('#nerv-view .empty, #nerv-view article').first().waitFor();
    }
    let releaseMenu, markPending;
    const hold=new Promise(resolve=>releaseMenu=resolve), pending=new Promise(resolve=>markPending=resolve);
    await manager.route('**/api/menus?zone=open',async route=>{markPending();await hold;await route.continue();});
    await manager.locator('#zone').selectOption('open');
    await pending;
    assert(await manager.locator('#refresh').evaluate(button=>button.disabled));
    await manager.evaluate(()=>{document.querySelector('#refresh').click();window.dispatchEvent(new PopStateEvent('popstate'));});
    assert.equal(await manager.locator('#nerv-view').innerText(),'');
    assert.equal(await manager.locator('nav a').count(),0);
    releaseMenu();
    await manager.locator('nav [href="/hub"]').click();
    await manager.getByText(hash('공개 요약'),{exact:true}).waitFor();
    assert.equal(readFileSync(join(state,'hub/open/test/sample.public/v1/deliverable.md'),'utf8'),'공개 요약');
    await manager.locator('nav [href="/inbox"]').waitFor({state:'detached'});
    const viewer=await login(tokens.open_token,'/cases/CASE-UI');
    await viewer.getByText('이 구역에서 해당 항목을 찾을 수 없습니다.').waitFor();
    assert.equal(await viewer.locator('#zone').isDisabled(),true);
    assert.equal(await viewer.locator('nav [href="/inbox"]').count(),0);
    await viewer.setViewportSize({width:375,height:760});
    assert(await viewer.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await viewer.locator('#logout').click();
    await viewer.locator('#login').waitFor();
    assert.deepEqual(errors,[]);
    console.log('PASS · decision, cross-tab refresh, six menus, deep link, zone isolation, mobile, logout');
  } finally {
    if (browser) await browser.close();
    if (server && server.exitCode===null && !server.signalCode) {const stopped=once(server,'exit');server.kill();await stopped;}
    for(const name of ['web-session.token','web-open.token']) {
      const link=join(state,name);
      if(existsSync(link)) rmSync(require('node:fs').realpathSync(link),{force:true});
    }
    rmSync(state,{recursive:true,force:true});
  }
}
run().catch(err=>{console.error(err);process.exitCode=1;});
