"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const consoleDir = path.resolve(__dirname, "../build/console");
const artifactDir = process.env.ARTIFACT_DIR || "";
const origin = "http://127.0.0.1:4234";

async function runScenario(browser, { name, viewport, screenshotPrefix }) {
  const context = await browser.newContext({ locale: "ko-KR", viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  const seatId = "seat-ui";
  const runBase = {
    run_id: "run-1134",
    seat_id: seatId,
    session_id: "default",
    case_id: "CASE-NERV-1134",
    started_at: new Date().toISOString(),
    updated_at: new Date().toISOString()
  };

  const phase1Output = [
    "[tool:start] read_file#c1 {\"path\":\"dock.js\"}",
    "[subagent:start] QA Reviewer | inspecting spinner"
  ].join("\n");

  let activeRuns = [{ ...runBase, latest_output: phase1Output }];
  let inquiries = [
    {
      inquiry_id: "inq-interrupted-1134",
      seat_id: seatId,
      session_id: "default",
      status: "interrupted",
      question: "이전 중단 턴",
      answer: "서버 재시작으로 중단되었습니다.",
      stream_blocks: [
        { kind: "tool", items: [{ name: "read_file", callId: "int-1", status: "running", failed: false }] },
        { kind: "subagent", status: "running", role: "Interrupted Worker", detail: "halted" }
      ],
      asked_at: new Date(Date.now() - 120000).toISOString()
    },
    {
      inquiry_id: "inq-error-1134",
      seat_id: seatId,
      session_id: "default",
      status: "error",
      error: "upstream timeout",
      question: "이전 오류 턴",
      answer: "upstream timeout",
      tool_calls: ["[tool:start] run_command#err-1 {\"cmd\":\"check\"}"],
      asked_at: new Date(Date.now() - 60000).toISOString()
    },
    {
      inquiry_id: "case_run-1134",
      ...runBase,
      status: "running",
      question: "스피너 상태를 점검해줘",
      answer: phase1Output
    }
  ];
  let interruptCalled = 0;
  let socket = null;

  await page.routeWebSocket("**/api/stream?*", (ws) => {
    ws.onMessage(() => {
      socket = ws;
      ws.send(JSON.stringify({ type: "stream.ready", zone: "secure", cursors: {} }));
    });
  });

  await page.route("**/*", async (route) => {
    const req = route.request();
    const u = new URL(req.url());
    if (u.origin !== origin) return route.abort();
    const send = (json, status = 200) => route.fulfill({ status, json });
    if (u.pathname === "/auth/options") return send({});
    if (u.pathname === "/api/stream/ticket") return send({ ticket: "tok-1134" });
    if (u.pathname === "/api/menus") {
      return send({
        zone: "secure",
        role: "admin",
        manager: true,
        can_operate: true,
        workspace: { workspace_id: "ws-nerv", name: "nerv", role: "admin" },
        workspaces: [{ workspace_id: "ws-nerv", name: "nerv" }],
        menus: [{ id: "dashboard", title: "대시보드", path: "/dashboard" }]
      });
    }
    if (u.pathname === "/api/seats") {
      return send({
        zone: "secure",
        seats: {
          [seatId]: {
            seat_id: seatId,
            name: "UI/UX",
            display_name: "UI/UX",
            role: "UI/UX",
            zone: "secure",
            status: "running"
          }
        },
        inquiries: { [seatId]: inquiries },
        preferred_sessions: { [seatId]: "default" },
        active_runs: activeRuns
      });
    }
    if (u.pathname.startsWith("/api/runs/") && u.pathname.endsWith("/interrupt")) {
      interruptCalled++;
      activeRuns = [];
      return send({ interrupted_count: 1 });
    }
    if (u.pathname.startsWith("/api/")) {
      return send({ zone: "secure", cases: [], items: [], decisions: [], releases: [], projects: [], seats: [], companion_workloads: [] });
    }
    const file = path.join(consoleDir, u.pathname === "/" ? "index.html" : u.pathname);
    return route.fulfill({
      path: fs.existsSync(file) && fs.statSync(file).isFile() ? file : path.join(consoleDir, "index.html")
    });
  });

  try {
    await page.goto(`${origin}/dashboard`, { waitUntil: "domcontentloaded" });
    const tokenInput = page.locator("#token input");
    if (await tokenInput.isVisible({ timeout: 2000 }).catch(() => false)) {
      await tokenInput.fill("dev-token");
      await tokenInput.press("Enter");
    }
    await page.waitForSelector("#workspace:not([hidden])", { timeout: 15000 });

    // Open agent dock
    await page.waitForFunction(() => document.querySelectorAll("#dock-seat md-select-option").length > 0, { timeout: 10000 });
    await page.evaluate(() => {
      if (document.querySelector("#dock-drawer")?.hidden) document.querySelector("#dock-toggle")?.click();
    });
    await page.waitForSelector("#dock-drawer:not([hidden])", { timeout: 10000 });

    // Phase 0: Persisted interrupted & error messages must have 0 spinners and show cancelled state
    const persistedSpinners = await page.locator("#dock-messages .dock-msg:not(.pending) .dock-activity-spinner").count();
    assert.equal(persistedSpinners, 0, `[${name}] interrupted/error persisted messages must have 0 spinners, got ${persistedSpinners}`);
    const persistedCancelledGroups = await page.locator("#dock-messages .dock-msg:not(.pending) .dock-activity-group[data-status='cancelled']").count();
    assert.ok(persistedCancelledGroups >= 2, `[${name}] expected >=2 cancelled activity groups for interrupted+error messages, got ${persistedCancelledGroups}`);

    // Phase 1: Live running tool + running subagent show spinners
    await page.waitForSelector("#dock-messages .dock-activity-group[data-status='running']", { timeout: 10000 });
    await page.waitForTimeout(550); // allow initial stream.ready sync
    const liveSpinners = await page.locator("#dock-messages .dock-activity-spinner").count();
    assert.ok(liveSpinners >= 2, `[${name}] expected >=2 spinners while running, got ${liveSpinners}`);

    if (artifactDir && screenshotPrefix) {
      await page.screenshot({ path: path.join(artifactDir, `${screenshotPrefix}-running.png`), fullPage: false });
    }

    // Phase 2: Tool done across thinking block (callId mismatch fallback) + subagent done + missing done closed by answer text
    const completedOutput = [
      "[tool:start] read_file#c1 {\"path\":\"dock.js\"}",
      "[thinking] checking subagent result",
      "[tool:done] read_file#c-mismatch => ok",
      "[subagent:start] QA Reviewer | inspecting spinner",
      "[subagent:done] QA Reviewer | all clear",
      "[tool:start] search_code#c2 {\"q\":\"missing_done\"}",
      "최종 점검 결과를 정리했습니다."
    ].join("\n");
    const phase2Ts = new Date(Date.now() + 2000).toISOString();
    activeRuns = [{ ...runBase, updated_at: phase2Ts, latest_output: completedOutput }];
    assert.ok(socket, `[${name}] expected WebSocket stream to be connected`);
    socket.send(JSON.stringify({
      type: "stream.output",
      zone: "secure",
      tails: [{ ...runBase, updated_at: phase2Ts, latest_output: completedOutput }]
    }));

    await page.waitForSelector("#dock-messages .dock-activity-group[data-status='done']", { timeout: 10000 });
    const afterTextSpinners = await page.locator("#dock-messages .dock-activity-spinner").count();
    assert.equal(afterTextSpinners, 0, `[${name}] expected 0 spinners after answer text began, got ${afterTextSpinners}`);
    const subagentRows = await page.locator("#dock-messages .dock-msg.pending .dock-subagent-row").count();
    assert.equal(subagentRows, 1, `[${name}] expected 1 merged subagent row in pending message, got ${subagentRows}`);
    const subagentDone = await page.locator("#dock-messages .dock-msg.pending .dock-subagent-row.is-done").count();
    assert.equal(subagentDone, 1, `[${name}] expected pending subagent row to be is-done`);

    // Phase 3: Running tool + subagent again, then click Stop -> immediately 0 spinners and cancelled state
    const cancelRunOutput = [
      "[tool:start] run_command#c3 {\"cmd\":\"long-job\"}",
      "[subagent:start] Build Agent | compiling"
    ].join("\n");
    const phase3Ts = new Date(Date.now() + 4000).toISOString();
    activeRuns = [{ ...runBase, updated_at: phase3Ts, latest_output: cancelRunOutput }];
    socket.send(JSON.stringify({
      type: "stream.output",
      zone: "secure",
      tails: [{ ...runBase, updated_at: phase3Ts, latest_output: cancelRunOutput }]
    }));

    await page.waitForSelector("#dock-messages .dock-msg.pending .dock-activity-group[data-status='running']", { timeout: 10000 });
    const stopBtn = page.locator("#dock-messages .dock-msg.pending .dock-stop-btn, #dock-stop").first();
    await stopBtn.click();
    const confirmStop = page.locator("#stop-turn-confirm");
    if (await confirmStop.isVisible({ timeout: 2000 }).catch(() => false)) {
      await confirmStop.click();
    }
    await page.waitForSelector("#dock-messages .dock-msg.pending .dock-activity-group[data-status='cancelled'], #dock-messages .dock-msg.cancelled .dock-activity-group[data-status='cancelled']", { timeout: 10000 });

    const afterCancelSpinners = await page.locator("#dock-messages .dock-activity-spinner").count();
    assert.equal(afterCancelSpinners, 0, `[${name}] expected 0 spinners immediately after stop click, got ${afterCancelSpinners}`);
    const cancelledMarkers = await page.locator("#dock-messages .dock-mk.cancelled").count();
    assert.ok(cancelledMarkers >= 2, `[${name}] expected >=2 cancelled markers (group + tool), got ${cancelledMarkers}`);
    const cancelledSubagent = await page.locator("#dock-messages .dock-subagent-row.is-cancelled").count();
    assert.ok(cancelledSubagent >= 1, `[${name}] expected >=1 subagent row to be is-cancelled`);
    assert.ok(interruptCalled >= 1, `[${name}] expected interrupt endpoint to be called`);

    if (artifactDir && screenshotPrefix) {
      await page.screenshot({ path: path.join(artifactDir, `${screenshotPrefix}-cancelled.png`), fullPage: false });
    }

    assert.deepEqual(pageErrors, [], `[${name}] unexpected pageerrors: ${pageErrors.join("; ")}`);
    console.log(`PASS [${name}] liveSpinners=${liveSpinners} afterTextSpinners=${afterTextSpinners} afterCancelSpinners=${afterCancelSpinners} cancelledMarkers=${cancelledMarkers}`);
  } finally {
    await context.close();
  }
}

(async () => {
  assert.ok(fs.existsSync(path.join(consoleDir, "index.html")), "build/console not found — run ./gradlew assembleConsole first");
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, {
      name: "desktop-1440",
      viewport: { width: 1440, height: 900 },
      screenshotPrefix: "dock-1134-desktop"
    });
    await runScenario(browser, {
      name: "mobile-390",
      viewport: { width: 390, height: 844 },
      screenshotPrefix: "dock-1134-mobile"
    });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
