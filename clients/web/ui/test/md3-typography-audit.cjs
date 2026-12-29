"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const ORIGIN = "http://127.0.0.1:19295";
const ROOT = path.resolve(__dirname, "../build/console");
const MODE = process.env.MODE || "after";
const SHOT_PREFIX = process.env.SHOT_PREFIX || "typo-1183";
const ARTIFACT_DIR = process.env.ARTIFACT_DIR || "";
const CSS_OVERRIDE_FILE = process.env.CSS_OVERRIDE_FILE || "";

function mockRoutes(page) {
  const stamp = "2026-12-29T00:10:00Z";
  const cssOverride = CSS_OVERRIDE_FILE && fs.existsSync(CSS_OVERRIDE_FILE)
    ? fs.readFileSync(CSS_OVERRIDE_FILE)
    : null;

  return Promise.all([
    page.routeWebSocket("**/api/stream?*", socket => socket.onMessage(() => {
      socket.send(JSON.stringify({ type: "stream.ready", zone: "secure", cursors: {} }));
    })),
    page.route("**/*", async route => {
      const url = new URL(route.request().url());
      if (url.origin !== ORIGIN) return route.abort();
      const send = json => route.fulfill({ json });

      if (cssOverride && url.pathname === "/console.css") {
        return route.fulfill({ status: 200, contentType: "text/css; charset=utf-8", body: cssOverride });
      }

      switch (url.pathname) {
        case "/auth/options": return send({});
        case "/api/stream/ticket": return send({ ticket: "mock" });
        case "/api/menus": return send({
          zone: "secure",
          role: "admin",
          manager: true,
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
            case_id: "CASE-101",
            goal: "MD3 타이포그래피 정렬 검증 및 한글/영문 줄바꿈 확인",
            state: "cell_running",
            zone: "secure",
            workspace_id: "nerv",
            assigned_seat: "ui-ux",
            created_at: stamp,
            updated_at: stamp,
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
          zone: "secure",
          workspace_id: "nerv",
          agents: [{
            seat_id: "ui-ux",
            display_name: "UI/UX",
            status: "running",
            delegate: "agy",
            model: "gemini-2.5-pro",
            last_heartbeat: stamp
          }],
          companion_workloads: [{
            seat_id: "ui-ux", display_name: "UI/UX", status: "running", delegate: "agy", model: "gemini",
            cases_count_7d: 5, routines_count_7d: 2, active_minutes_7d: 40,
            current_work: [{ kind: "case", id: "CASE-101", title: "MD3 타이포그래피 정렬 검증", status: "running", at: stamp }],
            recent_work: [], upcoming_work: []
          }]
        });
        case "/api/seats": return send({
          seats: {
            "ui-ux": {
              seat_id: "ui-ux",
              name: "UI/UX",
              display_name: "UI/UX",
              delegate: "agy",
              model: "gemini-2.5-pro",
              zone: "secure",
              instructions: "MD3 타이포그래피 가이드를 준수하고 `console.css` 토큰을 일관되게 유지합니다."
            }
          },
          preferred_sessions: { "ui-ux": "sess-1160" },
          inquiries: {
            "ui-ux": [{
              inquiry_id: "inq-1160",
              seat_id: "ui-ux",
              session_id: "sess-1160",
              status: "completed",
              question: "MD3 타이포그래피 적용 결과를 요약해 주세요.",
              answer: "모든 보조 텍스트(`small`)를 산세리프로 전환하고 `code` 식별자만 모노스페이스로 분리했습니다.",
              completed_at: stamp
            }]
          },
          active_runs: []
        });
        case "/api/settings":
        case "/api/workspace/config":
        case "/api/node/config": return send({
          zone: "secure",
          workspace_id: "nerv",
          workspace: { workspace_id: "nerv", name: "Nerv", repos: [{ id: "main", url: "https://example.org/org/repo" }] },
          users: [{ id: "admin", name: "Admin", role: "admin" }],
          version: "v0.10.105",
          peers: []
        });
        case "/api/setup/state":
        case "/api/provision/state": return send({
          initialized: true,
          mode: "standalone",
          zone: "secure",
          harnesses: ["agy", "claude", "codex"]
        });
      }
      if (url.pathname.startsWith("/api/")) return send({});
      const filePath = path.join(ROOT, url.pathname === "/" ? "index.html" : url.pathname);
      if (fs.existsSync(filePath) && fs.statSync(filePath).isFile()) return route.fulfill({ path: filePath });
      return route.fulfill({ path: path.join(ROOT, "index.html") });
    })
  ]);
}

