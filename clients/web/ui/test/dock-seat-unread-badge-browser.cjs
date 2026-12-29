"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const consoleDir = path.resolve(__dirname, "../build/console");
const artifactDir = process.env.ARTIFACT_DIR || "";
const origin = "http://127.0.0.1:4248";

async function runScenario(browser, { name, viewport, theme, screenshotName }) {
  const context = await browser.newContext({ locale: "ko-KR", viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  await page.addInitScript((initialTheme) => {
    localStorage.setItem("nerv.theme", initialTheme);
    localStorage.setItem("nerv.lang", "ko");
  }, theme);

  const seats = [
    { seat_id: "seat-alpha", name: "UI/UX", display_name: "UI/UX", role: "UI/UX", zone: "secure" },
    { seat_id: "seat-beta", name: "코어 시스템", display_name: "코어 시스템", role: "Core", zone: "secure" },
    { seat_id: "seat-gamma", name: "Release QA", display_name: "Release QA", role: "QA", zone: "secure" }
  ];

  const inquiriesBySeat = {
    "seat-alpha": [],
    "seat-beta": [],
    "seat-gamma": []
  };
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
    if (u.pathname === "/api/stream/ticket") return send({ ticket: "tok-1148" });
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
          { id: "inbox", path: "/inbox", title: "결정 수신함" }
        ]
      });
    }
    if (u.pathname === "/api/workspaces") {
      return send({ active: "nerv", workspaces: [{ id: "nerv", name: "NERV" }] });
    }
    if (u.pathname === "/api/dashboard") {
      return send({
        at: new Date().toISOString(),
        flow: { active: 0, review: 0, blocked: 0, done: 0 },
        actions: [],
        releases: { deployed: [], pipeline: [] },
        companion_workloads: []
      });
    }
    if (u.pathname === "/api/inbox") {
      return send({ pending: [], handoffs: [], org_proposals: [] });
    }
    if (u.pathname === "/api/seats") {
      return send({
        seats,
        preferred_sessions: {
          "seat-alpha": "sess-alpha",
          "seat-beta": "sess-beta",
          "seat-gamma": "sess-gamma"
        },
        inquiries: inquiriesBySeat,
        active_runs: []
      });
    }
    if (u.pathname.startsWith("/api/")) return send({});

    let rel = u.pathname === "/" || u.pathname === "/dashboard" || u.pathname === "/inbox"
      ? "index.html"
      : u.pathname.replace(/^\/+/, "");
    let filePath = path.join(consoleDir, rel);
    if (!fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(consoleDir, "index.html");
    }
    const ext = path.extname(filePath).toLowerCase();
    const contentType = {
      ".html": "text/html; charset=utf-8",
      ".js": "application/javascript; charset=utf-8",
      ".css": "text/css; charset=utf-8",
      ".json": "application/json; charset=utf-8",
      ".svg": "image/svg+xml"
    }[ext] || "application/octet-stream";
    return route.fulfill({ status: 200, contentType, body: fs.readFileSync(filePath) });
  });

  await page.goto(`${origin}/dashboard`, { waitUntil: "domcontentloaded" });
  const tokenInput = page.locator("#token input");
  if (await tokenInput.isVisible({ timeout: 2000 }).catch(() => false)) {
    await tokenInput.fill("dev-token");
    await tokenInput.press("Enter");
  }
  await page.waitForSelector("#workspace:not([hidden])", { timeout: 15000 });
  await page.waitForSelector("#dock-toggle");
  await page.waitForFunction(() => {
    const sel = document.getElementById("dock-seat");
    return sel && sel.querySelectorAll("md-select-option").length === 3;
  });

  // Push incremental completed messages to seat-beta (2) and seat-gamma (1) while dock is collapsed
  const nowIso = new Date().toISOString();
  inquiriesBySeat["seat-beta"].push(
    {
      inquiry_id: "inq-beta-1",
      seat_id: "seat-beta",
      session_id: "sess-beta",
      status: "completed",
      question: "백엔드 상태 확인",
      answer: "정상 가동 중입니다.",
      completed_at: nowIso
    },
    {
      inquiry_id: "inq-beta-2",
      seat_id: "seat-beta",
      session_id: "sess-beta",
      status: "completed",
      question: "빌드 결과 알려줘",
      answer: "테스트 모두 통과했습니다.",
      completed_at: nowIso
    }
  );
  inquiriesBySeat["seat-gamma"].push({
    inquiry_id: "inq-gamma-1",
    seat_id: "seat-gamma",
    session_id: "sess-gamma",
    status: "completed",
    question: "QA 스모크 결과",
    answer: "이상 없습니다.",
    completed_at: nowIso
  });

  // Trigger incremental dock refresh via WebSocket stream event
  await page.waitForFunction(() => true);
  assert.ok(socket, `${name}: WebSocket connection should be established`);
  socket.send(JSON.stringify({ type: "seat.updated", zone: "secure", seat_id: "seat-beta" }));

  // Verify #dock-badge shows total unread 3 while collapsed
  await page.waitForFunction(() => {
    const b = document.getElementById("dock-badge");
    return b && !b.hidden && b.textContent.trim() === "3";
  });

  // Open dock (active seat is seat-alpha with 0 unread -> total stays 3)
  await page.locator("#dock-toggle").click();
  await page.waitForFunction(() => {
    const drawer = document.getElementById("dock-drawer");
    return drawer && !drawer.hidden;
  });

  // Verify trigger hint and per-option badges before opening dropdown
  const preOpenState = await page.evaluate(() => {
    const sel = document.getElementById("dock-seat");
    const badge = document.getElementById("dock-badge");
    const opts = Array.from(sel.querySelectorAll("md-select-option")).map((o) => ({
      value: o.getAttribute("value"),
      displayText: o.getAttribute("display-text"),
      badge: o.querySelector(".dock-seat-unread-badge")?.textContent?.trim() || "",
      ariaLabel: o.getAttribute("aria-label") || ""
    }));
    return {
      totalBadge: badge.hidden ? "" : badge.textContent.trim(),
      hasUnreadOthers: sel.classList.contains("has-unread-others"),
      dataOtherUnread: sel.getAttribute("data-other-unread") || "",
      selDisplayText: sel.displayText || "",
      opts
    };
  });

  assert.equal(preOpenState.totalBadge, "3", `${name}: #dock-badge must remain 3 on seat-alpha`);
  assert.equal(preOpenState.hasUnreadOthers, true, `${name}: #dock-seat must have .has-unread-others`);
  assert.equal(preOpenState.dataOtherUnread, "3", `${name}: #dock-seat data-other-unread must be 3`);
  assert.equal(preOpenState.selDisplayText, "UI/UX", `${name}: selected displayText must be pure UI/UX`);
  assert.deepEqual(
    preOpenState.opts.map((o) => [o.value, o.badge]),
    [["seat-alpha", ""], ["seat-beta", "2"], ["seat-gamma", "1"]],
    `${name}: per-seat unread badges must match`
  );

  // Open #dock-seat dropdown and verify visible badge boxes
  await page.locator("#dock-seat").click();
  await page.waitForFunction(() => {
    const sel = document.getElementById("dock-seat");
    return sel && sel.open === true;
  });
  await page.waitForTimeout(280);

  const openMetrics = await page.evaluate(() => {
    const sel = document.getElementById("dock-seat");
    const betaOpt = sel.querySelector('md-select-option[value="seat-beta"]');
    const betaBadge = betaOpt?.querySelector(".dock-seat-unread-badge");
    const gammaOpt = sel.querySelector('md-select-option[value="seat-gamma"]');
    const gammaBadge = gammaOpt?.querySelector(".dock-seat-unread-badge");
    const rBeta = betaBadge?.getBoundingClientRect();
    const rGamma = gammaBadge?.getBoundingClientRect();
    const cs = betaBadge ? getComputedStyle(betaBadge) : null;
    return {
      betaBox: rBeta ? { w: Math.round(rBeta.width), h: Math.round(rBeta.height) } : null,
      gammaBox: rGamma ? { w: Math.round(rGamma.width), h: Math.round(rGamma.height) } : null,
      bg: cs?.backgroundColor || "",
      fg: cs?.color || ""
    };
  });
  assert.ok(openMetrics.betaBox && openMetrics.betaBox.w >= 18 && openMetrics.betaBox.h >= 18, `${name}: beta badge must be visibly rendered (${JSON.stringify(openMetrics.betaBox)})`);
  assert.ok(openMetrics.gammaBox && openMetrics.gammaBox.w >= 18 && openMetrics.gammaBox.h >= 18, `${name}: gamma badge must be visibly rendered (${JSON.stringify(openMetrics.gammaBox)})`);
  assert.notEqual(openMetrics.bg, openMetrics.fg, `${name}: badge bg and fg colors must contrast`);

  if (artifactDir && screenshotName) {
    fs.mkdirSync(artifactDir, { recursive: true });
    await page.screenshot({ path: path.join(artifactDir, screenshotName) });
  }

  // Click seat-beta -> badge clears, total drops to 1, displayText is pure "코어 시스템"
  await page.locator('#dock-seat md-select-option[value="seat-beta"]').click();
  await page.waitForFunction(() => {
    const b = document.getElementById("dock-badge");
    const sel = document.getElementById("dock-seat");
    return b && !b.hidden && b.textContent.trim() === "1" && sel.value === "seat-beta";
  });

  const afterBeta = await page.evaluate(() => {
    const sel = document.getElementById("dock-seat");
    const labelInShadow = sel.shadowRoot?.querySelector("#label")?.textContent?.trim() || "";
    return {
      displayText: sel.displayText || "",
      labelInShadow,
      betaBadge: sel.querySelector('md-select-option[value="seat-beta"] .dock-seat-unread-badge')?.textContent || "",
      gammaBadge: sel.querySelector('md-select-option[value="seat-gamma"] .dock-seat-unread-badge')?.textContent || "",
      otherUnread: sel.getAttribute("data-other-unread") || ""
    };
  });
  assert.equal(afterBeta.displayText, "코어 시스템", `${name}: displayText must not be polluted with badge number`);
  assert.equal(afterBeta.labelInShadow, "코어 시스템", `${name}: visible shadow #label must be pure companion name`);
  assert.equal(afterBeta.betaBadge, "", `${name}: seat-beta badge must clear after selection`);
  assert.equal(afterBeta.gammaBadge, "1", `${name}: seat-gamma badge must remain 1`);
  assert.equal(afterBeta.otherUnread, "1", `${name}: data-other-unread must decrement to 1`);

  // Switch to seat-gamma -> all badges cleared, #dock-badge hidden
  await page.waitForFunction(() => {
    const sel = document.getElementById("dock-seat");
    const menu = sel?.shadowRoot?.querySelector("md-menu");
    return sel && !sel.open && (!menu || !menu.open);
  });
  await page.waitForTimeout(300);
  await page.locator("#dock-seat").click();
  await page.locator('#dock-seat md-select-option[value="seat-gamma"]').waitFor({ state: "visible", timeout: 5000 });
  await page.locator('#dock-seat md-select-option[value="seat-gamma"]').click();
  await page.waitForFunction(() => {
    const b = document.getElementById("dock-badge");
    const sel = document.getElementById("dock-seat");
    return b && b.hidden && sel.value === "seat-gamma";
  });

  const afterGamma = await page.evaluate(() => {
    const sel = document.getElementById("dock-seat");
    return {
      displayText: sel.displayText || "",
      labelInShadow: sel.shadowRoot?.querySelector("#label")?.textContent?.trim() || "",
      remainingBadges: sel.querySelectorAll(".dock-seat-unread-badge").length,
      hasUnreadOthers: sel.classList.contains("has-unread-others")
    };
  });
  assert.equal(afterGamma.displayText, "Release QA", `${name}: gamma displayText must be pure Release QA`);
  assert.equal(afterGamma.labelInShadow, "Release QA", `${name}: visible shadow #label must be pure Release QA`);
  assert.equal(afterGamma.remainingBadges, 0, `${name}: all option badges must be cleared`);
  assert.equal(afterGamma.hasUnreadOthers, false, `${name}: has-unread-others must be cleared`);

  assert.deepEqual(pageErrors, [], `${name}: unexpected pageerror: ${pageErrors.join("; ")}`);
  console.log(`PASS dock-seat-unread-badge (${name})`);
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, {
      name: "desktop-1440-light",
      viewport: { width: 1440, height: 900 },
      theme: "light",
      screenshotName: "dock-1148-desktop-1440-light.png"
    });
    await runScenario(browser, {
      name: "desktop-1440-dark",
      viewport: { width: 1440, height: 900 },
      theme: "dark",
      screenshotName: "dock-1148-desktop-1440-dark.png"
    });
    await runScenario(browser, {
      name: "mobile-390-light",
      viewport: { width: 390, height: 844 },
      theme: "light",
      screenshotName: "dock-1148-mobile-390-light.png"
    });
    await runScenario(browser, {
      name: "mobile-390-dark",
      viewport: { width: 390, height: 844 },
      theme: "dark",
      screenshotName: "dock-1148-mobile-390-dark.png"
    });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
