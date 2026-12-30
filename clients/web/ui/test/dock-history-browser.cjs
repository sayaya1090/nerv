// Run after assembleConsole. Optional BASE_CONSOLE_JS points at the pre-change bundle.
const assert = require("node:assert/strict");
const path = require("node:path");
const {chromium} = require("playwright");

async function run(browser, legacy) {
  const page = await browser.newPage({viewport:{width:390,height:844},locale:"ko-KR"});
  page.setDefaultTimeout(9000);
  const errors = [], pages = [];
  page.on("pageerror",e=>errors.push(e.message));
  const seats = ["alpha","beta","gamma"].map(seat_id=>({seat_id,name:seat_id,zone:"secure"}));
  const preferred_sessions = Object.fromEntries(seats.map(s=>[s.seat_id,"session-"+s.seat_id]));
  function turn(id,i) {
    return {seat_id:id,session_id:preferred_sessions[id],inquiry_id:id+i,question:"Question "+i,
      status:"completed",answer:id+"-"+i+" "+"response ".repeat(65),asked_at:"2026-12-01T12:00:00Z"};
  }
  const inquiries = Object.fromEntries(seats.map(({seat_id:id})=>[id,Array.from({length:60},(_,i)=>turn(id,i))]));
  let active_runs=[], socket, bytes=0, totalBytes=0, summaries=0, releaseHistory;
  const gate=new Promise(resolve=>{releaseHistory=resolve;});
  await page.routeWebSocket("**/api/stream?*",ws=>ws.onMessage(()=>{
    socket=ws;
    ws.send(JSON.stringify({type:"stream.ready",zone:"secure",cursors:{}}));
  }));
  const origin="http://127.0.0.1:4248";
  await page.route("**/*",async route=>{
    const u=new URL(route.request().url()), p=u.pathname, q=u.searchParams;
    if(u.origin!==origin)return route.abort();
    const send=json=>route.fulfill({json});
    if(p==="/auth/options")return send({});
    if(p==="/api/stream/ticket")return send({ticket:"local"});
    if(p==="/api/menus")return send({zone:"secure",role:"admin",manager:true,can_operate:true,
      menus:[{id:"dashboard",path:"/dashboard",title:"Dashboard"},{id:"inbox",path:"/inbox",title:"Inbox"}]});
    if(p==="/api/dashboard")return send({flow:{active:0,done:0},actions:[],releases:{deployed:[],pending:[]},companion_workloads:[]});
    if(p==="/api/inbox")return send({items:[{decision_id:"D-1",seat_id:"alpha",title:"Approval"}],handoffs:[],org_proposals:[]});
    if(p==="/api/seats"){
      const base={seats,preferred_sessions,zone:"secure",workspace_id:"",private_session:"dock-u-test",active_runs};
      const entries=id=>inquiries[id].flatMap(t=>["q","a"].map(role=>({
        k:role+t.inquiry_id.padStart(16,"0"),v:role==="q"&&t.edited?"0123456789abcdee":"0123456789abcdef",inquiry:{...t,
          question:role==="q"?t.question:"",answer:role==="a"?t.answer:""}
      })));
      if(q.get("dock")==="history"){
        const id=q.get("seat_id");
        assert.equal(q.get("session_id"),preferred_sessions[id]);
        let list=entries(id);
        const before=q.get("before"), keys=q.get("keys");
        if(before)list=list.slice(0,list.findIndex(e=>e.k===before));
        const messages=keys?list.filter(e=>keys.split(",").includes(e.k)):list.slice(before?-20:-10);
        pages.push([id,messages.length]);
        await gate;
        return send({...base,seat_id:id,session_id:preferred_sessions[id],messages,next_before:list.length>messages.length?messages[0].k:""});
      }
      const dock_index=Object.fromEntries(seats.map(({seat_id:id})=>[id,entries(id).map(({k,v})=>({k,v}))]));
      const response=q.has("dock")?{...base,dock_index}:{...base,inquiries};
      totalBytes+=Buffer.byteLength(JSON.stringify(response));
      if(!bytes)bytes=totalBytes;
      if(++summaries===1)inquiries.beta.push(turn("beta",60)); // after snapshot, before delivery
      return send(response);
    }
    if(p.startsWith("/api/"))return send({});
    const file=p==="/dashboard"||p==="/"?"index.html":p.slice(1);
    return route.fulfill({path:legacy&&file==="console.js"?process.env.BASE_CONSOLE_JS:path.join(__dirname,"../build/console",file)});
  });
  await page.goto(origin+"/dashboard");
  await page.waitForFunction(()=>!document.querySelector("#connect")?.disabled);
  const input=page.locator("#token input");
  await input.fill("local");
  const start=await page.evaluate(()=>performance.now());
  await input.press("Enter");
  await page.waitForFunction(()=>document.querySelectorAll("#dock-seat md-select-option").length===3);
  const metrics=await page.evaluate(start=>({ms:Math.round(performance.now()-start),nodes:document.querySelectorAll("#dock-messages *").length}),start);
  await page.waitForTimeout(500);
  console.log({legacy,bytes,totalBytes,summaries,...metrics});
  if(legacy){await page.close();return;}
  const count=n=>page.waitForFunction(n=>document.querySelectorAll("#dock-messages .dock-msg").length===n,n);
  const badge=n=>page.waitForFunction(n=>{const b=document.querySelector("#dock-badge");return n? !b.hidden&&Number(b.textContent)===n:b.hidden;},n);
  const change=id=>page.locator("#dock-seat").evaluate((el,id)=>{el.value=id;el.dispatchEvent(new Event("change"));},id);
  await badge(1);
  assert.deepEqual(pages,[]);
  assert.ok(bytes<Buffer.byteLength(JSON.stringify(inquiries)));
  await count(0);
  await page.locator("#inbox-drawer-toggle").evaluate(el=>el.click());
  await page.waitForFunction(()=>document.querySelector("#inbox-drawer-count").textContent==="1");
  await page.locator("#inbox-drawer-close").click();
  await page.locator("#dock-toggle").click();
  const approval=page.locator('#dock-pending-inbox-banner[data-focus-decision-id="D-1"]');
  await approval.waitFor({state:"visible"});
  await count(0);
  const signal=()=>socket.send(JSON.stringify({type:"seat.updated",zone:"secure"}));
  active_runs=[{seat_id:"alpha",session_id:preferred_sessions.alpha,run_id:"run",latest_output:"live-progress",started_at:new Date().toISOString()}];
  signal();
  await page.locator("#dock-messages").getByText("live-progress",{exact:false}).first().waitFor();
  active_runs=[];
  signal();
  await count(0);
  // New activity while the first history response is still blocked.
  inquiries.alpha.push(turn("alpha",60));
  const summaryResponse=page.waitForResponse(r=>new URL(r.url()).searchParams.get("dock")==="summary");
  signal();
  await (await summaryResponse).finished();
  releaseHistory();
  await count(12);
  await page.waitForFunction(()=>document.querySelector("#dock-messages").scrollTop>50);
  await page.waitForTimeout(350);
  await page.evaluate(()=>{
    const box=document.querySelector("#dock-messages");
    window.original=box.firstElementChild;
    box.scrollTop=0;
    window.anchor=original.getBoundingClientRect().top;
  });
  await count(32);
  assert.ok(await page.evaluate(()=>original.isConnected&&Math.abs(original.getBoundingClientRect().top-anchor)<3));
  await badge(1);
  await change("beta");
  await approval.waitFor({state:"hidden"});
  await badge(0);
  await count(10);
  assert.deepEqual(pages,[["alpha",10],["alpha",2],["alpha",20],["beta",10]]);
  await change("alpha");
  await count(32);
  assert.ok(await page.evaluate(()=>original.isConnected));
  inquiries.alpha.push(turn("alpha",61));
  signal();signal();
  await count(34);
  assert.deepEqual(pages.at(-1),["alpha",2]);
  Object.assign(inquiries.alpha.at(-1),{edited:true,question:"Changed question"});
  signal();
  await page.locator("#dock-messages").getByText("Changed question",{exact:false}).first().waitFor();
  await count(34);
  assert.deepEqual(pages.at(-1),["alpha",1]);
  await socket.close();
  inquiries.gamma.push(turn("gamma",60));
  await badge(1);
  signal();signal();
  await page.waitForTimeout(600);
  await badge(1);
  for(let i=61;i<81;i++)inquiries.beta.push(turn("beta",i));
  signal();
  await badge(21);
  const requests=pages.length;
  await change("beta");
  await page.locator("#dock-messages").getByText("beta-80 ",{exact:false}).first().waitFor();
  assert.deepEqual(pages.slice(requests),[["beta",10]]);
  await badge(1);
  preferred_sessions.beta="new-session";
  inquiries.beta=[turn("beta",99)];
  signal();
  await count(2);
  assert.ok(!(await page.locator("#dock-messages").innerText()).includes("beta-80 "));
  await badge(1);
  assert.deepEqual(errors,[]);
  console.log("PASS snapshot, closed, approval, live, 10/20, scroll anchor, switch, delta, reconnect, dedup, backlog, session");
  await page.close();
}
(async()=>{
  const browser=await chromium.launch();
  try{
    if(process.env.BASE_CONSOLE_JS)await run(browser,true);
    await run(browser,false);
  }finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
