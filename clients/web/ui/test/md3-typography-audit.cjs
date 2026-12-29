"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const ORIGIN = "http://127.0.0.1:19295";
const ROOT = path.resolve(__dirname, "../build/console");
const MODE = process.env.MODE || "after";
const ARTIFACT_DIR = process.env.ARTIFACT_DIR || "";

function mockRoutes(page) {
  const stamp = "2026-12-29T00:10:00Z";
  return Promise.all([
    page.routeWebSocket("**/api/stream?*", socket => socket.onMessage(() => {})),
    page.route("**/*", async route => {
      const url = new URL(route.request().url());
      if (url.origin !== ORIGIN) return route.abort();
      const send = json => route.fulfill({ json });
      switch (url.pathname) {
        case "/auth/options": return send({});
        case "/api/stream/ticket": return send({ ticket: "mock" });
        case "/api/menus": return send({
          zone: "secure",
          workspace: { workspace_id: "nerv", name: "Nerv", role: "admin" },
          workspaces: [{ workspace_id: "nerv", name: "Nerv" }],
          can_manage: true,
          can_operate: true,
          menus: [
            { id: "dashboard", title: "대시보드", path: "/dashboard" },
            { id: "inbox", title: "결정 수신함", path: "/inbox" },
            { id: "cases", title: "업무", path: "/work" },
            { id: "releases", title: "릴리즈", path: "/releases" },
            { id: "seats", title: "컴패니언", path: "/companions" },
            { id: "agents", title: "런타임", path: "/agents" }
          ]
        });
        case "/api/inbox": return send({
          items: [{ case_id: "CASE-101", decision_id: "DEC-1", kind: "review", headline: "배포 승인 요청", zone: "secure", requested_at: stamp }]
        });
        case "/api/cases": return send({
          cases: [{
            case_id: "CASE-101", goal: "MD3 타이포그래피 정렬 검증", state: "cell_running", zone: "secure", workspace_id: "nerv", assigned_seat: "ui-ux",
            active_runs: [{ run_id: "RUN-1", case_id: "CASE-101", seat_id: "ui-ux", updated_at: stamp }]
          }],
          seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX" } }
        });
        case "/api/routines/runs": return send({
          runs: [{ run_id: "RRUN-1", routine_id: "RT-1", seat_id: "ui-ux", status: "succeeded", started_at: stamp, finished_at: stamp }],
          routines: [{ id: "RT-1", title: "일일 점검", enabled: true, seat_id: "ui-ux", next_run_at: stamp }],
          seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX" } }
        });
        case "/api/releases": return send({
          releases: [{
            release: {
              release_id: "REL-105", version: "v0.10.105", state: "testing",
              deployment: { candidate_sha: "7f9630a1" },
              stage_upstreams: { prod: ["staging"] },
              stage_states: { staging: "testing", prod: "pending" }
            },
            blocking_upstreams: { prod: "staging" },
            readiness: { milestones_total: 4, milestones_passed: 3, blockers: ["staging"] }
          }]
        });
        case "/api/agents": return send({
          zone: "secure", workspace_id: "nerv", agents: [],
          companion_workloads: [{
            seat_id: "ui-ux", display_name: "UI/UX", status: "running", delegate: "agy", model: "gemini",
            cases_count_7d: 5, routines_count_7d: 2, active_minutes_7d: 40,
            current_work: [{ kind: "case", id: "CASE-101", title: "MD3 타이포그래피 정렬 검증", status: "running", at: stamp }],
            recent_work: [], upcoming_work: []
          }]
        });
        case "/api/seats": return send({
          seats: { "ui-ux": { seat_id: "ui-ux", display_name: "UI/UX", delegate: "agy", model: "gemini", zone: "secure", instructions: "MD3 가이드 준수" } }
        });
      }
      if (url.pathname.startsWith("/api/")) return send({});
      const filePath = path.join(ROOT, url.pathname === "/" ? "index.html" : url.pathname);
      if (fs.existsSync(filePath) && fs.statSync(filePath).isFile()) return route.fulfill({ path: filePath });
      return route.fulfill({ path: path.join(ROOT, "index.html") });
    })
  ]);
}