async function auditCase(browser, { width, height, theme, lang, screenPath, tag, openDock = false }) {
  const page = await browser.newPage({
    viewport: { width, height },
    hasTouch: width <= 480,
    colorScheme: theme,
    reducedMotion: "reduce"
  });
  page.setDefaultTimeout(15000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  await page.addInitScript(({ theme, lang }) => {
    localStorage.setItem("nerv.theme", theme);
    localStorage.setItem("nerv.lang", lang);
  }, { theme, lang });
  await mockRoutes(page);

  await page.goto(ORIGIN + screenPath, { waitUntil: "domcontentloaded" });
  const tokenInput = page.locator("#token input");
  if (await tokenInput.isVisible({ timeout: 2500 }).catch(() => false)) {
    await tokenInput.fill("test-token");
    await tokenInput.press("Enter");
  }
  if (screenPath === "/setup") {
    await page.waitForSelector(".provision-overlay:not([hidden]), #workspace:not([hidden])", { timeout: 15000 });
  } else {
    await page.locator("#workspace:not([hidden])").waitFor();
  }
  await page.waitForTimeout(350);

  if (openDock) {
    await page.waitForSelector("#dock-toggle");
    await page.evaluate(() => {
      if (document.querySelector("#dock-drawer")?.hidden) {
        document.querySelector("#dock-toggle")?.click();
      }
    });
    await page.waitForSelector("#dock-drawer:not([hidden])");
    await page.waitForTimeout(250);
  }

  const metrics = await page.evaluate(({ openDock, isSetup }) => {
    const parseRgba = (str) => {
      const m = String(str || "").match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)/i);
      if (!m) return null;
      return { r: Number(m[1]), g: Number(m[2]), b: Number(m[3]), a: m[4] === undefined ? 1 : Number(m[4]) };
    };
    const blend = (fg, bg) => {
      const a = fg.a;
      return {
        r: fg.r * a + bg.r * (1 - a),
        g: fg.g * a + bg.g * (1 - a),
        b: fg.b * a + bg.b * (1 - a),
        a: 1
      };
    };
    const effectiveBg = (el) => {
      const chain = [];
      let cur = el;
      while (cur && cur.nodeType === 1) {
        const bg = parseRgba(getComputedStyle(cur).backgroundColor);
        if (bg && bg.a > 0) chain.push(bg);
        cur = cur.parentElement;
      }
      const bodyBg = parseRgba(getComputedStyle(document.body).backgroundColor) || { r: 255, g: 255, b: 255, a: 1 };
      let acc = { r: bodyBg.r, g: bodyBg.g, b: bodyBg.b, a: 1 };
      for (let i = chain.length - 1; i >= 0; i--) acc = blend(chain[i], acc);
      return acc;
    };
    const relLum = ({ r, g, b }) => {
      const ch = [r, g, b].map(v => {
        const s = v / 255;
        return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
      });
      return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
    };
    const contrastOf = (el) => {
      if (!el) return null;
      const fgRaw = parseRgba(getComputedStyle(el).color);
      if (!fgRaw) return null;
      const bg = effectiveBg(el);
      const fg = fgRaw.a < 1 ? blend(fgRaw, bg) : fgRaw;
      const l1 = Math.max(relLum(fg), relLum(bg));
      const l2 = Math.min(relLum(fg), relLum(bg));
      return Number(((l1 + 0.05) / (l2 + 0.05)).toFixed(2));
    };
    const isVisible = (el) => {
      if (!el) return false;
      const cs = getComputedStyle(el);
      if (cs.display === "none" || cs.visibility === "hidden" || Number(cs.opacity) === 0) return false;
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    };
    const pickVisible = (sel) => {
      const nodes = Array.from(document.querySelectorAll(sel));
      const el = nodes.find(isVisible);
      if (!el) return null;
      const cs = getComputedStyle(el);
      return {
        fontFamily: cs.fontFamily,
        fontSize: cs.fontSize,
        fontWeight: cs.fontWeight,
        textTransform: cs.textTransform,
        lineHeight: cs.lineHeight,
        contrast: contrastOf(el)
      };
    };

    const scopeRoot = openDock
      ? document.querySelector("#agent-dock")
      : (isSetup ? (document.querySelector(".provision-overlay:not([hidden])") || document.body) : (document.querySelector("#nerv-view") || document.body));

    // Check clipping on visible headings & buttons in scope
    const clipped = [];
    if (scopeRoot) {
      for (const el of scopeRoot.querySelectorAll("h1, h2, h3, button, .tab, .dock-msg p")) {
        if (!isVisible(el)) continue;
        const cs = getComputedStyle(el);
        if ((cs.overflowY === "hidden" || cs.overflow === "hidden") && el.scrollHeight > el.clientHeight + 6 && el.clientHeight > 0) {
          clipped.push({ tag: el.tagName, text: (el.textContent || "").trim().slice(0, 24), ch: el.clientHeight, sh: el.scrollHeight });
        }
      }
    }

    const headingSel = isSetup
      ? ".provision-head h2, .provision-overlay h2, #heading"
      : "#heading";
    const smallSel = openDock
      ? "#agent-dock small, #agent-dock .dock-msg-time"
      : (isSetup ? ".provision-overlay small, .provision-overlay p" : "#nerv-view small:not(.work-cell-id)");
    const codeSel = openDock
      ? "#agent-dock code"
      : "#nerv-view code, #nerv-view .work-cell-id, #nerv-view .sha";

    return {
      h1: pickVisible(headingSel),
      eyebrow: pickVisible(".eyebrow"),
      wire: pickVisible(".wire"),
      body: pickVisible("body"),
      small: pickVisible(smallSel),
      code: pickVisible(codeSel),
      overflowX: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      clippedCount: clipped.length,
      clippedSample: clipped.slice(0, 3)
    };
  }, { openDock, isSetup: screenPath === "/setup" });

  if (ARTIFACT_DIR) {
    fs.mkdirSync(ARTIFACT_DIR, { recursive: true });
    const shotPath = path.join(ARTIFACT_DIR, `${SHOT_PREFIX}-${MODE}-${tag}.png`);
    await page.screenshot({ path: shotPath, fullPage: false });
  }
  console.log(`[${MODE} ${tag}]`, JSON.stringify(metrics));

  if (MODE === "after") {
    assert.ok(metrics.h1, `${tag}: visible heading must exist`);
    assert.match(metrics.h1.fontFamily, /Mincho|Myungjo|Batang|Georgia|Times|(?<!sans-)serif/i, `${tag}: heading must use NERV brand serif, got ${metrics.h1.fontFamily}`);
    if (screenPath !== "/setup") {
      assert.ok(Number(metrics.h1.fontWeight) >= 700, `${tag}: page heading weight should use NERV display weight (>=700), got ${metrics.h1.fontWeight}`);
    }
    if (metrics.h1.contrast !== null) {
      assert.ok(metrics.h1.contrast >= 3.0, `${tag}: heading contrast too low (${metrics.h1.contrast}:1)`);
    }
    if (metrics.eyebrow) {
      assert.match(metrics.eyebrow.fontFamily, /monospace|Menlo|Consolas/i, `${tag}: .eyebrow must use HUD monospace, got ${metrics.eyebrow.fontFamily}`);
      assert.equal(metrics.eyebrow.textTransform, "uppercase", `${tag}: .eyebrow must use uppercase HUD styling`);
      if (metrics.eyebrow.contrast !== null) {
        assert.ok(metrics.eyebrow.contrast >= 3.0, `${tag}: .eyebrow contrast too low (${metrics.eyebrow.contrast}:1)`);
      }
    }
    if (metrics.wire) {
      assert.match(metrics.wire.fontFamily, /monospace|Menlo|Consolas/i, `${tag}: .wire must use HUD monospace, got ${metrics.wire.fontFamily}`);
      assert.equal(metrics.wire.textTransform, "uppercase", `${tag}: .wire must use uppercase HUD styling`);
    }
    if (metrics.body) {
      assert.doesNotMatch(metrics.body.fontFamily, /Mincho|Myungjo|Batang|Times|(?<!sans-)serif/i, `${tag}: body must remain MD3 plain sans-serif, got ${metrics.body.fontFamily}`);
      if (metrics.body.contrast !== null) {
        assert.ok(metrics.body.contrast >= 4.5, `${tag}: body contrast too low (${metrics.body.contrast}:1)`);
      }
    }
    if (metrics.small) {
      assert.doesNotMatch(metrics.small.fontFamily, /monospace|Menlo|Consolas/i, `${tag}: small must use MD3 sans-serif, got ${metrics.small.fontFamily}`);
      assert.notEqual(metrics.small.textTransform, "uppercase", `${tag}: small must not force uppercase`);
      if (metrics.small.contrast !== null) {
        assert.ok(metrics.small.contrast >= 3.0, `${tag}: small contrast too low (${metrics.small.contrast}:1)`);
      }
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
    const screens = [
      { key: "dash", screenPath: "/dashboard" },
      { key: "work", screenPath: "/work" },
      { key: "cases", screenPath: "/cases" },
      { key: "rel", screenPath: "/releases" },
      { key: "comp", screenPath: "/companions" },
      { key: "agents", screenPath: "/agents" },
      { key: "dock", screenPath: "/dashboard", openDock: true },
      { key: "settings", screenPath: "/settings" },
      { key: "setup", screenPath: "/setup" }
    ];
    const matrix = [
      { width: 1440, height: 900, theme: "light", lang: "ko" },
      { width: 1440, height: 900, theme: "light", lang: "en" },
      { width: 1440, height: 900, theme: "dark",  lang: "ko" },
      { width: 1440, height: 900, theme: "dark",  lang: "en" },
      { width: 390,  height: 844, theme: "light", lang: "ko" },
      { width: 390,  height: 844, theme: "light", lang: "en" },
      { width: 390,  height: 844, theme: "dark",  lang: "ko" },
      { width: 390,  height: 844, theme: "dark",  lang: "en" }
    ];
    const cases = [];
    for (const s of screens) {
      for (const m of matrix) {
        cases.push({
          ...m,
          screenPath: s.screenPath,
          openDock: Boolean(s.openDock),
          tag: `${s.key}-${m.width}-${m.theme}-${m.lang}`
        });
      }
    }
    const CONCURRENCY = 6;
    let cursor = 0;
    const workers = Array.from({ length: CONCURRENCY }, async () => {
      while (cursor < cases.length) {
        const idx = cursor++;
        await auditCase(browser, cases[idx]);
      }
    });
    await Promise.all(workers);
    console.log(`PASS md3-typography-audit (${MODE}, ${cases.length} views across ${screens.length} screens: 1440/390 x light/dark x ko/en)`);
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
