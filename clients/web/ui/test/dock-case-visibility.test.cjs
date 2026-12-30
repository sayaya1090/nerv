const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "..", "..", "..", "..");
const read = (rel) => fs.readFileSync(path.join(repoRoot, rel), "utf8");

function makeMockElement(tag = "div") {
  const children = [];
  const attrs = Object.create(null);
  const classes = new Set();
  const listeners = Object.create(null);
  const el = {
    tagName: tag.toUpperCase(),
    id: "",
    className: "",
    textContent: "",
    title: "",
    hidden: false,
    dataset: Object.create(null),
    children,
    classList: {
      add: (...cs) => cs.forEach(c => classes.add(c)),
      remove: (...cs) => cs.forEach(c => classes.delete(c)),
      toggle: (c, f) => (f ? classes.add(c) : classes.delete(c)),
      contains: (c) => classes.has(c)
    },
    setAttribute: (k, v) => { attrs[k] = String(v); },
    getAttribute: (k) => attrs[k],
    append: (...nodes) => {
      for (const n of nodes) {
        if (n && typeof n === "object") {
          n.parentNode = el;
          children.push(n);
        }
      }
    },
    replaceChildren: (...nodes) => {
      children.length = 0;
      el.append(...nodes);
    },
    remove: () => {
      if (el.parentNode) {
        const idx = el.parentNode.children.indexOf(el);
        if (idx >= 0) el.parentNode.children.splice(idx, 1);
      }
    },
    addEventListener: (ev, fn) => {
      (listeners[ev] ||= []).push(fn);
    },
    click: () => {
      for (const fn of (listeners.click || [])) fn({ preventDefault() {} });
    }
  };
  return el;
}

function loadVisibilityRuntime(overrides = {}) {
  const modelSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/47-agent-dock-model.js");
  const src = read("clients/web/ui/shell-ui/src/main/webapp/js/48-agent-dock-render.js");
  const start = src.indexOf("// --- CASE-NERV-738:");
  const end = src.indexOf("if (typeof window !== \"undefined\") {", start);
  assert.ok(start > 0 && end > start, "CASE-NERV-738 block must exist in 48-agent-dock-render.js");

  const domById = Object.create(null);
  const registerEl = (id, tag = "div") => {
    const el = makeMockElement(tag);
    el.id = id;
    domById[id] = el;
    return el;
  };
  const bodyEl = makeMockElement("body");
  const openedDrawerFocus = [];

  const ctx = Object.assign({
    document: {
      createElement: (tag) => makeMockElement(tag),
      body: bodyEl
    },
    $: (id) => domById[id] || null,
    t: (_k, fb, vars) => {
      let out = fb;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) {
          out = out.replace(new RegExp("\\{" + k + "\\}", "g"), String(v));
        }
      }
      return out;
    },
    dockSeatId: "seat-1",
    dockSeats: [{seat_id: "seat-1", model: "gemini-2.5-pro", delegate: "magi", folder: "/Users/dev/repos/nerv"}],
    dockCaseRuns: [],
    dockFocused: null,
    dockBusy$: { getValue: () => false, subscribe: () => {} },
    inboxState$: { getValue: () => ({ payloadText: "" }), subscribe: () => {} },
    getDockMessages: () => [],
    activeDockSessionIdForSeat: () => "sess-1",
    getSessionControlEntry: () => ({ context_ratio: 0.42 }),
    resolveCompactionContextLimit: () => 200000,
    openInboxDrawer: (focusId) => { openedDrawerFocus.push(focusId); }
  }, overrides);

  vm.runInNewContext(
    `${modelSrc}
    ${src.slice(start, end)}
    this.patchStageStrip = patchStageStrip;
    this.syncDockFactsBar = syncDockFactsBar;
    this.syncGlobalTurnbar = syncGlobalTurnbar;
    this.setCaseTurnActive = setCaseTurnActive;
    this.syncDockPendingInboxBanner = syncDockPendingInboxBanner;`,
    ctx
  );
  return { ctx, registerEl, bodyEl, openedDrawerFocus };
}

