// Run after make console-build. Exercise the built console with deterministic REST and WebSocket fixtures.
const assert = require("node:assert/strict");
const path = require("node:path");
const {chromium} = require("playwright");

async function run() {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const root = path.resolve(__dirname, "../build/console");
    const origin = "http://127.0.0.1:19277";
    const seat = "operator";
    const workspaces = ["one", "two"].map(id => ({workspace_id:id, name:id}));
    const base = {case_id:"case-a", run_id:"run-a", session_id:"case-session", seat_id:seat};
    const old = {inquiry_id:"old", session_id:"session-one", question:"Earlier", answer:"Earlier answer"};
    const turn = { ...base, inquiry_id:"case_run-a", status:"running", question:"Review", answer:"Preview"};
    const steers = [];
    let asks = 0;
    let runs = [{...base, latest_output:"Preview"}];
    let history = [old, turn], reads = 0, socket, pendingPost;
    const askReceived = new Promise(resolve => { pendingPost = resolve; });
    let finishAsk;
    const askReply = new Promise(resolve => { finishAsk = resolve; });
    await page.routeWebSocket("**/api/stream?*", ws => {
      ws.onMessage(() => { socket = ws; ws.send(JSON.stringify({type:"stream.ready", zone:"secure", cursors:{}})); });
    });
    await page.route(origin + "/**", async route => {
      const req = route.request();
      const url = new URL(req.url());
      const ws = req.headers()["x-nerv-workspace"] || "one";
      if (url.pathname === "/auth/options") return route.fulfill({json:{}});
      if (url.pathname === "/api/menus") return route.fulfill({json:{
        workspace:{workspace_id:ws, role:"operator"}, workspaces, can_operate:true, zone:"secure",
        menus:[{id:"inbox", title:"Inbox", path:"/inbox"}]
      }});
      if (url.pathname === "/api/seats") {
        reads++;
        return route.fulfill({json:{seats:{[seat]:{seat_id:seat}}, preferred_sessions:{[seat]:"session-"+ws},
          active_runs:ws === "one" ? runs : [], inquiries:{[seat]:ws === "one" ? history : []}}});
      }
      if (url.pathname.endsWith("/steer")) {
        const data = req.postDataJSON();
        steers.push({path:url.pathname, ws, zone:url.searchParams.get("zone"), data});
        return route.fulfill({json:{entry:{steer_id:"note-1", directive:data.directive, ack_source:"queued_directive"}}});
      }
      if (url.pathname === "/api/cases" && url.searchParams.get("report_case") === base.case_id) {
        return route.fulfill({json:{cases:[{case_id:base.case_id,recent_outputs:[{output_id:"output-a", seat_id:seat, report:"Complete report from disk"}]}]}});
      }
      if (url.pathname.endsWith("/ask")) {
        asks++;
        pendingPost(req.postDataJSON());
        return route.fulfill({json:await askReply});
      }
      if (url.pathname === "/api/stream/ticket") return route.fulfill({json:{ticket:"test"}});
      if (url.pathname.startsWith("/api/")) return route.fulfill({json:{}});
      const file = url.pathname === "/" || url.pathname === "/inbox" ? "index.html" : url.pathname.slice(1);
      return route.fulfill({path:path.join(root,file)});
    });
    await page.goto(origin);
    await page.locator("#token input").fill("test");
    await page.locator("#token input").press("Enter");
    await page.locator("#dock-toggle").click();
    const messages = page.locator("#dock-messages");
    const bubble = text => messages.locator(".dock-msg-body").getByText(text, {exact:true});
    await bubble("Preview").waitFor();
    const previous = await bubble("Earlier answer").elementHandle();
    // A real partial frame must update just the corresponding run, without a REST refresh.
    await page.waitForTimeout(550); // allow the initial stream.ready resync to complete
    const baseline = reads;
    socket.send(JSON.stringify({type:"stream.output", zone:"secure", tails:[{...base, latest_output:"Progress"}]}));
    await bubble("Progress").waitFor();
    await page.waitForTimeout(500);
    assert.equal(reads, baseline);
    await page.locator('[data-steer-run="run-a"]').click();
    const steerInput = page.locator("#dock-steer-input");
    await steerInput.fill("unfinished draft");
    runs = [];
    history = [old, {...turn, status:"completed", output_id:"output-a", answer:"Final report"}];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("Final report").waitFor();
    assert(await page.locator("#dock-steer-send").isDisabled());
    assert.equal(await steerInput.inputValue(), "unfinished draft");
    await steerInput.press("Enter");
    assert.equal(steers.length, 0);
    assert.equal(asks, 0);
    await page.locator("#dock-steer-cancel").click();
    await messages.locator(".assistant").filter({hasText:"Final report"}).getByRole("button", {name:/전체 보고서|Full report/}).click();
    await bubble("Complete report from disk").waitFor();
    assert.equal(await messages.locator(".assistant").count(), 2);
    assert.equal(await messages.locator(".pending").count(), 0);
    assert(await previous.evaluate(el => el.isConnected));
    const input = page.locator("#dock-input");
    await input.fill("Private question");
    await input.press("Enter");
    const request = await askReceived;
    assert.equal(request.session_id, "session-one");
    assert.match(request.request_id, /^[a-f0-9]{32}$/);
    runs = [
      {...base, case_id:"", session_id:"session-one", run_id:"mine", request_id:request.request_id, latest_output:"My progress"},
      {...base, case_id:"case-b", session_id:"native-b", run_id:"parallel", latest_output:"Other case progress"},
      {...base, case_id:"case-c", session_id:"native-c", run_id:"parallel-c", latest_output:"C progress"}
    ];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("My progress").waitFor();
    await bubble("Other case progress").waitFor();
    await bubble("C progress").waitFor();
    assert.equal(await messages.locator(".pending").count(), 3);
    await page.locator('[data-steer-run="parallel"]').click();
    assert.match(await page.locator("#dock-steer-target").textContent(), /case-b.*native-b/);
    await steerInput.fill("Check the logs");
    await steerInput.press("Alt+Enter");
    await steerInput.pressSequentially("before retrying.");
    const progress = ["first","second","third","fourth","fifth","sixth","seventh","eighth"].join("\n");
    socket.send(JSON.stringify({type:"stream.output", zone:"secure", tails:[{...runs[1], latest_output:progress}]}));
    await messages.getByText("eighth", {exact:false}).waitFor();
    assert.match(await messages.locator(".pending").filter({hasText:"eighth"}).textContent(), /first/);
    const directive = "Check the logs\nbefore retrying.";
    assert.equal(await steerInput.inputValue(), directive);
    await steerInput.press("Enter");
    await page.locator("#dock-steer-form").waitFor({state:"hidden"});
    assert.deepEqual(steers, [{path:"/api/cases/case-b/steer", zone:"secure", ws:"one",
      data:{action:"nudge", run_id:"parallel", seat_id:seat, session_id:"native-b", directive}}]);
    assert.equal(asks, 1);
    const note = messages.locator(".user").filter({hasText:"before retrying."});
    await note.getByText(/지시 접수|Instruction queued/).waitFor();
    const receipt = {...runs[1], inquiry_id:"note-1", run_id:"", question:directive, steering_status:"delivered"};
    history.push(receipt);
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await note.getByText(/에이전트에 전달됨|Delivered to agent/).waitFor();
    receipt.steering_status = "applied";
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await note.getByText(/지시를 받은 턴 완료|Turn with instruction completed/).waitFor();
    assert.equal(await note.count(), 1);
    await page.locator('[data-steer-run="parallel-c"]').click();
    await steerInput.fill("private draft");
    await page.locator("#active-workspace").selectOption("two");
    await page.waitForFunction(() => document.querySelector("#active-workspace").value === "two" && !document.querySelector("#agent-dock").hidden);
    finishAsk({inquiry_id:"mine", answer:"Late private answer", session_id:"session-one"});
    await page.locator("#dock-toggle").click();
    await page.waitForTimeout(150);
    assert.equal(await messages.locator(".dock-msg").count(), 0);
    assert(await page.locator("#dock-steer-form").isHidden());
    assert.equal(await steerInput.inputValue(), "");
    assert.deepEqual(errors, []);
    console.log("PASS dock stream, final answer reconciliation, concurrent requests and workspace switch");
  } finally { await browser.close(); }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
