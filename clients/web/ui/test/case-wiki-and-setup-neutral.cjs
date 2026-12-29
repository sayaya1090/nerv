"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const ORIGIN = "http://127.0.0.1:19291";
const ROOT = path.resolve(__dirname, "../build/console");

async function runViewport(browser, viewport, label) {
  const page = await browser.newPage({ viewport, hasTouch: viewport.width <= 480, reducedMotion: "reduce" });
  page.setDefaultTimeout(12000);
  const errors = [];
  const retroPosts = [];
  page.on("pageerror", e => errors.push(e.message));

  await page.routeWebSocket("**/api/stream?*", socket => socket.onMessage(() => {}));
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== ORIGIN) return route.abort();
    const send = json => route.fulfill({ json });

    if (req.method() === "POST" && /^\/api\/cases\/[^/]+\/retro$/.test(url.pathname)) {
      const body = JSON.parse(req.postData() || "{}");
      retroPosts.push({ path: url.pathname, body });
      return send({ retro: { url: "https://wiki.example.com/pages/101" } });
    }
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
          { id: "cases", title: "업무", path: "/work" },
          { id: "releases", title: "릴리즈", path: "/releases" }
        ]
      });
      case "/api/cases": return send({
        cases: [
          {
            case_id: "CASE-WIKI-1",
            goal: "Generic wiki fallback check",
            state: "verified",
            zone: "secure",
            workspace_id: "nerv",
            can_publish_wiki: true
          },
          {
            case_id: "CASE-WIKI-2",
            goal: "Dynamic wiki_targets check",
            state: "verified",
            zone: "secure",
            workspace_id: "nerv",
            can_publish_wiki: true,
            wiki_targets: [
              { provider: "confluence", connector: "eng-wiki", label: "팀 위키" }
            ]
          }
        ],
        seats: {}
      });
    }
    if (url.pathname.startsWith("/api/")) return send({});
    const filePath = path.join(ROOT, url.pathname === "/" ? "index.html" : url.pathname);
    if (fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      return route.fulfill({ path: filePath });
    }
    return route.fulfill({ path: path.join(ROOT, "index.html") });
  });

  // 1. Generic fallback (can_publish_wiki: true, no wiki_targets)
  await page.goto(ORIGIN + "/work/cases/CASE-WIKI-1");
  if (await page.locator("#token input").isVisible()) {
    await page.locator("#token input").fill("test-token");
    await page.locator("#token input").press("Enter");
  }
  await page.locator("#workspace:not([hidden])").waitFor();
  const genericBtn = page.locator(".publish-wiki-report-btn").first();
  await genericBtn.waitFor({ state: "visible" });
  const genericText = (await genericBtn.innerText()).trim();
  assert.match(genericText, /(보고서 발행 \(위키\)|Publish report \(Wiki\))/, `${label} fallback button should use neutral wiki label (got: ${genericText})`);
  assert.doesNotMatch(genericText, /Confluence/i, `${label} fallback button must not hardcode Confluence`);
  await genericBtn.click();
  if (await page.locator("#confirm #apply").isVisible({ timeout: 600 }).catch(() => false)) {
    await page.locator("#confirm #apply").click();
  }
  await page.waitForTimeout(300);
  assert.equal(retroPosts.length, 1, `${label} expected 1 retro POST for CASE-WIKI-1`);
  assert.equal(retroPosts[0].path, "/api/cases/CASE-WIKI-1/retro");
  assert.deepEqual(retroPosts[0].body, { provider: "confluence", connector: "" });

  // 2. Dynamic wiki_targets
  await page.goto(ORIGIN + "/work/cases/CASE-WIKI-2");
  if (await page.locator("#token input").isVisible()) {
    await page.locator("#token input").fill("test-token");
    await page.locator("#token input").press("Enter");
  }
  await page.locator("#workspace:not([hidden])").waitFor();
  const dynamicBtn = page.locator('.publish-wiki-report-btn[data-wiki-connector="eng-wiki"]').first();
  await dynamicBtn.waitFor({ state: "visible" });
  const dynamicText = (await dynamicBtn.innerText()).trim();
  assert.match(dynamicText, /(보고서 발행 \(팀 위키\)|Publish report \(팀 위키\))/, `${label} dynamic button should use target label (got: ${dynamicText})`);
  await dynamicBtn.click();
  if (await page.locator("#confirm #apply").isVisible({ timeout: 600 }).catch(() => false)) {
    await page.locator("#confirm #apply").click();
  }
  await page.waitForTimeout(300);
  assert.equal(retroPosts.length, 2, `${label} expected 2nd retro POST for CASE-WIKI-2`);
  assert.equal(retroPosts[1].path, "/api/cases/CASE-WIKI-2/retro");
  assert.deepEqual(retroPosts[1].body, { provider: "confluence", connector: "eng-wiki" });

  assert.deepEqual(errors, [], `${label} unexpected pageerrors: ${errors.join("; ")}`);
  console.log(`PASS case-wiki-and-setup-neutral (${label})`);
  await page.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runViewport(browser, { width: 1440, height: 900 }, "desktop-1440");
    await runViewport(browser, { width: 390, height: 844 }, "mobile-390");
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
