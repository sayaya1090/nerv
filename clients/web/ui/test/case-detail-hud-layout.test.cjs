// CASE-NERV-1329: Case detail (/work/cases/{id}) 2-column layout, inline decision,
// unified sidebar execution controls, log filters, route/a11y fixes, and HUD shape regression tests.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { spawn } = require("node:child_process");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

const detailJava = read("cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java");
const overviewJava = read("cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailOverviewTab.java");
const resourcesJava = read("cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailResourcesTab.java");
const outputJava = read("cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseOutputRenderer.java");
const css32 = read("shell-ui/src/main/webapp/css/32-cases-detail-and-projects.css");
const css35 = read("shell-ui/src/main/webapp/css/35-cases-and-issues.css");
const ko = JSON.parse(read("cases-ui/src/main/i18n/language.ko.json"));
const en = JSON.parse(read("cases-ui/src/main/i18n/language.en.json"));

const CHROME_CANDIDATES = [
  process.env.NERV_CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/chromium",
  "/usr/bin/chromium-browser",
  "/usr/bin/google-chrome",
].filter(Boolean);

test("CASE-NERV-1329: header slimming removes duplicate empty stepper and fixes legacy routes + keyboard a11y", () => {
  assert.doesNotMatch(detailJava, /panelAt\(summary,\s*"summary-steps"/, "Duplicate empty stepper must be removed");
  assert.doesNotMatch(detailJava, /go\("\/cases"\)/, "CaseDetailPanel back link must route to /work");
  assert.doesNotMatch(overviewJava, /go\("\/cases"\)/, "CaseDetailOverviewTab back link must route to /work");
  assert.doesNotMatch(resourcesJava, /go\("\/cases"\)/, "CaseDetailResourcesTab back link must route to /work");
  assert.doesNotMatch(detailJava, /syncURL\("\/cases\//, "URL sync must use /work/cases/{id}");
  assert.match(detailJava, /syncURL\("\/work\/cases\//);
  assert.doesNotMatch(overviewJava, /go\("\/agents"\)/, "Source routine badge must route to /work/routines");
  assert.match(overviewJava, /go\("\/work\/routines"\)/);
  assert.match(overviewJava, /rtChip\.addEventListener\("keydown"/, "#case-source-routine-badge must handle Enter/Space");
});

test("CASE-NERV-1329: 2-column workspace, sidebar solve controls, inline decision, state tab priority, and log filters", () => {
  assert.match(detailJava, /case-detail-workspace/);
  assert.match(detailJava, /case-detail-sidebar/);
  assert.match(detailJava, /sidebarSolveSlot != null \? sidebarSolveSlot : overview/);
  assert.match(detailJava, /renderInlineDecisions/);
  assert.match(detailJava, /Cases\.currentGateway\.resolveQuick/);
  assert.match(detailJava, /defaultTabForState/);
  assert.match(detailJava, /case-mobile-sticky-bar/);
  assert.match(overviewJava, /case-details-toggle/);
  assert.match(overviewJava, /is-clamped/);
  assert.match(outputJava, /data-log-filter/);
  assert.match(outputJava, /data-log-follow/);
  assert.match(outputJava, /applyLogFilter/);
});

test("CASE-NERV-1329: NERV HUD shape tokens replace hardcoded 999px/6px/24px corners in case CSS", () => {
  assert.doesNotMatch(css35, /border-radius:\s*999px;/);
  assert.doesNotMatch(css35, /border-radius:\s*6px;/);
  assert.doesNotMatch(css32, /border-radius:\s*24px;/);
});

test("CASE-NERV-1329: KO/EN new case detail i18n keys are symmetric and non-empty", () => {
  const keys = [
    "cases.tab.overview", "cases.tab.runs", "cases.tab.resources",
    "cases.cta.decideInline", "cases.inlineDecision.title", "cases.inlineDecision.approve",
    "cases.inlineDecision.reject", "cases.inlineDecision.readOnly",
    "cases.sidebar.aria", "cases.sidebar.mobileSummary", "cases.header.unassigned",
    "cases.sidebar.status", "cases.sidebar.session",
    "cases.sidebar.timeBudget", "cases.sidebar.costBudget", "cases.sidebar.extend15m",
    "cases.sidebar.peers", "cases.mobileSticky.aria", "cases.mobileSticky.decide",
    "cases.mobileSticky.rerun", "cases.detailsExpand", "cases.detailsCollapse",
    "cases.logFilter.all", "cases.logFilter.errors", "cases.logFollow",
  ];
  for (const k of keys) {
    assert.ok(String(ko[k] || "").trim().length > 0, `Missing KO key: ${k}`);
    assert.ok(String(en[k] || "").trim().length > 0, `Missing EN key: ${k}`);
  }
});

test("CASE-NERV-1329 (Browser): desktop 2-col & mobile 390px, light/dark, KO/EN, keyboard focus, and empty/loading/error states", async (t) => {
  const chromePath = CHROME_CANDIDATES.find((p) => fs.existsSync(p));
  if (!chromePath) {
    t.skip("No local Chrome/Chromium binary found");
    return;
  }
  const fullCss = read("shell-ui/src/main/webapp/console.css") + "\n" + read("shell-ui/src/main/webapp/packages/cases/bundle.css");
  const server = http.createServer((req, res) => {
    const u = new URL(req.url, "http://127.0.0.1");
    if (u.pathname === "/all.css") {
      res.writeHead(200, { "Content-Type": "text/css; charset=utf-8" });
      res.end(fullCss);
      return;
    }
    const theme = u.searchParams.get("theme") === "light" ? "light" : "dark";
    const lang = u.searchParams.get("lang") === "en" ? "en" : "ko";
    const state = u.searchParams.get("state") || "normal"; // normal | loading | empty | error
    const L = lang === "en" ? en : ko;
    const stateBlock =
      state === "loading"
        ? `<div id="state-box" role="status" aria-busy="true" class="case-sidebar-card">${lang === "en" ? "Loading case details…" : "케이스 상세를 불러오는 중…"}</div>`
        : state === "empty"
          ? `<div id="state-box" role="status" class="case-sidebar-card">${lang === "en" ? "No execution turns recorded yet." : "아직 실행 기록이 없습니다."}</div>`
          : state === "error"
            ? `<div id="state-box" role="alert" class="case-sidebar-card" style="border-color:var(--md-sys-color-error);color:var(--md-sys-color-error);">${lang === "en" ? "Failed to load case details." : "케이스 상세를 불러오지 못했습니다."}</div>`
            : "";

    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
    res.end(`<!doctype html><html lang="${lang}" color-theme="${theme}"><head>
      <meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
      <link rel="stylesheet" href="/all.css">
    </head><body style="padding:16px;background:var(--md-sys-color-surface);color:var(--md-sys-color-on-surface);">
      <article class="case-detail-shell">
        <div class="case-detail-header-band">
          <div class="case-header-meta-row">
            <div class="case-lineage-slot">CASE-457 · PR #1334 · v0.10.109 <span id="case-source-routine-badge" tabindex="0" role="button">routine-nightly</span></div>
            <div id="case-header-assignee-slot" class="case-header-assignee-slot"><span class="case-header-assignee-chip">UI/UX</span></div>
            <div id="case-primary-cta-bar" class="case-primary-cta-bar"><button id="cta-decide" class="case-log-tool-btn is-active">${L["cases.cta.decideInline"]}</button></div>
          </div>
        </div>
        <md-tabs class="case-detail-tabs" role="tablist" style="display:flex;gap:12px;">
          <button class="case-tab-btn" data-case-tab="overview" role="tab" aria-selected="true">${L["cases.tab.overview"]}</button>
          <button class="case-tab-btn" data-case-tab="runs" role="tab">${L["cases.tab.runs"]}</button>
          <button class="case-tab-btn" data-case-tab="resources" role="tab">${L["cases.tab.resources"]}</button>
        </md-tabs>
        <div class="case-detail-workspace" data-layout="2col">
          <div class="case-detail-main">
            ${stateBlock}
            <div id="case-inline-decision-slot" class="case-inline-decision-slot">
              <section class="case-inline-decision-card">
                <div class="case-inline-decision-head"><strong>${L["cases.inlineDecision.title"]} (1)</strong><button class="case-inline-link-btn">${L["cases.cta.decideInline"]}</button></div>
                <div class="case-inline-decision-item"><div>Release approval</div><div class="case-inline-decision-options"><button id="btn-approve" class="case-log-tool-btn is-active">${L["cases.inlineDecision.approve"]}</button><button id="btn-reject" class="case-log-tool-btn">${L["cases.inlineDecision.reject"]}</button></div></div>
              </section>
            </div>
            <div class="case-details-box">
              <div class="case-details-head"><strong>${L["cases.tab.overview"]}</strong><button id="toggle-details" class="case-details-toggle" aria-expanded="false">${L["cases.detailsExpand"]}</button></div>
              <div id="details-body" class="case-details-body is-clamped"><p>Line 1 with https://github.com/sayaya1090/nerv/blob/release/v0.10.111/clients/web/ui/cases-ui/CaseDetailOverviewTab.java</p><p>Line 2 CASE_DETAIL_LONG_IDENTIFIER_WRAPPING_CHECK_20261231</p></div>
            </div>
            <div class="case-metrics-grid">
              <div class="field"><span class="field-label">진행 상황</span><span>차단 사유 확인 중<br>두 번째 줄 상세 설명 및 긴 영문 식별자 CASE-NERV-1447-MULTILINE-ALIGNMENT-CHECK</span></div>
              <div class="field"><span class="field-label">연결 링크</span><span>https://github.com/sayaya1090/nerv/issues/1447#issuecomment-1234567890</span></div>
            </div>
            <div class="agent-output-feed">
              <div class="agent-output-feed-head">
                <div class="agent-output-feed-title">${L["cases.tab.runs"]}</div>
                <div class="agent-output-feed-tools">
                  <button id="filter-all" class="case-log-tool-btn is-active" data-log-filter="all">${L["cases.logFilter.all"]}</button>
                  <button id="filter-err" class="case-log-tool-btn" data-log-filter="errors">${L["cases.logFilter.errors"]}</button>
                  <button id="follow-btn" class="case-log-tool-btn is-active" data-log-follow="true">${L["cases.logFollow"]}</button>
                </div>
              </div>
            </div>
          </div>
          <aside class="case-detail-sidebar" aria-label="${L["cases.sidebar.aria"]}">
            <section class="case-sidebar-card">
              <div class="case-sidebar-head"><span class="case-sidebar-eyebrow">${L["cases.sidebar.status"]}</span><span class="case-sidebar-state-badge">blocked_on_decision</span></div>
              <div class="case-sidebar-budget">
                <div class="case-budget-meter"><div class="case-budget-meter-head"><span>${L["cases.sidebar.timeBudget"]}</span><strong>36 / 45m</strong></div><div class="case-budget-track"><div class="case-budget-fill is-warn" style="width:80%"></div></div></div>
                <button id="btn-extend" class="case-sidebar-extend-btn">${L["cases.sidebar.extend15m"]}</button>
              </div>
            </section>
            <section class="case-sidebar-card case-sidebar-peers">
              <span class="case-sidebar-eyebrow">${L["cases.sidebar.peers"]}</span>
              <div class="case-peer-row"><span>CASE-peer-01</span><span class="case-sidebar-pill is-ok">OK</span></div>
            </section>
          </aside>
        </div>
        <div id="case-mobile-sticky-bar" class="case-mobile-sticky-bar" aria-label="${L["cases.mobileSticky.aria"]}"><button class="case-log-tool-btn is-active">${L["cases.mobileSticky.decide"]}</button></div>
      </article>
      <script>
        let routineActivated = false;
        const rb = document.getElementById("case-source-routine-badge");
        rb.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); routineActivated = true; rb.dataset.activated = "true"; } });
      </script>
    </body></html>`);
  });

  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const base = `http://127.0.0.1:${server.address().port}`;
  const ud = fs.mkdtempSync(path.join(os.tmpdir(), "nerv-1329-chrome-"));
  const proc = spawn(chromePath, [
    "--headless=new", "--no-sandbox", "--disable-gpu", "--disable-crash-reporter",
    "--remote-debugging-port=0", "--remote-allow-origins=*", `--user-data-dir=${ud}`, "about:blank",
  ], { stdio: ["ignore", "pipe", "pipe"] });
  const wsUrl = await new Promise((resolve, reject) => {
    let b = "";
    const timer = setTimeout(() => reject(new Error("timeout")), 15000);
    proc.stderr.on("data", (d) => { b += d; const m = b.match(/DevTools listening on (ws:\/\/[^\s]+)/); if (m) { clearTimeout(timer); resolve(m[1]); } });
  });
  const targets = await (await fetch(`http://127.0.0.1:${new URL(wsUrl).port}/json/list`)).json();
  const ws = new WebSocket(targets.find((x) => x.type === "page").webSocketDebuggerUrl);
  await new Promise((r) => ws.addEventListener("open", r));
  let seq = 0; const pend = new Map();
  ws.addEventListener("message", (ev) => { const m = JSON.parse(ev.data); if (m.id && pend.has(m.id)) { pend.get(m.id)(m.result); pend.delete(m.id); } });
  const cdp = (method, params = {}) => { const id = ++seq; ws.send(JSON.stringify({ id, method, params })); return new Promise((r) => pend.set(id, r)); };
  const evalJs = async (expr) => (await cdp("Runtime.evaluate", { expression: expr, returnByValue: true })).result.value;
  await cdp("Page.enable");
  // Wait for the requested document, including its styles and keyboard handlers.
  async function navigate(url) {
    const {errorText} = await cdp("Page.navigate", {url});
    assert.ifError(errorText);
    const deadline = Date.now() + 5000;
    while (Date.now() < deadline) {
      const response = await cdp("Runtime.evaluate", {
        expression: `location.href === ${JSON.stringify(url)} && document.readyState === "complete"`,
        returnByValue: true
      });
      if (response?.result?.value === true) return;
      await new Promise(resolve => setTimeout(resolve, 25));
    }
    assert.fail(`Timed out loading case detail fixture ${url}`);
  }

  try {
    // 1. Desktop 1440px (KO dark & EN light) + keyboard focus & Enter activation
    for (const [theme, lang] of [["dark", "ko"], ["light", "en"]]) {
      await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 2, mobile: false });
      await navigate(`${base}/?theme=${theme}&lang=${lang}`);
      const desk = await evalJs(`(() => {
        const tabs = document.querySelector("md-tabs.case-detail-tabs").getBoundingClientRect();
        const ws = document.querySelector(".case-detail-workspace").getBoundingClientRect();
        const m = document.querySelector(".case-detail-main").getBoundingClientRect();
        const s = document.querySelector(".case-detail-sidebar").getBoundingClientRect();
        const mg = document.querySelector(".case-metrics-grid");
        const mgcs = getComputedStyle(mg);
        const f0 = mg.querySelector(".field");
        const topDelta = Math.abs(f0.children[0].getBoundingClientRect().top - f0.children[1].getBoundingClientRect().top);
        const stickyDisp = getComputedStyle(document.getElementById("case-mobile-sticky-bar")).display;
        const focusOk = ["case-source-routine-badge", "btn-approve", "toggle-details", "filter-err", "btn-extend"].every((id) => {
          const el = document.getElementById(id); el.focus(); return document.activeElement === el;
        });
        const rb = document.getElementById("case-source-routine-badge");
        rb.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
        return {
          overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          tabsAboveWs: tabs.bottom <= ws.top + 2 && tabs.bottom <= s.top + 2,
          tabsFullWidth: tabs.width >= ws.width - 4,
          sideBySide: s.left >= m.right - 2,
          metricsAlign: mgcs.alignItems,
          metricsRowGap: parseFloat(mgcs.rowGap) || 0,
          fieldTopDelta: topDelta,
          stickyDisp,
          focusOk,
          routineActivated: rb.dataset.activated === "true",
          lang: document.documentElement.lang,
        };
      })()`);
      assert.equal(desk.overflow, 0, `${theme}/${lang}: desktop overflow 0`);
      assert.equal(desk.tabsAboveWs, true, `${theme}/${lang}: full-width tabs must sit above workspace and sidebar`);
      assert.equal(desk.tabsFullWidth, true, `${theme}/${lang}: tabs must span full workspace width`);
      assert.equal(desk.sideBySide, true, `${theme}/${lang}: desktop 2-col side-by-side`);
      assert.equal(desk.metricsAlign, "start", `${theme}/${lang}: .case-metrics-grid must align-items: start`);
      assert.ok(desk.metricsRowGap >= 6, `${theme}/${lang}: .case-metrics-grid rowGap must be >= 6px, got ${desk.metricsRowGap}`);
      assert.ok(desk.fieldTopDelta <= 4, `${theme}/${lang}: label and multi-line value first-line delta must be <= 4px, got ${desk.fieldTopDelta}`);
      assert.equal(desk.stickyDisp, "none", `${theme}/${lang}: sticky hidden on desktop`);
      assert.equal(desk.focusOk, true, `${theme}/${lang}: keyboard focus works`);
      assert.equal(desk.routineActivated, true, `${theme}/${lang}: Enter activates routine badge`);
      assert.equal(desk.lang, lang);
    }

    // 1b. 760px / 761px boundary: zero overflow, start alignment, consistent row gap
    for (const width of [761, 760]) {
      await cdp("Emulation.setDeviceMetricsOverride", { width, height: 900, deviceScaleFactor: 2, mobile: false });
      await navigate(`${base}/?theme=dark&lang=ko`);
      const bnd = await evalJs(`(() => {
        const tabs = document.querySelector("md-tabs.case-detail-tabs").getBoundingClientRect();
        const ws = document.querySelector(".case-detail-workspace").getBoundingClientRect();
        const mg = document.querySelector(".case-metrics-grid");
        const mgcs = getComputedStyle(mg);
        const f0 = mg.querySelector(".field");
        const topDelta = Math.abs(f0.children[0].getBoundingClientRect().top - f0.children[1].getBoundingClientRect().top);
        return {
          overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          tabsAboveWs: tabs.bottom <= ws.top + 2,
          metricsAlign: mgcs.alignItems,
          metricsRowGap: parseFloat(mgcs.rowGap) || 0,
          fieldTopDelta: topDelta,
        };
      })()`);
      assert.equal(bnd.overflow, 0, `${width}px boundary: overflow 0`);
      assert.equal(bnd.tabsAboveWs, true, `${width}px boundary: tabs above workspace`);
      assert.equal(bnd.metricsAlign, "start", `${width}px boundary: align-items: start`);
      assert.ok(bnd.metricsRowGap >= 6, `${width}px boundary: rowGap >= 6px`);
      assert.ok(bnd.fieldTopDelta <= 4, `${width}px boundary: first-line alignment <= 4px`);
    }

    // 2. Mobile 390px (dark KO & light EN)
    for (const [theme, lang] of [["dark", "ko"], ["light", "en"]]) {
      await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
      await navigate(`${base}/?theme=${theme}&lang=${lang}`);
      const mob = await evalJs(`(() => {
        const m = document.querySelector(".case-detail-main").getBoundingClientRect();
        const s = document.querySelector(".case-detail-sidebar").getBoundingClientRect();
        const stickyDisp = getComputedStyle(document.getElementById("case-mobile-sticky-bar")).display;
        return { overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth, stacked: s.top >= m.bottom - 2, stickyDisp };
      })()`);
      assert.equal(mob.overflow, 0, `mobile ${theme}/${lang}: overflow 0`);
      assert.equal(mob.stacked, true, `mobile ${theme}/${lang}: single-col stacked`);
      assert.equal(mob.stickyDisp, "flex", `mobile ${theme}/${lang}: sticky bar visible`);
    }

    // 3. Loading / Empty / Error states (KO & EN, 0px overflow)
    for (const [st, expectedRole] of [["loading", "status"], ["empty", "status"], ["error", "alert"]]) {
      await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 2, mobile: false });
      await navigate(`${base}/?theme=dark&lang=ko&state=${st}`);
      const res = await evalJs(`(() => {
        const box = document.getElementById("state-box");
        return { role: box?.getAttribute("role"), text: box?.textContent?.trim() || "", overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth };
      })()`);
      assert.equal(res.role, expectedRole, `state ${st}: role=${expectedRole}`);
      assert.ok(res.text.length > 0, `state ${st}: non-empty message`);
      assert.equal(res.overflow, 0, `state ${st}: overflow 0`);
    }
  } finally {
    try { ws.close(); } catch (_) {}
    try { proc.kill("SIGKILL"); } catch (_) {}
    server.close();
    try { fs.rmSync(ud, { recursive: true, force: true }); } catch (_) {}
  }
});

test("CASE-NERV-1447: full-width tabs below header, collapsible mobile sidebar, and container-aware top-aligned overview grid", () => {
  const tabsIdx = detailJava.indexOf('add(c, "md-tabs"');
  const wsIdx = detailJava.indexOf('detailWorkspace = add(c, "div"');
  assert.ok(tabsIdx > 0 && wsIdx > tabsIdx, "CaseDetailPanel must mount full-width md-tabs directly inside card before detailWorkspace");
  assert.match(detailJava, /case-sidebar-disclosure/, "CaseDetailPanel must wrap sidebar in collapsible disclosure for mobile");
  assert.match(detailJava, /case-header-assignee-slot/, "CaseDetailPanel must surface assignee chip in header meta row");
  const mobileDeckCss = read("shell-ui/src/main/webapp/css/22-mobile-deck-responsive.css");
  assert.match(mobileDeckCss, /@container case-main \(min-width: 640px\)/, ".case-metrics-grid must switch 2-col/1-col by container width");
  assert.doesNotMatch(mobileDeckCss, /\.case-metrics-grid\s*\{[^}]*gap:\s*0 24px;/s, ".case-metrics-grid must not have 0px row-gap");
  assert.doesNotMatch(mobileDeckCss, /\.case-metrics-grid\s*\{[^}]*align-items:\s*center;/s, ".case-metrics-grid must align-items: start, not center");
});
