// Run from the repository root after make console-build. Requires Playwright Chromium.
const {chromium} = require('playwright');
const {spawn, execFileSync} = require('node:child_process');
const {mkdtempSync, readFileSync, rmSync, existsSync} = require('node:fs');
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
    execFileSync(cli,['declass','-case','CASE-UI','-id','dec_ui','-src','test/sample@v1','-summary','공개 요약'],{env});
    const port=process.env.NERV_UI_TEST_PORT || '18493', url='http://127.0.0.1:'+port;
    server=spawn(web,['-addr','127.0.0.1:'+port,'-static',join(repo,'clients/web/ui/build/console')],{env,stdio:['ignore','pipe','inherit']});
    await Promise.race([once(server.stdout,'data'),once(server,'exit').then(()=>{throw Error('server exited');})]);
    const tokens=JSON.parse(readFileSync(join(state,'web-session.token')));
    browser=await chromium.launch();
    const errors=[];
    async function login(value,path='/') {
      const page=await browser.newPage();
      page.on('pageerror',err=>errors.push(err.message));
      await page.goto(url+path);
      await page.locator('#token').fill(value);
      await page.locator('#connect').click();
      await page.locator('#workspace').waitFor();
      return page;
    }
    const manager=await login(tokens.secure_token);
    const observer=await login(tokens.secure_token);
    await observer.getByText('반출 거절',{exact:true}).waitFor();
    await manager.getByText('반출 거절',{exact:true}).click();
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
    await manager.locator('#zone').selectOption('open');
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
    const link=join(state,'web-session.token');
    if(existsSync(link)) rmSync(require('node:fs').realpathSync(link),{force:true});
    rmSync(state,{recursive:true,force:true});
  }
}
run().catch(err=>{console.error(err);process.exitCode=1;});
