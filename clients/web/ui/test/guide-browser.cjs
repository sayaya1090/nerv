// Run against the static demo. Only the provider and WebSocket are simulated.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const actions = require("../../../../docs/guide-actions.json");
const url = process.argv[2];
async function open(browser, id, mobile=false, viewer=false, release=null) {
  const page = await browser.newPage({locale:"ko-KR", viewport:mobile ? {width:390,height:844}:{width:1440,height:960}});
  page.setDefaultTimeout(10000);
  page.on("pageerror", e=>console.error(e.message));
  await page.goto(url);
  await page.evaluate(({id,viewer,release})=>{
    const Socket = window.WebSocket;
    window.acks=[];
    window.writes=[];
    window.WebSocket = function(...args) {
      const socket = new Socket(...args);
      window.demoSocket=socket;
      const send=socket.send.bind(socket);
      socket.send = data=>{
        const ack=JSON.parse(data);
        if (ack.op==="guide_result") window.acks.push(ack);
        return send(data);
      };
      return socket;
    };
    const fetchDemo=window.fetch;
    window.fetch=async (input,init={})=>{
      const path=new URL(input,location.href).pathname;
      if (path.endsWith("/ask")) {
        const req=JSON.parse(init.body);
        window.ask=req.context;
        window.frame={type:"dock.ui_guide",zone:req.context.zone,workspace_id:req.context.workspace_id,
          seat_id:decodeURIComponent(path.split("/").at(-2)),request_id:req.request_id,session_id:req.session_id};
        return new Promise(()=>{});
      }
      if (init.method==="POST" && !path.endsWith("/ticket")) window.writes.push(path);
      if (!viewer && path.endsWith("/api/package-management") && (init.method || "GET")==="GET") {
        const workspace_id=new URL(input,location.href).searchParams.get("workspace_id") || "";
        return Response.json({contract_version:1,zone:"secure",workspace_id,revision:"guide-test",
          packages:[{id:"document-approval",version:"1.0.0",actions:[]}]});
      }
      // The demo filters detail requests by ID before the fixture can rename the release.
      const seedId="REL-2026.12.01";
      const detailId=release?.release_id || seedId;
      const read=!viewer && (init.method || "GET")==="GET";
      const detail=read && path.endsWith("/api/releases/"+encodeURIComponent(detailId));
      const seatDetail=read && path.endsWith("/api/seats/"+encodeURIComponent(id));
      if (seatDetail || (detail && detailId!==seedId)) {
        const url=new URL(input,location.href);
        url.pathname=path.slice(0,path.lastIndexOf("/")+1)+(seatDetail ? "orders-api" : seedId);
        input=url.href;
      }
      const res=await fetchDemo(input,init);
      if (!viewer && (detail || path.endsWith("/api/releases"))) {
        const body=await res.json();
        const row=body.releases.find(r=>r.release.release_id===seedId);
        row.release.target_ids=["orders-staging","orders-api"];
        if (release) {
          Object.assign(row.release, release);
          row.back_merge = release.back_merge_milestone;
        } else row.back_merge={status:"pending"};
        row.stage_readiness={"orders-staging":{ready:true},"orders-api":{ready:false}};
        // Independent production target awaiting an approval request.
        body.projects.find(project=>project.project_id==="orders-api").upstream_targets=[];
        row.deploy_approval_requested=false;
        row.deploy_approval_approved=false;
        return Response.json(body);
      }
      if (read && (seatDetail || path.endsWith("/api/seats"))) {
        const body=await res.json();
        const seed=body.seats.find(s=>s.seat_id==="orders-api");
        if (!seed) return Response.json(body);
        const seat={...seed,seat_id:id,display_name:"조직 분석"};
        if (seatDetail) body.seats=[seat];
        else body.seats.push(seat);
        return Response.json(body);
      }
      return res;
    };
  },{id,viewer,release});
  await page.getByText(viewer ? "열람자로 체험" : "관리자로 체험",{exact:true}).click();
  await page.locator(".dash-actions").waitFor();
  await page.waitForFunction(()=>window.demoSocket?.readyState===1);
  return page;
}
async function ask(page){
  await page.evaluate(()=>{
    const input=document.querySelector("#dock-input");
    input.value="화면 안내";
    input.dispatchEvent(new Event("input",{bubbles:true}));
    input.form.requestSubmit();
  });
  await page.waitForFunction(()=>window.frame);
}
async function guide(page,cmd) {
  const seq=await page.evaluate(cmd=>{
    const guide_seq=window.acks.length+1;
    window.demoSocket._deliver({...window.frame,guide_seq,commands:[{...cmd,command_id:cmd.command_id || "cmd"+guide_seq}]});
    return guide_seq;
  },cmd);
  await page.waitForFunction(seq=>window.acks.length===seq,seq);
  return page.evaluate(()=>window.acks.at(-1));
}
async function run(){
  const browser=await chromium.launch();
  try{
    const manager=await open(browser,"UI/UX");
    await ask(manager);
    const navigate=path=>guide(manager,{type:"navigate",path});
    const highlight=(action_id,params={})=>{
      const {selector,key,path}=actions[action_id];
      return guide(manager,{type:"highlight",selector,action_id,label_key:key,path:path.replace("{id}",params.target_id),...params});
    };
    for(const locale of ["ko","en"]){
      if(locale==="en"){
        await manager.evaluate(()=>{const l=document.querySelector(".lang-select");l.value="en";l.dispatchEvent(new Event("change"));});
        await manager.waitForFunction(()=>document.documentElement.lang==="en");
      }
      const packages=await highlight("settings.packages");
      assert.equal(packages.status,"success",JSON.stringify(packages));
      const heading=manager.locator(actions["settings.packages"].selector);
      assert.ok((await heading.innerText()).startsWith(actions["settings.packages"][locale]+" · "));
      const ack=await highlight("release.deploy",{target_id:"REL-2026.12.01",stage_id:"orders-staging"});
      assert.equal(ack.status,"success",JSON.stringify(ack));
      assert.equal(ack.locale,locale);
      const deploy=manager.locator('[data-guide-release="REL-2026.12.01"] [data-guide-stage="orders-staging"][data-guide-action="release.deploy"]');
      assert.equal(await deploy.count(),1);
      assert.ok((await deploy.ariaSnapshot()).includes(actions["release.deploy"][locale]),await deploy.ariaSnapshot());
      assert.equal((await deploy.innerText()).trim(),actions["release.deploy"][locale]);
      const scope={target_id:"REL-2026.12.01",stage_id:"orders-staging"};
      // The demo can collapse the second milestone. Exercise ambiguity with
      // both real workflow controls visible, then restore the card layout.
      const unit=manager.locator('[data-guide-milestone="m1_unit"]');
      const contract=manager.locator('[data-guide-milestone="m2_contract"]');
      await unit.waitFor();
      const restore=await contract.evaluateHandle(button=>{
        const marker=document.createComment("workflow");
        button.before(marker);
        document.querySelector('[data-guide-milestone="m1_unit"]').after(button);
        return ()=>marker.replaceWith(button);
      });
      try {
        await contract.waitFor();
        assert.equal((await highlight("release.rerun",scope)).status,"duplicate");
      } finally {
        await restore.evaluate(fn=>fn());
        await restore.dispose();
      }
      for (const [action,params,selector] of [
        ["release.rerun",{...scope,milestone_id:"m1_unit"},'[data-guide-milestone="m1_unit"]'],
        ["release.request",{...scope,stage_id:"orders-api"},'.request-deploy-btn[data-guide-stage="orders-api"]']
      ]) {
        const result=await highlight(action,params);
        assert.equal(result.status,"success",action+" "+JSON.stringify(result));
        assert.equal(result.locale,locale);
        const button=manager.locator('[data-guide-release="REL-2026.12.01"] '+selector);
        assert.equal(await button.count(),1);
        assert.equal((await button.innerText()).trim(),actions[action][locale]);
        assert.ok((await button.ariaSnapshot()).includes(actions[action][locale]));
        assert.equal(await button.evaluate(el=>el.classList.contains("dock-highlight")),true);
      }
      const backmerge=await highlight("release.backmerge",{target_id:"REL-2026.12.01"});
      assert.equal(backmerge.status,"success",JSON.stringify(backmerge));
      const panel=manager.locator('[data-guide-release="REL-2026.12.01"] '+actions["release.backmerge"].selector);
      assert.ok((await panel.innerText()).includes(actions["release.backmerge"][locale]));
    }
    assert.equal((await highlight("companions.agents")).locale,"en");
    assert.equal(await manager.locator('[data-companion-tab="agents"]').evaluate(el=>el.active),true);
    assert.equal((await guide(manager,{type:"fill",selector:"#zone",value:"open"})).status,"forbidden");
    assert.equal((await navigate("/work/cases")).status,"success");
    assert.equal((await navigate("/work/cases?create=1#new-case-goal")).status,"success");
    await manager.locator("#new-case-goal").waitFor();
    assert.ok(manager.url().endsWith("?create=1#new-case-goal"));
    assert.equal((await navigate("/work/cases")).status,"success");
    assert.ok(manager.url().endsWith("/work/cases"));
    assert.equal((await highlight("inbox.drawer")).status,"success");
    await manager.locator("#inbox-drawer-toggle").click();
    await manager.locator("#inbox-drawer.is-open").waitFor();
    await manager.locator("#inbox-drawer-close").click();
    assert.equal((await navigate("/inbox")).status,"success");
    assert.ok(manager.url().endsWith("/inbox"));
    assert.deepEqual(await manager.evaluate(()=>window.writes.filter(p=>/release|decision/.test(p))),[]);
    await manager.close();
    console.log("verified deploy, CI disambiguation, approval, language switch, agents, create, inbox");
    const viewer=await open(browser,"",false,true);
    assert.equal(await viewer.locator("#zone").evaluate(el=>el.value),"open");
    assert.equal(await viewer.locator("#dock-seat md-select-option").count(),0);
    assert.equal(await viewer.locator('[data-guide-menu="inbox"]').count(),0);
    assert.equal(await viewer.locator("details[data-seat-editor]").count(),0);
    await viewer.close();
    console.log("verified open viewer");
    for (const [id,start] of [["UI/UX",""],["Codex 6.3 Astra","detail"],["Edit Test","edit"]]){
      const page=await open(browser,id,start==="detail");
      const route="/companions/"+encodeURIComponent(id);
      if (start) await page.evaluate(()=>{const l=document.querySelector(".lang-select");l.value="en";l.dispatchEvent(new Event("change"));});
      if (start) await page.waitForFunction(()=>document.documentElement.lang==="en");
      await page.evaluate(path=>NervConsole.go(path),start ? route+(start==="edit"?"/edit":"") : "/companions");
      await page.locator(start ? "#seat-hub-body" : "[data-seat-card]").first().waitFor();
      if(start==="edit") await page.locator(".seat-inst-mode-preview").click();
      if (!start) await page.evaluate(()=>{
        document.addEventListener("input",e=>{
          if(e.target.matches(".seat-switch-responsibility")){
            const replacement=e.target.cloneNode(true);
            replacement.value=e.target.value;
            e.target.replaceWith(replacement);
          }
        });
      });
      await ask(page);
      if(start==="edit"){
        const partial=await guide(page,{type:"fill",target_id:id,fields:{".seat-switch-missing":"none",".seat-switch-responsibility":"sample duty"}});
        assert.deepEqual(partial.fields,["missing","success"]);
      }
      const fields={".seat-switch-instructions textarea":"sample instructions",".seat-switch-responsibility":"sample duty"};
      if(start==="edit") delete fields[".seat-switch-responsibility"];
      const result=await guide(page,{type:"fill",target_id:id,fields});
      assert.equal(result.status,"success",JSON.stringify(result)+" "+page.url());
      assert.deepEqual(result.fields,Object.keys(fields).map(()=>"success"));
      assert.ok(!JSON.stringify(result).includes("sample"));
      assert.ok(new URL(page.url()).pathname.endsWith(route+"/edit"));
      assert.equal(await page.locator('[data-seat-hub-panel="config"] details[open][data-seat-editor]').count(),1);
      assert.equal(await page.locator("details[open][data-guide-companion]").getAttribute("data-guide-companion"),id);
      assert.equal(await page.locator("details[open][data-guide-companion] .seat-switch-id").evaluate(el=>el.value),"조직 분석");
      for(const [selector,value] of Object.entries(fields)){
        const host=page.locator("md-outlined-text-field"+selector.split(" ")[0]);
        assert.equal(await host.count(),1);
        assert.equal(await host.evaluate(el=>el.value),value);
        assert.equal(await host.locator("textarea").inputValue(),value);
      }
      assert.deepEqual(await page.evaluate(()=>window.writes.filter(p=>/seats|release|decision/.test(p))),[]);
      if (start==="detail") {
        const blocked=await guide(page,{type:"fill",target_id:"orders-api",selector:".seat-switch-instructions",value:"another"});
        assert.equal(blocked.status,"dirty");
        assert.ok(new URL(page.url()).pathname.endsWith(route+"/edit"));
      }
      if(start==="edit"){
        await page.evaluate(()=>{
          const el=document.querySelector(".seat-switch-instructions");
          el.after(el.cloneNode(true));
        });
        const partial=await guide(page,{type:"fill",target_id:id,fields:{".seat-switch-instructions":"new",".seat-switch-responsibility":"changed"}});
        assert.deepEqual(partial.fields,["duplicate","dirty"]);
        assert.equal(await page.locator(".seat-switch-responsibility").evaluate(el=>el.value),"sample duty");
      }
      console.log("verified",start||"list",id);
      await page.close();
    }
  } finally {await browser.close();}
}
module.exports={open,ask,guide};
if (require.main===module) run().catch(err=>{console.error(err);process.exitCode=1});
