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
    "cases.sidebar.aria", "cases.sidebar.status", "cases.sidebar.session",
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

test("CASE-NERV-1329 (Browser): desktop 2-col layout and mobile 390px single-col + sticky bar render cleanly in light/dark", async (t) => {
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
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
    res.end(`<!doctype html><html lang="ko" color-theme="${theme}"><head>
      <meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
      <link rel="stylesheet" href="/all.css">
    </head><body style="padding:16px;background:var(--md-sys-color-surface);">
      <article class="case-detail-shell">
        <div class="case-detail-header-band">
          <div class="case-header-meta-row">
            <div class="case-lineage-slot">CASE-457 · PR #1334 · v0.10.109</div>
            <div id="case-primary-cta-bar" class="case-primary-cta-bar"><button class="case-log-tool-btn is-active">인라인 결정</button></div>
          </div>
        </div>
        <div class="case-detail-workspace" data-layout="2col">
          <div class="case-detail-main">
            <div id="case-inline-decision-slot" class="case-inline-decision-slot">
              <section class="case-inline-decision-card">
                <div class="case-inline-decision-head"><strong>대기 중인 결정 (1)</strong><button class="case-inline-link-btn">수신함에서 결정하기</button></div>
                <div class="case-inline-decision-item"><div>릴리즈 후보 포함 승인 요청</div><div class="case-inline-decision-options"><button class="case-log-tool-btn is-active">승인</button><button class="case-log-tool-btn">반려</button></div></div>
              </section>
            </div>
            <div class="case-details-box">
              <div class="case-details-head"><strong>케이스 상세 요구사항</strong><button id="toggle-details" class="case-details-toggle" aria-expanded="false">펼치기</button></div>
              <div id="details-body" class="case-details-body is-clamped">줄1\n줄2\n줄3\n줄4\n줄5\n줄6\n줄7\n줄8</div>
            </div>
            <div class="agent-output-feed">
              <div class="agent-output-feed-head">
                <div class="agent-output-feed-title">실행 상세</div>
                <div class="agent-output-feed-tools">
                  <button class="case-log-tool-btn is-active" data-log-filter="all">전체</button>
                  <button class="case-log-tool-btn" data-log-filter="errors">오류·결론만</button>
                  <button class="case-log-tool-btn is-active" data-log-follow="true">Follow</button>
                </div>
              </div>
            </div>
          </div>
          <aside class="case-detail-sidebar">
            <section class="case-sidebar-card">
              <div class="case-sidebar-head"><span class="case-sidebar-eyebrow">상태 요약</span><span class="case-sidebar-state-badge">결정 대기</span></div>
              <div class="case-sidebar-budget">
                <div class="case-budget-meter"><div class="case-budget-meter-head"><span>시간 예산</span><strong>36 / 45m</strong></div><div class="case-budget-track"><div class="case-budget-fill is-warn" style="width:80%"></div></div></div>
                <button class="case-sidebar-extend-btn">+15분 연장</button>
              </div>
            </section>
            <section class="case-sidebar-card case-sidebar-peers">
              <span class="case-sidebar-eyebrow">피어 협업</span>
              <div class="case-peer-row"><span>CASE-peer-01 · 코어 시스템</span><span class="case-sidebar-pill is-ok">완료</span></div>
            </section>
          </aside>
        </div>
        <div id="case-mobile-sticky-bar" class="case-mobile-sticky-bar"><button class="case-log-tool-btn is-active">결정하기</button></div>
      </article>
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

  try {
    // Desktop 1440px (dark)
    await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 2, mobile: false });
    await cdp("Page.navigate", { url: base + "/?theme=dark" });
    await new Promise((r) => setTimeout(r, 400));
    const desk = await evalJs(`(() => {
      const m = document.querySelector(".case-detail-main").getBoundingClientRect();
      const s = document.querySelector(".case-detail-sidebar").getBoundingClientRect();
      const stickyDisp = getComputedStyle(document.getElementById("case-mobile-sticky-bar")).display;
      return { overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth, sideBySide: s.left >= m.right - 2, stickyDisp };
    })()`);
    assert.equal(desk.overflow, 0);
    assert.equal(desk.sideBySide, true, "Desktop >= 1080px must render 2-column side-by-side layout");
    assert.equal(desk.stickyDisp, "none", "Mobile sticky bar must be hidden on desktop");

    // Mobile 390px (light)
    await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await cdp("Page.navigate", { url: base + "/?theme=light" });
    await new Promise((r) => setTimeout(r, 400));
    const mob = await evalJs(`(() => {
      const m = document.querySelector(".case-detail-main").getBoundingClientRect();
      const s = document.querySelector(".case-detail-sidebar").getBoundingClientRect();
      const stickyDisp = getComputedStyle(document.getElementById("case-mobile-sticky-bar")).display;
      return { overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth, stacked: s.top >= m.bottom - 2, stickyDisp };
    })()`);
    assert.equal(mob.overflow, 0, "Mobile 390px must have zero horizontal overflow");
    assert.equal(mob.stacked, true, "Mobile 390px must stack sidebar below main column");
    assert.equal(mob.stickyDisp, "flex", "Mobile sticky bar must be visible on 390px");
  } finally {
    try { ws.close(); } catch (_) {}
    try { proc.kill("SIGKILL"); } catch (_) {}
    server.close();
    try { fs.rmSync(ud, { recursive: true, force: true }); } catch (_) {}
  }
});
