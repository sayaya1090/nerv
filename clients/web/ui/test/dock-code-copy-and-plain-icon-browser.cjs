"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const consoleDir = path.resolve(__dirname, "../build/console");
const artifactDir = process.env.ARTIFACT_DIR || "";
const mode = process.env.MODE || "after";
const cssOverrideFile = process.env.CSS_OVERRIDE_FILE || "";
const jsOverrideFile = process.env.JS_OVERRIDE_FILE || "";
const origin = "http://127.0.0.1:4251";

async function runScenario(browser, { name, viewport, theme, screenshotName }) {
  const context = await browser.newContext({ locale: "ko-KR", viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  const cssOverride = cssOverrideFile && fs.existsSync(cssOverrideFile) ? fs.readFileSync(cssOverrideFile) : null;
  const jsOverride = jsOverrideFile && fs.existsSync(jsOverrideFile) ? fs.readFileSync(jsOverrideFile) : null;

  await page.addInitScript((initialTheme) => {
    localStorage.setItem("nerv.theme", initialTheme);
    localStorage.setItem("nerv.lang", "ko");
    window.__copiedTexts = [];
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: {
        writeText: async (text) => {
          window.__copiedTexts.push(String(text));
        }
      }
    });
  }, theme);

  const sampleBash = "git status --short\nnode --test test/*.test.*";
  const samplePlainCode = "hello_world = 42";
  const sampleAnswer = [
    "**검증 명령어**를 아래 코드 블록으로 제공합니다.",
    "",
    "```bash",
    sampleBash,
    "```",
    "",
    "```",
    samplePlainCode,
    "```"
  ].join("\n");

  await page.routeWebSocket("**/api/stream?*", (ws) => {
    ws.onMessage(() => {
      ws.send(JSON.stringify({ type: "stream.ready", zone: "secure", cursors: {} }));
    });
  });

  await page.route("**/*", async (route) => {
    const req = route.request();
    const u = new URL(req.url());
    if (u.origin !== origin) return route.abort();
    if (cssOverride && u.pathname === "/console.css") {
      return route.fulfill({ status: 200, contentType: "text/css; charset=utf-8", body: cssOverride });
    }
    if (jsOverride && u.pathname === "/console.js") {
      return route.fulfill({ status: 200, contentType: "application/javascript; charset=utf-8", body: jsOverride });
    }
    const send = (json, status = 200) => route.fulfill({ status, json });
    if (u.pathname === "/auth/options") return send({});
    if (u.pathname === "/api/stream/ticket") return send({ ticket: "tok-1151" });
    if (u.pathname === "/api/menus") {
      return send({
        zone: "secure",
        role: "admin",
        manager: true,
        can_operate: true,
        workspace: { workspace_id: "ws-nerv", name: "nerv", role: "admin" },
        workspaces: [{ workspace_id: "ws-nerv", name: "nerv" }],
        menus: [{ id: "dashboard", path: "/dashboard", title: "대시보드" }]
      });
    }
    if (u.pathname === "/api/seats") {
      return send({
        seats: {
          "seat-ui": { seat_id: "seat-ui", name: "UI/UX", display_name: "UI/UX", role: "UI/UX", zone: "secure" }
        },
        preferred_sessions: { "seat-ui": "sess-ui" },
        inquiries: {
          "seat-ui": [{
            inquiry_id: "inq-1151",
            seat_id: "seat-ui",
            session_id: "sess-ui",
            status: "completed",
            question: "검증 명령어를 알려줘",
            answer: sampleAnswer,
            completed_at: new Date().toISOString()
          }]
        },
        active_runs: []
      });
    }
    if (u.pathname.startsWith("/api/")) {
      return send({ zone: "secure", cases: [], items: [], decisions: [], releases: [], projects: [], seats: [], companion_workloads: [] });
    }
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
  await page.waitForSelector("#dock-toggle");
  await page.locator("#dock-toggle").click();
  await page.waitForSelector("#dock-drawer:not([hidden])");
  await page.waitForSelector("#dock-messages .dock-msg.assistant pre.md-code-block", { timeout: 10000 });
  await page.waitForTimeout(450);

  if (artifactDir && screenshotName) {
    fs.mkdirSync(artifactDir, { recursive: true });
    await page.screenshot({ path: path.join(artifactDir, screenshotName) });
  }

  if (mode === "after") {
    // 1. Verify header actions alignment & unified <md-icon-button> for plainCopyBtn
    const headerAudit = await page.evaluate(() => {
      const actions = document.querySelector("#dock-messages .dock-msg.assistant .dock-msg-actions");
      const btns = Array.from(actions?.children || []).map((el) => {
        const r = el.getBoundingClientRect();
        return {
          tag: el.tagName.toLowerCase(),
          cls: el.className,
          icon: el.dataset?.icon || "",
          ariaLabel: el.getAttribute("aria-label") || "",
          text: (el.textContent || "").trim(),
          w: Math.round(r.width),
          h: Math.round(r.height)
        };
      });
      return btns;
    });
    assert.equal(headerAudit.length, 3, `${name}: expected 3 header action buttons`);
    for (const b of headerAudit) {
      assert.equal(b.tag, "md-icon-button", `${name}: all header buttons must be md-icon-button, got ${b.tag}`);
      assert.equal(b.text, "", `${name}: icon-only header button must not leak raw text`);
      assert.ok(Math.abs(b.h - headerAudit[0].h) <= 2, `${name}: header buttons must align in height (${JSON.stringify(headerAudit)})`);
      assert.ok(Math.abs(b.w - headerAudit[0].w) <= 2, `${name}: header buttons must align in width (${JSON.stringify(headerAudit)})`);
    }
    const plainBtn = headerAudit.find((b) => b.cls.includes("dock-copy-plain-btn"));
    assert.ok(plainBtn, `${name}: .dock-copy-plain-btn must exist`);
    assert.equal(plainBtn.icon, "copy-plain");
    assert.equal(plainBtn.ariaLabel, "서식 없이 복사");

    // 2. Click plainCopyBtn -> plain text copied (no markdown fences/bold) + check icon feedback
    await page.locator("#dock-messages .dock-msg.assistant .dock-copy-plain-btn").click();
    const afterPlain = await page.evaluate(() => ({
      copied: window.__copiedTexts[window.__copiedTexts.length - 1] || "",
      icon: document.querySelector("#dock-messages .dock-msg.assistant .dock-copy-plain-btn")?.dataset?.icon || ""
    }));
    assert.equal(afterPlain.icon, "check", `${name}: plainCopyBtn must switch to check icon after copy`);
    assert.doesNotMatch(afterPlain.copied, /\*\*|```/, `${name}: plain copy must strip markdown formatting`);
    assert.ok(afterPlain.copied.includes("검증 명령어"), `${name}: plain copy must retain prose text`);

    // 3. Verify code block wrappers, language badge, copy icon buttons, and pure code clipboard copy
    const codeAudit = await page.evaluate(() => {
      return Array.from(document.querySelectorAll("#dock-messages .dock-msg.assistant .md-code-wrap")).map((w) => {
        const btn = w.querySelector(".md-code-copy-btn");
        return {
          lang: w.querySelector(".md-code-lang")?.textContent?.trim() || "",
          btnTag: btn?.tagName?.toLowerCase() || "",
          btnIcon: btn?.dataset?.icon || "",
          btnAria: btn?.getAttribute("aria-label") || ""
        };
      });
    });
    assert.equal(codeAudit.length, 2, `${name}: expected 2 .md-code-wrap code blocks`);
    assert.equal(codeAudit[0].lang, "bash");
    assert.equal(codeAudit[0].btnTag, "md-icon-button");
    assert.equal(codeAudit[0].btnIcon, "copy");
    assert.equal(codeAudit[0].btnAria, "코드 복사");
    assert.equal(codeAudit[1].lang, "");
    assert.equal(codeAudit[1].btnTag, "md-icon-button");

    // Click 1st code block copy button -> exact bash code only, no "bash" label leaked
    const firstCodeCopyBtn = page.locator("#dock-messages .dock-msg.assistant .md-code-copy-btn").first();
    await firstCodeCopyBtn.focus();
    await firstCodeCopyBtn.click();
    const afterCodeCopy = await page.evaluate(() => {
      const btn = document.querySelector("#dock-messages .dock-msg.assistant .md-code-copy-btn");
      return {
        copied: window.__copiedTexts[window.__copiedTexts.length - 1] || "",
        icon: btn?.dataset?.icon || "",
        copiedAttr: btn?.dataset?.copied || ""
      };
    });
    assert.equal(afterCodeCopy.copied, sampleBash, `${name}: code copy must copy ONLY pure code text`);
    assert.equal(afterCodeCopy.icon, "check", `${name}: code copy button must switch to check icon`);
    assert.equal(afterCodeCopy.copiedAttr, "true", `${name}: code copy button must set data-copied="true"`);

    // Click 2nd code block copy button -> exact plain code only
    await page.locator("#dock-messages .dock-msg.assistant .md-code-copy-btn").nth(1).click();
    const secondCopied = await page.evaluate(() => window.__copiedTexts[window.__copiedTexts.length - 1] || "");
    assert.equal(secondCopied, samplePlainCode, `${name}: 2nd code block must copy exact code`);

    assert.deepEqual(pageErrors, [], `${name}: unexpected pageerror: ${pageErrors.join("; ")}`);
  }

  console.log(`PASS dock-code-copy-and-plain-icon (${mode} ${name})`);
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, {
      name: "desktop-1440-light",
      viewport: { width: 1440, height: 900 },
      theme: "light",
      screenshotName: `dock-1151-${mode}-1440-light.png`
    });
    if (mode === "after") {
      await runScenario(browser, {
        name: "desktop-1440-dark",
        viewport: { width: 1440, height: 900 },
        theme: "dark",
        screenshotName: "dock-1151-after-1440-dark.png"
      });
    }
    await runScenario(browser, {
      name: "mobile-390-light",
      viewport: { width: 390, height: 844 },
      theme: "light",
      screenshotName: `dock-1151-${mode}-390-light.png`
    });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
