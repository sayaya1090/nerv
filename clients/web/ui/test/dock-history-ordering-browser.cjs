// CASE-NERV-1431 browser E2E regression:
// Verifies agent dock display order against server dock_index across:
// 1. Dock kept continuously open across multiple screens (/dashboard -> /releases -> /inbox)
// 2. Out-of-order arrival between real-time /ask response and dock=summary/dock=history
// 3. Case execution / QA / auto-PR records appended after workspace questions (including duplicate wording)
// 4. WebSocket disconnect & reconnect resync
// 5. Full page reload (before & after comparison against server index)
// 6. Desktop (1440x900) and Mobile (390x844) viewports, scroll pinning, and zero pageerrors
"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium } = require("playwright");

async function runScenario(browser, viewport) {
  const page = await browser.newPage({ viewport, locale: "ko-KR" });
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));

  const seatId = "core-system";
  const sessionId = "session-core-system";
  const seats = [{ seat_id: seatId, name: "코어 시스템", display_name: "코어 시스템", zone: "secure" }];
  const preferred_sessions = { [seatId]: sessionId };

  // Server-authoritative ordered history log (each item produces q/a or a entry in dock_index)
  const serverEntries = [];
  let seq = 1890;
  function appendQuestionTurn({ requestId, question, answer, askedAt, completedAt }) {
    const id = String(seq++);
    const inqId = "inq-" + id;
    serverEntries.push({
      k: "q" + id.padStart(16, "0"),
      v: "v1",
      r: "",
      text: question,
      role: "user",
      inquiry: {
        seat_id: seatId,
        session_id: sessionId,
        inquiry_id: inqId,
        request_id: requestId,
        question,
        answer: "",
        status: "completed",
        asked_at: askedAt
      }
    });
    serverEntries.push({
      k: "a" + id.padStart(16, "0"),
      v: "v1",
      r: requestId,
      text: answer,
      role: "assistant",
      inquiry: {
        seat_id: seatId,
        session_id: sessionId,
        inquiry_id: inqId,
        request_id: requestId,
        question: "",
        answer,
        status: "completed",
        asked_at: askedAt,
        completed_at: completedAt
      }
    });
    return inqId;
  }

  function appendCaseEvent({ answer, completedAt }) {
    const id = String(seq++);
    const inqId = "case-inq-" + id;
    serverEntries.push({
      k: "a" + id.padStart(16, "0"),
      v: "v1",
      r: "",
      text: answer,
      role: "assistant",
      inquiry: {
        seat_id: seatId,
        session_id: sessionId,
        inquiry_id: inqId,
        case_id: "CASE-NERV-1426",
        question: "",
        answer,
        status: "completed",
        completed_at: completedAt
      }
    });
  }

  let sockets = [];
  let activeSocket = null;
  await page.routeWebSocket("**/api/stream?*", ws => {
    sockets.push(ws);
    activeSocket = ws;
    ws.onMessage(() => {
      ws.send(JSON.stringify({ type: "stream.ready", zone: "secure", cursors: {} }));
    });
  });

  // Race control for Q3: hold /ask HTTP response until dock=history delivers Q3+A3+QA result
  let holdThirdAsk = false;
  let releaseThirdAsk = null;
  let thirdAskArrivedResolve = null;
  const thirdAskArrived = new Promise(r => { thirdAskArrivedResolve = r; });

  const origin = "http://127.0.0.1:4259";
  let askCount = 0;

  await page.route("**/*", async route => {
    const u = new URL(route.request().url());
    const p = u.pathname;
    const q = u.searchParams;
    if (u.origin !== origin) return route.abort();
    const send = json => route.fulfill({ json });

    if (p === "/auth/options") return send({});
    if (p === "/api/stream/ticket") return send({ ticket: "local" });
    if (p === "/api/menus") {
      return send({
        zone: "secure",
        role: "admin",
        manager: true,
        can_operate: true,
        menus: [
          { id: "dashboard", path: "/dashboard", title: "대시보드" },
          { id: "releases", path: "/releases", title: "릴리즈 및 배포" },
          { id: "inbox", path: "/inbox", title: "결정 수신함" }
        ]
      });
    }
    if (p === "/api/dashboard") return send({ flow: { active: 0, done: 0 }, actions: [], releases: { deployed: [], pending: [] }, companion_workloads: [] });
    if (p === "/api/releases") return send({ releases: [], projects: [], stages: [] });
    if (p === "/api/inbox") return send({ items: [], handoffs: [], org_proposals: [] });

    if (p === `/api/seats/${seatId}/ask` && route.request().method() === "POST") {
      askCount++;
      const body = JSON.parse(route.request().postData() || "{}");
      const reqId = body.request_id || `req-${askCount}`;
      const question = body.question || "";
      const answerMap = {
        1: "#1401 완료 보류 사유 안내",
        2: "조직 결합도 이슈 #1423 등록 완료",
        3: "조직 결합도 이슈 #1425 등록 완료"
      };
      const timeMap = {
        1: ["2026-12-31T08:01:20+09:00", "2026-12-31T08:01:22+09:00"],
        2: ["2026-12-31T08:38:55+09:00", "2026-12-31T08:38:58+09:00"],
        3: ["2026-12-31T09:09:50+09:00", "2026-12-31T09:09:56+09:00"]
      };
      const answer = answerMap[askCount] || `답변 ${askCount}`;
      const [askedAt, completedAt] = timeMap[askCount] || ["2026-12-31T09:10:00+09:00", "2026-12-31T09:10:05+09:00"];
      const inqId = appendQuestionTurn({ requestId: reqId, question, answer, askedAt, completedAt });

      if (askCount === 3 && holdThirdAsk) {
        // Also append a newer case QA record on server BEFORE /ask HTTP response resolves!
        appendCaseEvent({ answer: "CASE-NERV-1426 QA 결과 통과", completedAt: "2026-12-31T09:35:00+09:00" });
        thirdAskArrivedResolve();
        await new Promise(resolve => { releaseThirdAsk = resolve; });
      }
      return send({
        session_id: sessionId,
        inquiry_id: inqId,
        request_id: reqId,
        status: "completed",
        answer,
        completed_at: completedAt
      });
    }

    if (p === "/api/seats") {
      const base = { seats, preferred_sessions, zone: "secure", workspace_id: "", private_session: "dock-u-1431", active_runs: [] };
      if (q.get("dock") === "history") {
        const before = q.get("before");
        const keys = q.get("keys");
        let list = serverEntries.slice();
        if (before) {
          const idx = list.findIndex(e => e.k === before);
          list = idx >= 0 ? list.slice(0, idx) : [];
        }
        const slice = keys
          ? list.filter(e => keys.split(",").includes(e.k))
          : list.slice(before ? -20 : -10);
        const messages = slice.map(({ k, v, inquiry }) => ({ k, v, inquiry }));
        return send({
          ...base,
          seat_id: seatId,
          session_id: sessionId,
          messages,
          next_before: list.length > slice.length && slice.length > 0 ? slice[0].k : ""
        });
      }
      const dock_index = {
        [seatId]: serverEntries.map(({ k, v, r }) => (r ? { k, v, r } : { k, v }))
      };
      return send(q.has("dock") ? { ...base, dock_index } : { ...base, inquiries: {} });
    }

    if (p.startsWith("/api/")) return send({});
    const file = (p === "/" || p === "/dashboard" || p === "/releases" || p === "/inbox") ? "index.html" : p.slice(1);
    return route.fulfill({ path: path.join(__dirname, "../build/console", file) });
  });

  async function login() {
    await page.waitForFunction(() => !document.querySelector("#connect")?.disabled);
    const input = page.locator("#token input");
    await input.fill("local");
    await input.press("Enter");
    await page.waitForFunction(() => document.querySelectorAll("#dock-seat md-select-option").length >= 1);
  }

  async function readDisplayedTexts() {
    return page.evaluate(() => {
      return [...document.querySelectorAll("#dock-messages .dock-msg")].map(el => (el.innerText || "").trim());
    });
  }

  function assertMatchesServerIndex(displayed, label) {
    const expectedTexts = serverEntries.map(e => e.text);
    assert.equal(
      displayed.length,
      expectedTexts.length,
      `[${viewport.width}px ${label}] displayed count (${displayed.length}) must match server index count (${expectedTexts.length}): ${JSON.stringify(displayed)}`
    );
    for (let i = 0; i < expectedTexts.length; i++) {
      assert.ok(
        displayed[i].includes(expectedTexts[i]),
        `[${viewport.width}px ${label}] index ${i}: expected "${expectedTexts[i]}" in "${displayed[i]}"\nfull displayed=${JSON.stringify(displayed)}`
      );
    }
  }

  async function sendDockQuestion(text) {
    const input = page.locator("#dock-input");
    await input.fill(text);
    await input.press("Enter");
  }

  function pushSeatUpdated() {
    assert.ok(activeSocket, "WebSocket must be connected");
    activeSocket.send(JSON.stringify({ type: "seat.updated", zone: "secure" }));
  }

  // 1) Open dashboard and keep dock OPEN continuously across screens
  await page.goto(origin + "/dashboard");
  await login();
  await page.locator("#dock-toggle").click();
  await page.locator("#dock-input").waitFor({ state: "visible" });

  // Q1 on /dashboard (normal real-time /ask completes before dock=summary)
  await sendDockQuestion("#1401 완료 보류 관련 질문");
  await page.locator("#dock-messages").getByText("#1401 완료 보류 사유 안내", { exact: false }).waitFor();

  // Navigate to /releases while dock remains OPEN, send Q2
  await page.evaluate(() => window.history.pushState({}, "", "/releases"));
  await sendDockQuestion("조직 결합도 이슈 등록 요청");
  await page.locator("#dock-messages").getByText("조직 결합도 이슈 #1423 등록 완료", { exact: false }).waitFor();

  // Navigate to /inbox while dock remains OPEN, send Q3 (identical wording!) with OUT-OF-ORDER race:
  // dock=summary + dock=history (including Q3, A3, and CASE-NERV-1426 QA 결과 통과) arrives BEFORE /ask resolves!
  holdThirdAsk = true;
  await page.evaluate(() => window.history.pushState({}, "", "/inbox"));
  await sendDockQuestion("조직 결합도 이슈 등록 요청");
  await thirdAskArrived;

  // Trigger seat.updated while /ask is still held in flight
  const histPromise = page.waitForResponse(r => new URL(r.url()).searchParams.get("dock") === "history");
  pushSeatUpdated();
  await (await histPromise).finished();
  await page.locator("#dock-messages").getByText("CASE-NERV-1426 QA 결과 통과", { exact: false }).waitFor();

  // Now release the delayed /ask HTTP response
  releaseThirdAsk();
  await page.waitForTimeout(250);

  // Append auto-PR start and PR #1430 completion while dock stays OPEN
  appendCaseEvent({ answer: "자동 PR 시작", completedAt: "2026-12-31T09:38:00+09:00" });
  appendCaseEvent({ answer: "PR #1430 생성 완료", completedAt: "2026-12-31T09:40:21+09:00" });
  const histPR = page.waitForResponse(r => new URL(r.url()).searchParams.get("dock") === "history");
  pushSeatUpdated();
  await (await histPR).finished();
  await page.locator("#dock-messages").getByText("PR #1430 생성 완료", { exact: false }).waitFor();

  // Verify 1:1 match with server index while dock stayed continuously open
  const displayedWhileOpen = await readDisplayedTexts();
  assertMatchesServerIndex(displayedWhileOpen, "dock-open-continuous-with-race");

  // Verify scroll stays pinned to bottom
  const bottomPinned = await page.evaluate(() => {
    const box = document.querySelector("#dock-messages");
    return box ? (box.scrollHeight - box.clientHeight - box.scrollTop) <= 8 : false;
  });
  assert.ok(bottomPinned, `[${viewport.width}px] dock must remain pinned to bottom after live updates`);

  // 2) WebSocket disconnect & reconnect while new server record is added
  const prevSocketCount = sockets.length;
  appendCaseEvent({ answer: "PR #1430 머지 확인 완료", completedAt: "2026-12-31T09:42:00+09:00" });
  await activeSocket.close();
  const deadline = Date.now() + 9000;
  while (sockets.length <= prevSocketCount && Date.now() < deadline) {
    await page.waitForTimeout(100);
  }
  assert.ok(sockets.length > prevSocketCount, `[${viewport.width}px] WebSocket must reconnect after close`);
  pushSeatUpdated();
  await page.locator("#dock-messages").getByText("PR #1430 머지 확인 완료", { exact: false }).waitFor();

  const displayedAfterReconnect = await readDisplayedTexts();
  assertMatchesServerIndex(displayedAfterReconnect, "after-reconnect");

  // 3) Full page reload: compare order BEFORE vs AFTER reload and against server index
  const orderBeforeReload = displayedAfterReconnect.slice();
  await page.reload();
  await login();
  const histAfterReload = page.waitForResponse(r => new URL(r.url()).searchParams.get("dock") === "history");
  await page.locator("#dock-toggle").click();
  await (await histAfterReload).finished();
  await page.locator("#dock-messages").getByText("PR #1430 머지 확인 완료", { exact: false }).waitFor();

  // Since serverEntries now has 10 items (3 Q/A = 6 + 4 case events = 10), first page loads all 10
  const displayedAfterReload = await readDisplayedTexts();
  assertMatchesServerIndex(displayedAfterReload, "after-reload");
  assert.equal(displayedAfterReload.length, orderBeforeReload.length, "reload count must match pre-reload count");
  for (let i = 0; i < serverEntries.length; i++) {
    assert.ok(
      orderBeforeReload[i].includes(serverEntries[i].text) && displayedAfterReload[i].includes(serverEntries[i].text),
      `[${viewport.width}px] pre-reload and post-reload item ${i} must match server index "${serverEntries[i].text}"`
    );
  }

  assert.deepEqual(errors, [], `[${viewport.width}px] unexpected pageerror: ${JSON.stringify(errors)}`);
  await page.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    await runScenario(browser, { width: 1440, height: 900 });
    await runScenario(browser, { width: 390, height: 844 });
    console.log("PASS CASE-NERV-1431 browser E2E: dock-open continuous, out-of-order /ask vs history race, reconnect, reload before/after vs server index (1440px & 390px)");
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
