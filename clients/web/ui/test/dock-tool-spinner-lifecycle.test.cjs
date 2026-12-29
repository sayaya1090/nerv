"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const webappDir = path.resolve(__dirname, "../shell-ui/src/main/webapp");

function makeFakeElement(tag) {
  const el = {
    tagName: String(tag || "div").toUpperCase(),
    className: "",
    textContent: "",
    dataset: {},
    attributes: {},
    children: [],
    open: false,
    isConnected: true,
    classList: {
      add(...cls) {
        const cur = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
        for (const c of cls) cur.add(c);
        el.className = Array.from(cur).join(" ");
      },
      remove(...cls) {
        const cur = new Set(String(el.className || "").split(/\s+/).filter(Boolean));
        for (const c of cls) cur.delete(c);
        el.className = Array.from(cur).join(" ");
      },
      contains(c) {
        return String(el.className || "").split(/\s+/).includes(c);
      }
    },
    setAttribute(k, v) { el.attributes[k] = String(v); },
    getAttribute(k) { return el.attributes[k] ?? null; },
    addEventListener() {},
    append(...nodes) {
      for (const n of nodes) {
        if (n && typeof n === "object") {
          n.parentNode = el;
          el.children.push(n);
        } else if (n != null) {
          el.children.push({tagName: "#TEXT", textContent: String(n), children: []});
        }
      }
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const ch of node.children || []) {
          if (matchesSel(ch, sel)) out.push(ch);
          walk(ch);
        }
      };
      walk(el);
      return out;
    },
    querySelector(sel) {
      return el.querySelectorAll(sel)[0] || null;
    }
  };
  return el;
}

function matchesSel(node, sel) {
  if (!node || !node.tagName || node.tagName === "#TEXT") return false;
  if (sel.startsWith(".")) {
    const classes = sel.slice(1).split(".");
    const nodeCls = String(node.className || "").split(/\s+/).filter(Boolean);
    return classes.every(c => nodeCls.includes(c));
  }
  return node.tagName.toLowerCase() === sel.toLowerCase();
}

function loadDockSpinnerHelpers() {
  const modelSrc = fs.readFileSync(path.join(webappDir, "js/47-agent-dock-model.js"), "utf8");
  const coreSrc = fs.readFileSync(path.join(webappDir, "js/30-agent-dock-core.js"), "utf8");
  const fmtSrc = fs.readFileSync(path.join(webappDir, "js/41-dock-activity-format.js"), "utf8");
  const renderSrc = fs.readFileSync(path.join(webappDir, "js/48-agent-dock-render.js"), "utf8");

  const extractFn = (src, name) => {
    const re = new RegExp(`^  function ${name}\\s*\\(`, "m");
    const m = re.exec(src);
    assert.ok(m, `could not find function ${name}`);
    const endIdx = src.indexOf("\n  }\n", m.index);
    assert.ok(endIdx > m.index, `unclosed function ${name}`);
    return src.slice(m.index, endIdx + 4);
  };

  const sandbox = {
    document: { createElement: makeFakeElement },
    setTimeout: () => 0,
    t: (_key, fallback) => fallback,
    renderDockMarkdown: (el, text) => { el.textContent = String(text || ""); },
    renderMdToolArgs: (el, args) => { el.textContent = String(args || ""); },
    summarizeToolArgsPreview: (args) => String(args || "").slice(0, 60),
    renderDockHarnessCard: (blk) => {
      const el = makeFakeElement("div");
      el.className = "dock-harness-row";
      el.textContent = blk.text || "";
      return el;
    },
    renderDockCompactionCard: (active, detail) => {
      const el = makeFakeElement("div");
      el.className = active ? "dock-compaction is-active" : "dock-compaction";
      el.dataset.active = active ? "1" : "0";
      el.textContent = detail || "";
      return el;
    },
    dockSeatId: "seat-ui"
  };

  const code = [
    modelSrc,
    extractFn(coreSrc, "parseLiveRunStream"),
    extractFn(fmtSrc, "parseToolCallLine"),
    extractFn(fmtSrc, "createDockFold"),
    extractFn(fmtSrc, "createDockActivityGroup"),
    extractFn(renderSrc, "mergeToolBlockItems"),
    extractFn(renderSrc, "normalizeActivityBlocks"),
    extractFn(renderSrc, "renderActivityBlocks"),
    extractFn(renderSrc, "renderDockMessageStreamContent"),
    "module.exports = { parseLiveRunStream, normalizeActivityBlocks, createDockFold, createDockActivityGroup, renderActivityBlocks, renderDockMessageStreamContent };"
  ].join("\n\n");

  const ctx = vm.createContext({ ...sandbox, module: { exports: {} } });
  vm.runInContext(code, ctx);
  return ctx.module.exports;
}

test("parseLiveRunStream: matches tool:done by name fallback even when callId mismatches", () => {
  const { parseLiveRunStream } = loadDockSpinnerHelpers();
  const raw = [
    "[tool:start] read_file#call-1 {\"path\":\"a.js\"}",
    "[thinking] inspecting contents",
    "[tool:done] read_file#call-other => ok"
  ].join("\n");
  const parsed = parseLiveRunStream(raw);
  assert.equal(parsed.turnState.runningTools.length, 0);
  const toolBlocks = parsed.blocks.filter(b => b.kind === "tool");
  assert.equal(toolBlocks.length, 1);
  assert.equal(toolBlocks[0].items.length, 1);
  assert.equal(toolBlocks[0].items[0].status, "done");
});

