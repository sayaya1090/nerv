"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");
const ui = path.resolve(__dirname,"../../clients/web/ui");
const {chromium} = require(require.resolve("playwright",{paths:[path.join(ui,"test")]}));
const readline = require("node:readline");

async function createPage(browser, url, ws) {
  const page = await browser.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  await page.route(url + "/", r => r.fulfill({contentType:"text/html",body:"<main></main>"}));
  await page.goto(url + "/");
  await page.evaluate(ws => {
    Object.assign(window, {
      BASE:"", appPath:()=>"/settings", zone:"secure", workspaceID:ws, token:"mgr", lang:"en",
      ports:[], calls:[], delayed:[], releases:[], retained:[],
      MessageChannel:class extends MessageChannel {
        constructor() {
          super();
          const p=this.port1;
          ports.push(p);
          const close=p.close.bind(p);
          p.close=()=>{p.closed=true;close();};
          const send=p.postMessage.bind(p);
          p.postMessage=(...args)=>{if(p.closed) window.late=true;send(...args);};
        }
      },
      request:async (url,options={})=>{
        calls.push(url.split("?")[0]);
        const res=await fetch(url,{...options,headers:{"X-Nerv-Token":token}});
        if(!res.ok) throw Object.assign(Error(url),{status:res.status});
        const data=await res.json();
        if(window.pause && window.pendingPaths.includes(url.split("?")[0])){
          delayed.push(options.signal);
          await new Promise(resolve=>releases.push(resolve));
        }
        return data;
      }
    });
  },ws);
  for (const f of ["01b-ui-extension-registry.js","01d-workspace-packages.js"])
    await page.addScriptTag({path:path.resolve(ui,"shell-ui/src/main/webapp/js",f)});
  return async ({state,plugins,active})=>{
    const ids = ws==="one" ? active||[] : [];
    const pause = ["both","enabled","approved"].includes(state);
    const observed=await page.evaluate(async ({plugins,ids,pause})=>{
      calls.length=0;
      await workspacePackages.sync();
      const reg=NervExtensionRegistry;
      const result={closed:ports.every(p=>p.closed && p.onmessage===null),
        cancelled:delayed.every(s=>s.aborted),menu:[],routes:[]};
      for(const release of releases.splice(0)) release();
      for(const render of retained.splice(0)) render(document.querySelector("main"));
      await new Promise(requestAnimationFrame);
      result.stale=!!window.late||!!document.querySelector("iframe");
      delayed.length=ports.length=0;
      window.pause=pause;
      window.pendingPaths=ids.map(id=>"/api/packages/"+id+"/read");
      for(const p of plugins){
        const menu=reg.resolveMenus([]).filter(m=>m.path===p.Menu);
        result.menu.push(...menu.map(m=>p.ID));
        if(reg.matchRoute(p.Menu,[])) result.routes.push(p.ID);
        if(ids.includes(p.ID)){
          const render=reg.getPlugin(menu[0].id).route.render;
          retained.push(render);
          render(document.querySelector("main").appendChild(document.createElement("section")));
        }
      }
      result.control=!!reg.matchRoute("/plugins/ext-control",[]);
      return result;
    },{plugins,ids,pause});
    assert.deepEqual(observed,{closed:true,cancelled:true,stale:false,menu:ids,routes:ids,control:true},state+" "+ws+" "+JSON.stringify(observed));
    if(pause) await page.waitForFunction(n=>delayed.length===n,ids.length,{timeout:12000});
    for(const p of plugins){
      const frame='iframe[data-package-id="'+p.ID+'"]';
      const on=ids.includes(p.ID);
      assert.equal(await page.locator(frame).count(),Number(on));
      if(on&&!pause) await page.frameLocator(frame).locator("body").getByText(
        new RegExp(p.Frame)
      ).first().waitFor({timeout:12000});
      const calls=await page.evaluate(id=>window.calls.filter(u=>u.startsWith("/api/packages/"+id+"/")),p.ID);
      assert.equal(calls.filter(u=>u.endsWith("/read")).length,Number(on),JSON.stringify(calls));
      if(!on) assert.deepEqual(calls,[]);
    }
    assert.deepEqual(errors,[]);
  };
}

(async()=>{
  const browser=await chromium.launch();
  try {
    const pages=[];
    for(const ws of ["one","two"]) pages.push(await createPage(browser,process.argv[2],ws));
    for await(const line of readline.createInterface({input:process.stdin})){
      const msg=JSON.parse(line);
      for(const run of pages) await run(msg);
      console.log("PASS "+msg.state);
    }
  }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exit(1);});

