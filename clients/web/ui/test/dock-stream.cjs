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
    const base = {case_id:"case-a", run_id:"run-a", session_id:"session-one", seat_id:seat};
    const old = {inquiry_id:"old", session_id:"session-one", question:"Earlier", answer:"Earlier answer"};
    const turn = { ...base, inquiry_id:"case_run-a", status:"running", question:"Review", answer:"Preview"};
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
      if (url.pathname.endsWith("/ask")) {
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
    runs = [];
    history = [old, {...turn, status:"completed", answer:"Final report"}];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("Final report").waitFor();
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
      {...base, case_id:"", run_id:"mine", request_id:request.request_id, latest_output:"My progress"},
      {...base, run_id:"parallel", latest_output:"Other case progress"}
    ];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("My progress").waitFor();
    await bubble("Other case progress").waitFor();
    assert.equal(await messages.locator(".pending").count(), 2);
    await page.locator("#active-workspace").selectOption("two");
    await page.waitForFunction(() => document.querySelector("#active-workspace").value === "two" && !document.querySelector("#agent-dock").hidden);
    finishAsk({inquiry_id:"mine", answer:"Late private answer", session_id:"session-one"});
    await page.locator("#dock-toggle").click();
    await page.waitForTimeout(150);
    assert.equal(await messages.locator(".dock-msg").count(), 0);
    assert.deepEqual(errors, []);
    console.log("PASS dock stream, final answer reconciliation, concurrent requests and workspace switch");
  } finally { await browser.close(); }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
