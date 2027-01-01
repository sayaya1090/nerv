"use strict";
// The real built shell with the demo transport. Record fetch calls even when
// the demo intercepts them before they reach Chromium's network stack.
const assert = require("node:assert/strict");
const { chromium } = require("playwright");
const path = require("node:path");
const fs = require("node:fs");
const http = require("node:http");
const plugins = require("../../../../examples/ext-org-coupling/plugin-residue.json");
const root = path.resolve(__dirname,"../build/demo");
const mime = {".js":"application/javascript",".wasm":"application/wasm",".css":"text/css",
  ".json":"application/json",".svg":"image/svg+xml",".html":"text/html",".woff2":"font/woff2"};
const server = http.createServer((req,res)=>{
  const file=path.resolve(root,"."+new URL(req.url,"http://localhost").pathname.replace(/^\/nerv-demo/,""));
  if (!file.startsWith(root+path.sep)) return res.writeHead(404).end();
  const src=fs.existsSync(file)&&fs.statSync(file).isFile()?file:path.join(root,"index.html");
  res.setHeader("Content-Type",mime[path.extname(src)]||"application/octet-stream");
  fs.createReadStream(src).pipe(res);
});

async function check(browser,lang,width){
  const page=await browser.newPage({viewport:{width,height:840},locale:lang});
  page.setDefaultTimeout(15000);
  const errors=[], network=[];
  page.on("pageerror",e=>errors.push(e.message));
  page.on("request",r=>network.push(new URL(r.url()).pathname));
  await page.route("**/demo-mock.js*",r=>r.fulfill({contentType:"application/javascript",
    body:fs.readFileSync(path.join(root,"demo-mock.js"),"utf8")+`
;(()=>{
 const orig=window.fetch;
 window.residueLog=[];
 window.fetch=function(input,...args){
   window.residueLog.push(new URL(input.url||input,location.href).pathname);
   return orig.call(this,input,...args);
 };
})();`}));
  await page.goto("http://127.0.0.1:"+server.address().port+"/nerv-demo/companions?ws=orders-service",{waitUntil:"domcontentloaded"});
  await page.getByText(/관리자로 체험|Try as Manager|Try as Admin/i).first().click();
  await page.locator("[data-seat-card]").first().waitFor();
  await page.evaluate(l=>window.NervConsole.setLang(l),lang);
  const selector=plugins.flatMap(p=>[p.DOM, '[data-menu="'+p.ID+'"]',
    '[data-plugin-id="'+p.ID+'"]','iframe[data-package-id="'+p.ID+'"]',
    'a[href$="'+p.Menu+'"]']).join(",");
  const scan=()=>page.locator(selector).count();
  const baseline=await scan();
  await page.evaluate(()=>document.body.insertAdjacentHTML("beforeend",'<button hidden style="display:none" id="diagnose-org-opt-btn" data-probe></button>'));
  assert.equal(await scan(),baseline+1);
  await page.locator("[data-probe]").evaluate(el=>el.remove());
  console.log("PASS hidden-button "+lang);
  for(const [route,ready] of [["/work",".work-view"],["/cost",".cost-section"],["/companions","#diagnose-role-gaps-btn"]]){
    await page.evaluate(p=>window.NervConsole.go(p),route);
    await page.locator(ready).first().waitFor({state:"attached"});
    const count=await scan();
    console.log(lang,route,"residual DOM",count);
    if(count) errors.push(route+" DOM="+count);
  }
  const fetches=await page.evaluate(()=>window.residueLog);
  assert.ok(fetches.some(p=>p.includes("/api/")),"missing fetch observations");
  const forbidden=[...network,...fetches].filter(url=>plugins.some(p=>
    p.Routes.some(route=>url.includes(route)) || url.includes("/api/packages/"+p.ID+"/")));
  console.log(lang,"forbidden requests",JSON.stringify(forbidden));
  await page.close();
  assert.deepEqual([...errors,...forbidden],[]);
  console.log("PASS shell "+lang);
}
(async()=>{
  await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
  const browser=await chromium.launch();
  try{
    for(const [lang,width] of [["ko",1440],["en",390]]){
      try{await check(browser,lang,width);}catch(e){console.error(e);process.exitCode=1;}
    }
  }finally{await browser.close();server.close();}
})().catch(e=>{console.error(e);process.exit(1);});