test("parseLiveRunStream: closes unclosed running tools when answer text begins", () => {
  const { parseLiveRunStream } = loadDockSpinnerHelpers();
  const raw = [
    "[tool:start] search_code#call-9 {\"q\":\"spinner\"}",
    "Here is the final answer."
  ].join("\n");
  const parsed = parseLiveRunStream(raw);
  assert.equal(parsed.turnState.runningTools.length, 0);
  const toolBlocks = parsed.blocks.filter(b => b.kind === "tool");
  assert.equal(toolBlocks[0].items[0].status, "done");
});

test("parseLiveRunStream: updates matching running subagent in-place on done/fail without duplicate block", () => {
  const { parseLiveRunStream } = loadDockSpinnerHelpers();
  const raw = [
    "[subagent:start] QA Reviewer | checking mobile layout",
    "[thinking] waiting for reviewer",
    "[subagent:done] QA Reviewer | verified"
  ].join("\n");
  const parsed = parseLiveRunStream(raw);
  assert.equal(parsed.turnState.activeSubagent, "");
  const subs = parsed.blocks.filter(b => b.kind === "subagent");
  assert.equal(subs.length, 1);
  assert.equal(subs[0].status, "done");
  assert.equal(subs[0].detail, "verified");
});

test("normalizeActivityBlocks: merges split tool blocks across thinking/harness boundaries", () => {
  const { normalizeActivityBlocks } = loadDockSpinnerHelpers();
  const blocks = [
    { kind: "tool", lines: ["[tool:start] read_file#t1 {\"path\":\"x.js\"}"] },
    { kind: "thinking", text: "analyzing" },
    { kind: "tool", lines: ["[tool:done] read_file#t1 => done"] }
  ];
  const out = normalizeActivityBlocks(blocks, { isLive: true, cancelled: false });
  const toolBlocks = out.filter(b => b.kind === "tool");
  assert.equal(toolBlocks.length, 1);
  assert.equal(toolBlocks[0].items[0].status, "done");
  assert.equal(toolBlocks[0].items[0].running, false);
});

test("renderDockMessageStreamContent: stops all spinners and marks cancelled on _stopping / cancelled / interrupted", () => {
  const { renderDockMessageStreamContent } = loadDockSpinnerHelpers();
  const streamBlocks = [
    { kind: "tool", items: [{ name: "run_command", callId: "c1", status: "running", failed: false }] },
    { kind: "subagent", status: "running", role: "Codebase Researcher", detail: "scanning" },
    { kind: "compaction", active: true, detail: "4000 chars" }
  ];

  // 1) Active live turn: spinners are present
  const liveHost = makeFakeElement("div");
  renderDockMessageStreamContent(liveHost, { pending: true, _stopping: false, streamBlocks }, { isLive: true, isCancelled: false });
  assert.ok(liveHost.querySelectorAll(".dock-activity-spinner").length >= 2, "live running turn should show spinners");

  // 2) User clicked stop (_stopping: true): 0 spinners, cancelled status
  const stoppingHost = makeFakeElement("div");
  renderDockMessageStreamContent(stoppingHost, { pending: true, _stopping: true, streamBlocks }, { isLive: false, isCancelled: true });
  assert.equal(stoppingHost.querySelectorAll(".dock-activity-spinner").length, 0, "_stopping must stop all spinners");
  const grp = stoppingHost.querySelector(".dock-activity-group");
  assert.equal(grp.dataset.status, "cancelled");
  assert.equal(stoppingHost.querySelectorAll(".dock-mk.cancelled").length, 2, "group and tool fold should render cancelled marker");
  const subRow = stoppingHost.querySelector(".dock-subagent-row");
  assert.ok(subRow.className.includes("is-cancelled"), "subagent row should show cancelled class");
  assert.equal(stoppingHost.querySelector(".dock-compaction").dataset.active, "0", "compaction must not stay active");

  // 3) Finalized cancelled turn (pending: false, status: 'cancelled'): 0 spinners, cancelled status
  const cancelledHost = makeFakeElement("div");
  renderDockMessageStreamContent(cancelledHost, { pending: false, status: "cancelled", streamBlocks }, { isLive: false, isCancelled: true });
  assert.equal(cancelledHost.querySelectorAll(".dock-activity-spinner").length, 0);
  assert.equal(cancelledHost.querySelector(".dock-activity-group").dataset.status, "cancelled");
  assert.equal(cancelledHost.querySelector(".dock-fold").dataset.status, "cancelled");
  assert.equal(cancelledHost.querySelector(".dock-mk.ok"), null, "cancelled tool must not show ok checkmark");
});

test("renderDockMessageStreamContent: completed turn with lingering running subagent/tool shows 0 spinners and done status", () => {
  const { renderDockMessageStreamContent } = loadDockSpinnerHelpers();
  const streamBlocks = [
    { kind: "tool", items: [{ name: "read_file", callId: "c2", status: "running", failed: false }] },
    { kind: "subagent", status: "running", role: "Explorer", detail: "done" }
  ];
  const host = makeFakeElement("div");
  renderDockMessageStreamContent(host, { pending: false, status: "done", streamBlocks }, { isLive: false, isCancelled: false });
  assert.equal(host.querySelectorAll(".dock-activity-spinner").length, 0);
  assert.equal(host.querySelector(".dock-activity-group").dataset.status, "done");
  assert.ok(host.querySelector(".dock-subagent-row").className.includes("is-done"));
});