test("CASE-NERV-738: patchStageStrip patches step status and label in-place without recreating DOM nodes", () => {
  const { ctx } = loadVisibilityRuntime();
  const container = makeMockElement("div");

  ctx.patchStageStrip(container, [
    {key: "s1", title: "원인 조사", status: "in_progress"},
    {key: "s2", title: "코드 수정", status: "pending"}
  ]);
  assert.equal(container.hidden, false);
  const s1NodeBefore = container._stageStripNodes.get("s1").node;
  const s2NodeBefore = container._stageStripNodes.get("s2").node;
  assert.equal(s1NodeBefore.dataset.status, "running");
  assert.equal(s2NodeBefore.dataset.status, "waiting");

  // Patch update: s1 -> done, s2 -> in_progress (DOM nodes must be identical references!)
  ctx.patchStageStrip(container, [
    {key: "s1", title: "원인 조사", status: "done"},
    {key: "s2", title: "코드 수정 (진행)", status: "in_progress"}
  ]);
  assert.strictEqual(container._stageStripNodes.get("s1").node, s1NodeBefore, "s1 node must be patched in place");
  assert.strictEqual(container._stageStripNodes.get("s2").node, s2NodeBefore, "s2 node must be patched in place");
  assert.equal(s1NodeBefore.dataset.status, "done");
  assert.equal(s2NodeBefore.dataset.status, "running");
  assert.equal(container._stageStripNodes.get("s2").label.textContent, "코드 수정 (진행)");
  assert.equal(container._stageStripNodes.get("__start__").node.dataset.status, "done");
  assert.equal(container._stageStripNodes.get("__end__").node.dataset.status, "waiting");
});

test("CASE-NERV-738: syncDockFactsBar renders model, context %, cache %, folder, and connection status", () => {
  const { ctx, registerEl } = loadVisibilityRuntime({
    getDockMessages: () => [{ cacheUsage: { input_tokens: 10000, read_tokens: 7500, last_input_tokens: 84000 } }]
  });
  const bar = registerEl("dock-facts-bar");
  registerEl("stream");

  ctx.syncDockFactsBar();
  assert.equal(bar.hidden, false);
  const byFact = Object.fromEntries(bar.children.map(c => [c.dataset.fact, c.children[1].textContent]));
  assert.equal(byFact.model, "gemini-2.5-pro");
  assert.equal(byFact.context, "42%");
  assert.equal(byFact.cache, "75%");
  assert.equal(byFact.folder, "…/repos/nerv");
  assert.equal(byFact.conn, "연결됨");
});

test("CASE-NERV-738: dock pending inbox banner connects to #inbox-drawer with decision focus and global turnbar toggles", () => {
  const payload = JSON.stringify({
    items: [
      {decision_id: "dec_42", case_id: "CASE-99", kind: "agent_clarify", title: "권한 확인 필요", resolved: false}
    ],
    assignees: {dec_42: "seat-1"}
  });
  const { ctx, registerEl, bodyEl, openedDrawerFocus } = loadVisibilityRuntime({
    inboxState$: { getValue: () => ({ payloadText: payload }), subscribe: () => {} }
  });
  const banner = registerEl("dock-pending-inbox-banner");
  const textEl = registerEl("dock-pending-inbox-text", "span");
  const btn = registerEl("dock-open-inbox-drawer-btn", "button");
  const turnbar = registerEl("global-turnbar");

  ctx.syncDockPendingInboxBanner();
  assert.equal(banner.hidden, false);
  assert.match(textEl.textContent, /결재 대기 1건/);
  assert.match(textEl.textContent, /권한 확인 필요/);

  btn.click();
  assert.deepEqual(openedDrawerFocus, ["dec_42"]);

  ctx.setCaseTurnActive(true);
  assert.equal(turnbar.hidden, false);
  assert.equal(bodyEl.classList.contains("is-turn-active"), true);
  // CASE-NERV-1133: local progress indicators suppress #global-turnbar duplication
  const confirmWrap = registerEl("confirm-progress-wrap");
  confirmWrap.hidden = false;
  ctx.syncGlobalTurnbar();
  assert.equal(turnbar.hidden, true, "confirm modal progress must suppress #global-turnbar");
  confirmWrap.hidden = true;
  const pageProg = registerEl("page-progress");
  pageProg.hidden = false;
  ctx.syncGlobalTurnbar();
  assert.equal(turnbar.hidden, true, "#page-progress must suppress #global-turnbar");
  pageProg.hidden = true;
  ctx.syncGlobalTurnbar();
  assert.equal(turnbar.hidden, false, "#global-turnbar restores when local progress clears and turn is still active");
  ctx.setCaseTurnActive(false);
  assert.equal(turnbar.hidden, true);
  assert.equal(bodyEl.classList.contains("is-turn-active"), false);
});