async function auditCase(browser, { width, height, theme, lang, screenPath, tag }) {
  const page = await browser.newPage({ viewport: { width, height }, hasTouch: width <= 480, colorScheme: theme, reducedMotion: "reduce" });
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  await page.addInitScript(({ theme, lang }) => {
    localStorage.setItem("nerv.theme", theme);
    localStorage.setItem("nerv.lang", lang);
  }, { theme, lang });
  await mockRoutes(page);

  await page.goto(ORIGIN + screenPath);
  if (await page.locator("#token input").isVisible()) {
    await page.locator("#token input").fill("test-token");
    await page.locator("#token input").press("Enter");
  }
  await page.locator("#workspace:not([hidden])").waitFor();
  await page.waitForTimeout(300);

  const metrics = await page.evaluate(() => {
    const pick = sel => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const cs = getComputedStyle(el);
      return { fontFamily: cs.fontFamily, fontSize: cs.fontSize, fontWeight: cs.fontWeight, textTransform: cs.textTransform, lineHeight: cs.lineHeight };
    };
    return {
      h1: pick("#heading"),
      body: pick("body"),
      small: pick("#nerv-view small:not(.work-cell-id)"),
      code: pick("#nerv-view code, #nerv-view .work-cell-id"),
      overflowX: document.documentElement.scrollWidth - document.documentElement.clientWidth
    };
  });

  if (ARTIFACT_DIR) {
    const shotPath = path.join(ARTIFACT_DIR, `typo-1160-${MODE}-${tag}.png`);
    await page.screenshot({ path: shotPath, fullPage: false });
  }
  console.log(`[${MODE} ${tag}]`, JSON.stringify(metrics));

  if (MODE === "after") {
    assert.ok(metrics.h1, `${tag}: #heading must exist`);
    assert.doesNotMatch(metrics.h1.fontFamily, /Mincho|Myungjo|Batang|Times|(?<!sans-)serif/i, `${tag}: h1 must use MD3 sans-serif, got ${metrics.h1.fontFamily}`);
    assert.ok(Number(metrics.h1.fontWeight) <= 500, `${tag}: h1 weight should follow MD3 Headline (<=500), got ${metrics.h1.fontWeight}`);
    if (metrics.small) {
      assert.doesNotMatch(metrics.small.fontFamily, /monospace|Menlo|Consolas/i, `${tag}: small must use MD3 sans-serif, got ${metrics.small.fontFamily}`);
      assert.notEqual(metrics.small.textTransform, "uppercase", `${tag}: small must not force uppercase`);
    }
    if (metrics.code) {
      assert.match(metrics.code.fontFamily, /monospace|Menlo|Consolas/i, `${tag}: code must remain monospace, got ${metrics.code.fontFamily}`);
    }
    assert.ok(metrics.overflowX <= 2, `${tag}: horizontal overflow detected (${metrics.overflowX}px)`);
    assert.deepEqual(errors, [], `${tag}: unexpected pageerrors: ${errors.join("; ")}`);
  }
  await page.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const cases = [
      { width: 1440, height: 900, theme: "light", lang: "ko", screenPath: "/dashboard", tag: "dash-1440-light-ko" },
      { width: 1440, height: 900, theme: "dark", lang: "en", screenPath: "/dashboard", tag: "dash-1440-dark-en" },
      { width: 390, height: 844, theme: "light", lang: "ko", screenPath: "/dashboard", tag: "dash-390-light-ko" },
      { width: 1440, height: 900, theme: "light", lang: "ko", screenPath: "/work", tag: "work-1440-light-ko" },
      { width: 390, height: 844, theme: "dark", lang: "ko", screenPath: "/releases", tag: "rel-390-dark-ko" }
    ];
    for (const c of cases) await auditCase(browser, c);
    console.log(`PASS md3-typography-audit (${MODE}, ${cases.length} views)`);
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
