"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const consoleDir = path.resolve(__dirname, "../build/console");
const origin = "http://127.0.0.1:4250";

async function runScenario(browser, { name, viewport }) {
  const context = await browser.newContext({ locale: "ko-KR", viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  await page.addInitScript(() => {
    localStorage.setItem("nerv.theme", "light");
    localStorage.setItem("nerv.lang", "ko");
  });

  let liveOutputSeq = 1;
  let relPassed = 2;
  let casesFetchCount = 0;
  let releasesFetchCount = 0;
  let socket = null;
  const baseTime = new Date(Date.now() - 60000).toISOString();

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
    if (u.pathname === "/api/stream/ticket") return send({ ticket: "tok-1150" });
    if (u.pathname === "/api/menus") {
      return send({
        zone: "secure",
        role: "admin",
        manager: true,
        can_operate: true,
        workspace: { workspace_id: "ws-nerv", name: "nerv", role: "admin" },
        workspaces: [{ workspace_id: "ws-nerv", name: "nerv" }],
        menus: [
          { id: "dashboard", path: "/dashboard", title: "대시보드" },
          { id: "work", path: "/work", title: "업무" },
          { id: "releases", path: "/releases", title: "릴리즈" }
        ]
      });
    }
    if (u.pathname === "/api/inbox") {
      const decisions = [];
      for (let i = 1; i <= 8; i++) {
        decisions.push({
          decision_id: `DEC-${i}`,
          case_id: `CASE-${100 + i}`,
          kind: "case_propose",
          headline: `승인 대기 작업 #${i} — 스크롤 테스트용 상세 설명입니다`,
          reason: `대시보드 스크롤 안정성 검증을 위한 승인 사유 항목 ${i}`,
          zone: "secure",
          workspace_id: "ws-nerv",
          requested_at: baseTime
        });
      }
      return send({ items: decisions, pending: decisions });
    }
    if (u.pathname === "/api/cases") {
      casesFetchCount++;
      return send({
        cases: [{
          case_id: "CASE-101",
          goal: "실시간 출력 중 케이스",
          state: "cell_running",
          zone: "secure",
          workspace_id: "ws-nerv",
          assigned_seat: "ui-ux",
          created_at: baseTime,
          updated_at: new Date().toISOString(),
          active_runs: [{
            run_id: "RUN-1",
            case_id: "CASE-101",
            seat_id: "ui-ux",
            started_at: baseTime,
            updated_at: new Date().toISOString(),
            latest_output: `streaming output chunk #${liveOutputSeq}`
          }]
        }],
        seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX" } }
      });
    }
    if (u.pathname === "/api/routines/runs") {
      return send({ runs: [], routines: [], seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX" } } });
    }
    if (u.pathname === "/api/releases") {
      releasesFetchCount++;
      const mkRel = (idx, version, passed) => ({
        release: {
          release_id: `REL-${idx}`,
          version,
          state: "testing",
          deployment: { candidate_sha: `abcdef0${idx}1234` },
          stage_upstreams: { prod: ["staging"] },
          stage_states: { staging: "testing", prod: "pending" }
        },
        blocking_upstreams: { prod: "staging" },
        readiness: { milestones_total: 4, milestones_passed: passed, blockers: ["staging"] }
      });
      return send({
        releases: [
          mkRel(1, "v0.10.105", relPassed),
          mkRel(2, "v0.10.106", 1),
          mkRel(3, "v0.10.107", 0),
          mkRel(4, "v0.10.108", 0)
        ]
      });
    }
    if (u.pathname === "/api/agents") {
      return send({
        zone: "secure",
        workspace_id: "ws-nerv",
        agents: [],
        companion_workloads: [
          {
            seat_id: "ui-ux",
            display_name: "UI/UX",
            status: "running",
            delegate: "agy",
            model: "gemini",
            current_work: [{ kind: "case", id: "CASE-101", title: "실시간 출력 중 케이스", status: "running", at: baseTime }],
            recent_work: [],
            upcoming_work: []
          },
          {
            seat_id: "core",
            display_name: "코어 시스템",
            status: "idle",
            delegate: "codex",
            model: "gpt-5",
            current_work: [],
            recent_work: [],
            upcoming_work: []
          }
        ]
      });
    }
    if (u.pathname === "/api/seats") {
      return send({ seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX", zone: "secure" } }, inquiries: {}, active_runs: [] });
    }
    if (u.pathname.startsWith("/api/")) return send({});

    const file = path.join(consoleDir, u.pathname === "/" || u.pathname === "/dashboard" ? "index.html" : u.pathname);
    return route.fulfill({
      path: fs.existsSync(file) && fs.statSync(file).isFile() ? file : path.join(consoleDir, "index.html")
    });
  });

  await page.goto(`${origin}/dashboard`, { waitUntil: "domcontentloaded" });
  const tokenInput = page.locator("#token input");
  if (await tokenInput.isVisible({ timeout: 2500 }).catch(() => false)) {
    await tokenInput.fill("dev-token");
    await tokenInput.press("Enter");
  }
  await page.waitForSelector("#workspace:not([hidden])", { timeout: 15000 });
  await page.waitForSelector(".dash-grid .dash-releases #dash-release-candidates-more", { timeout: 15000 });

  // Open <details>, scroll document and inner lists, and tag live DOM nodes with identity markers
  const beforeScroll = await page.evaluate(() => {
    const fold = document.getElementById("dash-release-candidates-more");
    fold.open = true;

    const actionsList = document.querySelector(".dash-actions-list");
    const relBody = document.querySelector(".dash-releases-body");
    if (actionsList) actionsList.scrollTop = Math.min(120, Math.max(0, actionsList.scrollHeight - actionsList.clientHeight));
    if (relBody) relBody.scrollTop = Math.min(90, Math.max(0, relBody.scrollHeight - relBody.clientHeight));

    const maxWinY = Math.max(0, document.documentElement.scrollHeight - window.innerHeight);
    const targetWinY = Math.min(220, maxWinY);
    window.scrollTo(0, targetWinY);

    const mark = (sel) => {
      const el = document.querySelector(sel);
      if (el) el.__keep1150 = true;
      return Boolean(el);
    };
    mark(".dash-top");
    mark("#dash-sync");
    mark(".dash-grid");
    mark(".dash-flow");
    mark(".dash-actions");
    mark(".dash-releases");

    return {
      winY: window.scrollY,
      actionsScrollTop: actionsList ? actionsList.scrollTop : 0,
      relScrollTop: relBody ? relBody.scrollTop : 0
    };
  });

  // 1) Volatile-only update (data.at + latest_output + updated_at only) -> 0 DOM recreation & 0px scroll movement
  liveOutputSeq = 2;
  const fetchesBeforeVolatile = casesFetchCount;
  await page.evaluate(() => document.querySelector(".dash-refresh-btn")?.onclick?.());
  await page.waitForFunction(() => true);
  for (let i = 0; i < 40 && casesFetchCount <= fetchesBeforeVolatile; i++) {
    await page.waitForTimeout(50);
  }
  assert.ok(casesFetchCount > fetchesBeforeVolatile, `${name}: volatile refresh must have fetched /api/cases`);
  await page.waitForTimeout(300);

  const afterVolatile = await page.evaluate(() => ({
    topKept: Boolean(document.querySelector(".dash-top")?.__keep1150),
    syncKept: Boolean(document.querySelector("#dash-sync")?.__keep1150),
    gridKept: Boolean(document.querySelector(".dash-grid")?.__keep1150),
    flowKept: Boolean(document.querySelector(".dash-flow")?.__keep1150),
    actionsKept: Boolean(document.querySelector(".dash-actions")?.__keep1150),
    releasesKept: Boolean(document.querySelector(".dash-releases")?.__keep1150),
    foldOpen: Boolean(document.getElementById("dash-release-candidates-more")?.open),
    winY: window.scrollY,
    actionsScrollTop: document.querySelector(".dash-actions-list")?.scrollTop || 0,
    relScrollTop: document.querySelector(".dash-releases-body")?.scrollTop || 0
  }));

  assert.equal(afterVolatile.topKept, true, `${name}: .dash-top must not be recreated on volatile refresh`);
  assert.equal(afterVolatile.syncKept, true, `${name}: #dash-sync must be patched in-place`);
  assert.equal(afterVolatile.gridKept, true, `${name}: .dash-grid must not be recreated`);
  assert.equal(afterVolatile.flowKept, true, `${name}: .dash-flow must not be recreated`);
  assert.equal(afterVolatile.actionsKept, true, `${name}: .dash-actions must not be recreated`);
  assert.equal(afterVolatile.releasesKept, true, `${name}: .dash-releases must not be recreated`);
  assert.equal(afterVolatile.foldOpen, true, `${name}: <details> must remain open`);
  assert.equal(Math.abs(afterVolatile.winY - beforeScroll.winY), 0, `${name}: window.scrollY must move 0px (${beforeScroll.winY} -> ${afterVolatile.winY})`);
  assert.equal(Math.abs(afterVolatile.actionsScrollTop - beforeScroll.actionsScrollTop), 0, `${name}: .dash-actions-list scrollTop must move 0px`);
  assert.equal(Math.abs(afterVolatile.relScrollTop - beforeScroll.relScrollTop), 0, `${name}: .dash-releases-body scrollTop must move 0px`);

  // 2) Release-only change -> ONLY .dash-releases updates; .dash-flow & .dash-actions stay untouched, <details> & scroll stay preserved
  relPassed = 4;
  const relFetchesBefore = releasesFetchCount;
  await page.evaluate(() => document.querySelector(".dash-refresh-btn")?.onclick?.());
  await page.waitForFunction(() => {
    const text = document.querySelector(".dash-releases")?.textContent || "";
    return text.includes("4 / 4");
  }, { timeout: 10000 });
  assert.ok(releasesFetchCount > relFetchesBefore, `${name}: release refresh must have fetched /api/releases`);

  const afterReleaseChange = await page.evaluate(() => ({
    topKept: Boolean(document.querySelector(".dash-top")?.__keep1150),
    gridKept: Boolean(document.querySelector(".dash-grid")?.__keep1150),
    flowKept: Boolean(document.querySelector(".dash-flow")?.__keep1150),
    actionsKept: Boolean(document.querySelector(".dash-actions")?.__keep1150),
    foldOpen: Boolean(document.getElementById("dash-release-candidates-more")?.open),
    winY: window.scrollY,
    actionsScrollTop: document.querySelector(".dash-actions-list")?.scrollTop || 0,
    relScrollTop: document.querySelector(".dash-releases-body")?.scrollTop || 0
  }));

  assert.equal(afterReleaseChange.topKept, true, `${name}: .dash-top must stay mounted on release change`);
  assert.equal(afterReleaseChange.gridKept, true, `${name}: .dash-grid must stay mounted on release change`);
  assert.equal(afterReleaseChange.flowKept, true, `${name}: .dash-flow must not be recreated on release-only change`);
  assert.equal(afterReleaseChange.actionsKept, true, `${name}: .dash-actions must not be recreated on release-only change`);
  assert.equal(afterReleaseChange.foldOpen, true, `${name}: <details> open state must survive release section update`);
  assert.ok(Math.abs(afterReleaseChange.winY - beforeScroll.winY) <= 2, `${name}: window.scrollY must stay preserved (${beforeScroll.winY} -> ${afterReleaseChange.winY})`);
  assert.equal(Math.abs(afterReleaseChange.actionsScrollTop - beforeScroll.actionsScrollTop), 0, `${name}: .dash-actions-list scrollTop must stay preserved`);
  assert.ok(Math.abs(afterReleaseChange.relScrollTop - beforeScroll.relScrollTop) <= 2, `${name}: .dash-releases-body scrollTop must stay preserved`);

  assert.deepEqual(pageErrors, [], `${name}: unexpected pageerror: ${pageErrors.join("; ")}`);
  console.log(`PASS dashboard-scroll-stability (${name}, winY=${beforeScroll.winY}, actionsScroll=${beforeScroll.actionsScrollTop}, relScroll=${beforeScroll.relScrollTop})`);
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, { name: "desktop-1440", viewport: { width: 1440, height: 900 } });
    await runScenario(browser, { name: "mobile-390", viewport: { width: 390, height: 844 } });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
