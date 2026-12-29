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
const origin = "http://127.0.0.1:4249";

async function runScenario(browser, { name, viewport, screenshotName }) {
  const context = await browser.newContext({ locale: "ko-KR", viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const pageErrors = [];
  page.on("pageerror", (err) => pageErrors.push(String(err)));

  const cssOverride = cssOverrideFile && fs.existsSync(cssOverrideFile) ? fs.readFileSync(cssOverrideFile) : null;
  const jsOverride = jsOverrideFile && fs.existsSync(jsOverrideFile) ? fs.readFileSync(jsOverrideFile) : null;

  await page.addInitScript(() => {
    localStorage.setItem("nerv.theme", "light");
    localStorage.setItem("nerv.lang", "ko");
  });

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
    if (u.pathname === "/api/stream/ticket") return send({ ticket: "tok-1149" });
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
        private_session: "priv-1149",
        seats: {
          "seat-ui": { seat_id: "seat-ui", name: "UI/UX", display_name: "UI/UX", role: "UI/UX", zone: "secure" },
          "seat-core": { seat_id: "seat-core", name: "코어 시스템", display_name: "코어 시스템", role: "Core", zone: "secure" },
          "seat-qa": { seat_id: "seat-qa", name: "Release QA", display_name: "Release QA", role: "QA", zone: "secure" }
        },
        preferred_sessions: { "seat-ui": "sess-ui", "seat-core": "sess-core", "seat-qa": "sess-qa" },
        inquiries: { "seat-ui": [], "seat-core": [], "seat-qa": [] },
        active_runs: [{
          run_id: "run-1149",
          seat_id: "seat-ui",
          session_id: "sess-ui",
          case_id: "CASE-NERV-1149",
          started_at: new Date().toISOString(),
          updated_at: new Date().toISOString(),
          latest_output: "작업 중..."
        }]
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
  await page.waitForFunction(() => document.querySelectorAll("#dock-seat md-select-option").length === 3);

  // Open dock so both #dock-seat and #dock-destination are visible in both desktop and mobile
  await page.locator("#dock-toggle").click();
  await page.waitForSelector("#dock-drawer:not([hidden])");
  await page.waitForFunction(() => {
    const dest = document.getElementById("dock-destination");
    return dest && !dest.hidden && dest.querySelectorAll("md-select-option").length >= 2;
  });
  await page.waitForTimeout(450);

  // Inspect shadow DOM computed resize + overflow on #dock-seat, #dock-destination, single-line text-field, and textarea text-field
  const probe = await page.evaluate(async () => {
    const inspectSelect = (id) => {
      const sel = document.getElementById(id);
      const selectInner = sel?.shadowRoot?.querySelector(".select");
      const fieldEl = sel?.shadowRoot?.querySelector(".field");
      const innerField = fieldEl?.shadowRoot?.querySelector(".field");
      const innerOverflow = fieldEl?.shadowRoot?.querySelector(".container-overflow");
      const pick = (el) => el ? { resize: getComputedStyle(el).resize, overflow: getComputedStyle(el).overflow } : null;
      return {
        visible: Boolean(sel && !sel.hidden && sel.getBoundingClientRect().width > 0),
        host: pick(sel),
        selectInner: pick(selectInner),
        fieldHost: pick(fieldEl),
        innerField: pick(innerField),
        innerOverflow: pick(innerOverflow)
      };
    };

    // Probe a single-line md-outlined-text-field and a textarea md-outlined-text-field
    const hostWrap = document.createElement("div");
    hostWrap.id = "__resize-probe-wrap";
    hostWrap.style.cssText = "position:fixed;top:-200px;left:0;width:240px;";
    const singleTf = document.createElement("md-outlined-text-field");
    singleTf.setAttribute("label", "Single");
    const areaTf = document.createElement("md-outlined-text-field");
    areaTf.setAttribute("type", "textarea");
    areaTf.setAttribute("rows", "3");
    areaTf.setAttribute("label", "Multiline");
    hostWrap.append(singleTf, areaTf);
    document.body.append(hostWrap);
    await Promise.all([singleTf.updateComplete, areaTf.updateComplete]);

    const inspectTf = (tf) => {
      const fieldEl = tf.shadowRoot?.querySelector(".field");
      const innerField = fieldEl?.shadowRoot?.querySelector(".field");
      return {
        hostResize: getComputedStyle(tf).resize,
        fieldHostResize: fieldEl ? getComputedStyle(fieldEl).resize : null,
        innerFieldResize: innerField ? getComputedStyle(innerField).resize : null
      };
    };

    const result = {
      dockSeat: inspectSelect("dock-seat"),
      dockDestination: inspectSelect("dock-destination"),
      singleTextField: inspectTf(singleTf),
      textareaTextField: inspectTf(areaTf)
    };
    hostWrap.remove();
    return result;
  });

  console.log(`[${mode} ${name}]`, JSON.stringify(probe));

  if (artifactDir && screenshotName) {
    fs.mkdirSync(artifactDir, { recursive: true });
    await page.screenshot({ path: path.join(artifactDir, screenshotName) });
  }

  if (mode === "before") {
    assert.equal(probe.dockSeat.visible, true, `${name}: #dock-seat must be visible`);
    assert.equal(probe.dockDestination.visible, true, `${name}: #dock-destination must be visible`);
    assert.notEqual(probe.dockSeat.fieldHost.resize, "none", `${name}: expected pre-fix reproduction of resize grip on #dock-seat`);
    assert.notEqual(probe.dockDestination.fieldHost.resize, "none", `${name}: expected pre-fix reproduction of resize grip on #dock-destination`);
  } else {
    for (const key of ["dockSeat", "dockDestination"]) {
      const p = probe[key];
      assert.equal(p.visible, true, `${name}: ${key} must be visible`);
      assert.equal(p.host.resize, "none", `${name}: ${key} host resize must be none`);
      assert.equal(p.selectInner.resize, "none", `${name}: ${key} .select resize must be none`);
      assert.equal(p.fieldHost.resize, "none", `${name}: ${key} .field (md-outlined-field) resize must be none`);
      assert.equal(p.innerField.resize, "none", `${name}: ${key} inner .field resize must be none`);
      assert.equal(p.innerOverflow.resize, "none", `${name}: ${key} inner .container-overflow resize must be none`);
    }
    assert.equal(probe.singleTextField.hostResize, "none", `${name}: single-line md-outlined-text-field host resize must be none`);
    assert.equal(probe.singleTextField.fieldHostResize, "none", `${name}: single-line md-outlined-text-field .field resize must be none`);
    assert.notEqual(probe.textareaTextField.fieldHostResize, "none", `${name}: textarea md-outlined-text-field must preserve resize`);

    // Verify open/close, option selection, focus, and keyboard navigation on #dock-seat
    await page.locator("#dock-seat").click();
    await page.waitForFunction(() => document.getElementById("dock-seat")?.open === true);
    await page.waitForTimeout(220);
    await page.locator('#dock-seat md-select-option[value="seat-ui"]').click();
    await page.waitForFunction(() => document.getElementById("dock-seat")?.value === "seat-ui");

    // Verify keyboard focus & open/close on #dock-destination
    await page.locator("#dock-destination").focus();
    await page.keyboard.press("ArrowDown");
    await page.waitForFunction(() => document.getElementById("dock-destination")?.open === true);
    await page.locator(".dock-drawer-head").click({ force: true });
    await page.waitForFunction(() => document.getElementById("dock-destination")?.open === false);

    assert.deepEqual(pageErrors, [], `${name}: unexpected pageerror: ${pageErrors.join("; ")}`);
  }

  console.log(`PASS dock-select-no-resize-grip (${mode} ${name})`);
  await context.close();
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    await runScenario(browser, {
      name: "desktop-1440",
      viewport: { width: 1440, height: 900 },
      screenshotName: `dock-1149-${mode}-1440.png`
    });
    await runScenario(browser, {
      name: "mobile-390",
      viewport: { width: 390, height: 844 },
      screenshotName: `dock-1149-${mode}-390.png`
    });
  } finally {
    await browser.close();
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
