// Run after make console-build. Exercise the built console with deterministic REST and WebSocket fixtures.
const assert = require("node:assert/strict");
const path = require("node:path");
const {chromium} = require("playwright");

async function verifyDockResize(page) {
  const handle = page.locator("#dock-resize-handle");
  const position = page.locator("#dock-position");
  const reopen = async () => {
    await page.locator("#dock-collapse").click();
    await page.locator("#dock-drawer").waitFor({state:"hidden"});
    await page.locator("#dock-toggle").click();
    await page.locator("#dock-drawer").waitFor();
  };
  const size = (axis, value) => page.waitForFunction(({axis, value}) => {
    const h = document.getElementById("dock-resize-handle");
    const panel = document.getElementById(axis === "width" ? "agent-dock" : "dock-drawer");
    return Math.round(panel.getBoundingClientRect()[axis]) === value &&
      h.getAttribute("aria-valuenow") === String(value) &&
      h.getAttribute("aria-valuetext")?.includes(String(value)) &&
      localStorage.getItem("nerv.dock." + axis) === String(value);
  }, {axis, value});
  await page.setViewportSize({width:1440, height:900});
  for (const right of [false, true]) {
    if (right) await position.click();
    const axis = right ? "width" : "height";
    const min = right ? 280 : 180;
    const max = right ? 680 : 756;
    await position.focus();
    await page.keyboard.press("Shift+Tab");
    assert.ok(await handle.evaluate(el => el.matches(":focus-visible")));
    assert.equal(await handle.getAttribute("aria-orientation"), right ? "vertical" : "horizontal");
    assert.equal(await handle.getAttribute("aria-valuemin"), String(min));
    assert.equal(await handle.getAttribute("aria-valuemax"), String(max));
    await handle.press("End");
    await size(axis, max);
    await handle.press("Home");
    await size(axis, min);
    const grow = right ? "ArrowLeft" : "ArrowUp";
    await page.keyboard.press(grow);
    await page.keyboard.press(grow);
    await size(axis, min + 20);
    await handle.press(right ? "ArrowRight" : "ArrowDown");
    await size(axis, min + 10);
    await handle.press(right ? "ArrowRight" : "ArrowDown");
    await size(axis, min);
    const box = await handle.boundingBox();
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x - 80, y - 80);
    await page.mouse.up();
    await size(axis, min + 80);
    await reopen();
    await size(axis, min + 80);
  }
  await page.setViewportSize({width:360, height:800});
  await handle.waitFor({state:"hidden"});
  await reopen();
  assert.equal(await handle.isVisible(), false);
  await page.setViewportSize({width:1440, height:900});
  await size("width", 360);
  await position.click();
  await size("height", 260);
  console.log("PASS dock separator keyboard, drag, ARIA size, persistence and mobile layout");
}