test("CASE-NERV-1133: #page-progress is scoped to initial route transitions and excluded from confirm modal progress", () => {
  const navJs = read("clients/web/ui/shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const confirmJs = read("clients/web/ui/shell-ui/src/main/webapp/js/08-confirm-and-toast.js");
  const bootJs = read("clients/web/ui/shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");

  assert.match(navJs, /isInitialRouteTransition && !opts\.refreshing && !opts\.livePulse/);
  const startConfirmBody = confirmJs.match(/function startConfirmProgress\(action\) \{[\s\S]*?\n  \}/);
  assert.ok(startConfirmBody, "startConfirmProgress must exist");
  assert.doesNotMatch(startConfirmBody[0], /pageProg\.hidden\s*=\s*false/, "startConfirmProgress must not duplicate #page-progress");
  assert.match(bootJs, /setCaseTurnActive\(false\);\s*if \(typeof hideProgress === "function"\) hideProgress\(\);/);
});

test("CASE-NERV-738: HTML, CSS, GWT bridge, CaseDetailPanel, and KO/EN i18n are wired cleanly", () => {
  const html = read("clients/web/ui/shell-ui/src/main/webapp/index.html");
  const hostJava = read("clients/web/ui/nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  const detailJava = read("clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseDetailPanel.java");
  const consoleJs = read("clients/web/ui/shell-ui/src/main/webapp/console.js");
  const consoleCss = read("clients/web/ui/shell-ui/src/main/webapp/console.css");
  const ko = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.en.json"));

  assert.match(html, /id="global-turnbar"/);
  assert.match(html, /id="dock-facts-bar"/);
  assert.match(html, /id="dock-stage-strip"/);
  assert.match(html, /id="dock-pending-inbox-banner"/);
  assert.match(html, /id="dock-open-inbox-drawer-btn"/);
  assert.match(hostJava, /public static native void patchStageStrip\(/);
  assert.match(hostJava, /public static native void setCaseTurnActive\(/);
  assert.match(detailJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.patchStageStrip\(/);
  assert.match(detailJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.setCaseTurnActive\(/);
  assert.match(consoleJs, /function patchStageStrip\(/);
  assert.match(consoleCss, /\.global-turnbar\s*\{/);
  assert.match(consoleCss, /\.nerv-stage-strip\s*\{/);
  assert.match(consoleCss, /\.dock-facts-bar\s*\{/);
  assert.match(consoleCss, /\.dock-pending-inbox-banner\s*\{/);

  for (const key of [
    "dock.facts.aria",
    "dock.facts.model",
    "dock.facts.context",
    "dock.facts.cache",
    "dock.facts.folder",
    "dock.facts.status",
    "dock.stageStrip.aria",
    "dock.stageStrip.start",
    "dock.stageStrip.end",
    "dock.pendingInbox.openDrawer",
    "dock.pendingInbox.single",
    "dock.pendingInbox.multi",
    "shell.turnbar.running"
  ]) {
    assert.ok(ko[key], `missing ko key: ${key}`);
    assert.ok(en[key], `missing en key: ${key}`);
  }
});