async function run() {
  const browser = await chromium.launch({executablePath:process.env.CHROME_PATH});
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
    const first = "BEGIN <em>log</em> " + "가".repeat(21000);
    const last = "나".repeat(4000) + " END";
    const total = Buffer.byteLength(first + last);
    const old = {inquiry_id:"old", session_id:"session-one", question:"Earlier", answer:"Earlier answer"};
    const turn = { ...base, inquiry_id:"case_run-a", status:"running", question:"Review", answer:"Preview"};
    const steers = [];
    const privateRequests = [];
    let asks = 0, rejectRun, activeZone = "secure";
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
        workspace:{workspace_id:ws, role:"operator"}, workspaces, can_operate:true, zone:activeZone,
        menus:[{id:"inbox", title:"Inbox", path:"/inbox"}]
      }});
      if (url.pathname === "/api/seats") {
        if (url.searchParams.has("output_run")) {
          assert.equal(url.searchParams.get("output_run"), base.run_id);
          assert.equal(ws, "one");
          const offset = Number(url.searchParams.get("offset"));
          if (offset) {
            assert.equal(offset, Buffer.byteLength(first));
            assert.equal(Number(url.searchParams.get("total")), total);
          }
          return route.fulfill({json:{text:offset ? last : first, next:offset ? total : Buffer.byteLength(first), total}});
        }
        reads++;
        return route.fulfill({json:{seats:{[seat]:{seat_id:seat}}, private_session:"private-"+ws, preferred_sessions:{[seat]:"session-"+ws},
          active_runs:ws === "one" ? runs : [], inquiries:{[seat]:ws === "one" ? history : []}}});
      }
      if (url.pathname.endsWith("/steer")) {
        const data = req.postDataJSON();
        if (url.pathname === "/api/runs/"+rejectRun+"/steer") {
          runs = runs.filter(run => run.run_id !== rejectRun);
          return route.fulfill({status:409, json:{error:"run ended"}});
        }
        steers.push({path:url.pathname, ws, zone:url.searchParams.get("zone"), data});
        return route.fulfill({json:{entry:{steer_id:"note-"+steers.length, directive:data.directive, ack_source:"queued_directive"}}});
      }
      if (url.pathname === "/api/cases" && url.searchParams.get("report_case") === base.case_id) {
        return route.fulfill({json:{cases:[{case_id:base.case_id,recent_outputs:[{output_id:"output-a", seat_id:seat, report:"Complete report from disk"}]}]}});
      }
      if (url.pathname.endsWith("/ask")) {
        asks++;
        privateRequests.push(req.postDataJSON());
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
    // CASE-NERV-785: first open must immediately show selected companion & destination displayText
    await page.waitForFunction(() => {
      const s = document.getElementById("dock-seat");
      const d = document.getElementById("dock-destination");
      return Boolean(s && s.value === "operator" && String(s.displayText || "").trim() && d && d.value && String(d.displayText || "").trim());
    });
    await verifyDockResize(page);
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
    async function readArchive() {
      await messages.locator(".dock-output-notice button").click();
      const reader = page.locator("#dock-output-reader");
      const content = reader.locator("pre");
      await content.getByText("BEGIN").waitFor();
      assert.equal(await content.textContent(), first);
      assert.equal(await content.locator("em").count(), 0);
      await reader.getByRole("button", {name:/Next section|다음 구간/}).click();
      await content.getByText("END").waitFor();
      assert.equal(await content.textContent(), last);
      await reader.getByRole("button", {name:/Previous section|이전 구간/}).click();
      await content.getByText("BEGIN").waitFor();
      await page.keyboard.press("Escape");
      await reader.waitFor({state:"hidden"});
    }
    socket.send(JSON.stringify({type:"stream.output",zone:"secure",tails:[{...base, latest_output:"Progress",archive_bytes:total}]}));
    await readArchive();
    const input = page.locator("#dock-input");
    const destination = page.locator("#dock-destination");
    assert.equal(await destination.evaluate(el => el.value), "run-a");
    await input.fill("First instruction from the main composer");
    await input.press("Enter");
    await bubble("First instruction from the main composer").waitFor();
    assert.equal(steers[0].path, "/api/runs/run-a/steer");
    assert.equal(asks, 0);
    await input.fill("unfinished draft");
    runs = [];
    history = [old, {...turn, status:"completed", output_id:"output-a", archive_bytes:total, report_truncated:true, answer:"Final report"}];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("Final report").waitFor();
    await readArchive();
    assert(await page.locator("#dock-send").isDisabled());
    assert.equal(await input.inputValue(), "unfinished draft");
    await input.press("Enter");
    assert.equal(steers.length, 1);
    assert.equal(asks, 0);
    await destination.click().then(() => destination.locator('md-select-option[value="chat"]').click());
    await messages.locator(".dock-msg.assistant").filter({hasText:"Final report"}).getByRole("button", {name:/전체 보고서|Full report/}).click();
    await bubble("Complete report from disk").waitFor();
    assert.equal(await messages.locator(".dock-msg.assistant").count(), 2);
    assert.equal(await messages.locator(".pending").count(), 0);
    assert(await previous.evaluate(el => el.isConnected));
    await page.reload();
    await page.locator("#token input").fill("test");
    await page.locator("#token input").press("Enter");
    await page.locator("#dock-toggle").click();
    await bubble("Final report").waitFor();
    await readArchive();
    if (await destination.evaluate(el => el.value) !== "chat") {
      await destination.click();
      await destination.locator('md-select-option[value="chat"]').click();
    }
    await input.fill("Private question");
    await input.press("Enter");
    const request = await askReceived;
    assert.equal(request.session_id, "private-one");
    assert.equal(request.conversation, "private");
    assert.match(request.request_id, /^[a-f0-9]{32}$/);
    const nextAsk = page.waitForRequest(req => req.url().endsWith("/ask") && req.postDataJSON().question === "One more detail");
    await input.fill("One more detail");
    await input.press("Enter");
    await nextAsk;
    await bubble("One more detail").waitFor();
    runs = [
      {...base, case_id:"", session_id:"private-one", run_id:"mine", request_id:request.request_id, latest_output:"My progress"},
      {...base, case_id:"case-b", session_id:"native-b", run_id:"parallel", latest_output:"Other case progress"},
      {...base, case_id:"case-c", session_id:"native-c", run_id:"parallel-c", latest_output:"C progress"}
    ];
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await bubble("My progress").waitFor();
    await bubble("Other case progress").waitFor();
    await bubble("C progress").waitFor();
    assert.equal(await messages.locator(".pending").count(), 4);
    assert.equal(await destination.evaluate(el => el.value), "chat");
    await page.locator('[data-steer-run="parallel"]').click();
    assert.equal(await destination.evaluate(el => el.value), "parallel");
    await input.fill("Check the logs");
    await input.press("Alt+Enter");
    await input.pressSequentially("before retrying.");
    const progress = ["first","second","third","fourth","fifth","sixth","seventh","eighth"].join("\n");
    socket.send(JSON.stringify({type:"stream.output", zone:"secure", tails:[{...runs[1], latest_output:progress}]}));
    await messages.getByText("eighth", {exact:false}).waitFor();
    assert.match(await messages.locator(".pending").filter({hasText:"eighth"}).textContent(), /first/);
    const directive = "Check the logs\nbefore retrying.";
    assert.equal(await input.inputValue(), directive);
    await input.press("Enter");
    await bubble(directive).waitFor();
    assert.deepEqual(steers.slice(1), [{path:"/api/runs/parallel/steer", zone:"secure", ws:"one",
      data:{directive}}]);
    assert.equal(asks, 2);
    assert.equal(privateRequests[1].session_id, request.session_id);
    assert.notEqual(privateRequests[1].request_id, request.request_id);
    assert.equal(await destination.evaluate(el => el.value), "");
    await input.fill("choose only once");
    await input.press("Enter");
    assert.equal(await input.inputValue(), "choose only once");
    assert.equal(asks, 2);
    assert.equal(steers.length, 2);
    const note = messages.locator(".dock-msg.user").filter({hasText:"before retrying."});
    await note.getByText(/지시 접수|Instruction queued/).waitFor();
    const receipt = {...runs[1], inquiry_id:"note-2", run_id:"", question:directive, steering_status:"delivered"};
    history.push(receipt);
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await note.getByText(/에이전트에 전달됨|Delivered to agent/).waitFor();
    receipt.steering_status = "applied";
    socket.send(JSON.stringify({type:"stream.output", zone:"secure"}));
    await note.getByText(/지시를 받은 턴 완료|Turn with instruction completed/).waitFor();
    assert.equal(await note.count(), 1);
    await page.locator('[data-steer-run="parallel-c"]').click();
    await input.fill("late case instruction");
    rejectRun = "parallel-c";
    const rejected = page.waitForResponse(res => res.url().includes("/parallel-c/steer") && res.status() === 409);
    await input.press("Enter");
    await rejected;
    await page.waitForFunction(() => !document.querySelector("#dock-input").readOnly && document.querySelector("#dock-send").disabled);
    assert.equal(await input.inputValue(), "late case instruction");
    assert.equal(steers.length, 2);
    assert.equal(asks, 2);
    await page.locator("#active-workspace").click().then(() => page.locator('#active-workspace md-select-option[value="two"]').click());
    await page.waitForFunction(() => document.querySelector("#active-workspace").value === "two" && !document.querySelector("#agent-dock").hidden);
    finishAsk({inquiry_id:"mine", answer:"Late private answer", session_id:"session-one"});
    await page.locator("#dock-toggle").click();
    await page.waitForTimeout(150);
    assert.equal(await messages.locator(".dock-msg").count(), 0);
    assert.equal(await destination.evaluate(el => el.value), "workspace");
    // CASE-NERV-785: idle workspace open must auto-select companion & workspace virtual session with visible displayText
    const idleDockState = await page.evaluate(() => {
      const s = document.getElementById("dock-seat");
      const d = document.getElementById("dock-destination");
      return {
        seatValue: s?.value || "",
        seatDisplay: String(s?.displayText || "").trim(),
        destValue: d?.value || "",
        destDisplay: String(d?.displayText || "").trim(),
      };
    });
    assert.equal(idleDockState.seatValue, "operator");
    assert.ok(idleDockState.seatDisplay.includes("operator"), `expected non-empty #dock-seat displayText, got "${idleDockState.seatDisplay}"`);
    assert.equal(idleDockState.destValue, "workspace");
    assert.ok(idleDockState.destDisplay.length > 0, `expected non-empty #dock-destination displayText, got "${idleDockState.destDisplay}"`);
    const sharedPost = page.waitForRequest(req => req.url().endsWith("/ask"));
    await input.fill("Shared follow-up");
    await input.press("Enter");
    const shared = (await sharedPost).postDataJSON();
    assert.equal(shared.conversation, "workspace");
    assert.equal(shared.session_id, "session-two");

    // The dock sends the selected open zone separately from the untrusted UI context.
    activeZone = "open";
    await page.reload();
    await page.locator("#token input").fill("test");
    await page.locator("#token input").press("Enter");
    await page.locator("#dock-toggle").click();
    const openPost = page.waitForRequest(req => new URL(req.url()).pathname.endsWith("/ask"));
    await input.fill("Open research");
    await input.press("Enter");
    const openRequest = await openPost;
    assert.equal(new URL(openRequest.url()).searchParams.get("zone"), "open");
    assert.equal(openRequest.postDataJSON().context.zone, "open");
    assert.ok(openRequest.headers()["x-nerv-workspace"]);
    assert.deepEqual(errors, []);
    console.log("PASS dock live output, targeted steering from the composer, busy-agent follow-ups and workspace isolation");
  } finally { await browser.close(); }
}
run().catch(error => { console.error(error); process.exitCode = 1; });
