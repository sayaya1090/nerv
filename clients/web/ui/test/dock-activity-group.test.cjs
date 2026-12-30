"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "../../../../");
const consoleJsPath = path.join(repoRoot, "clients/web/ui/shell-ui/src/main/webapp/console.js");
const consoleCssPath = path.join(repoRoot, "clients/web/ui/shell-ui/src/main/webapp/console.css");

function makeFakeElement(tag) {
  const el = {
    tagName: String(tag || "div").toUpperCase(),
    className: "",
    textContent: "",
    open: false,
    dataset: {},
    attrs: {},
    children: [],
    listeners: {},
    classList: {
      contains(c) { return String(el.className || "").split(/\s+/).includes(c); },
      add(c) { if (!this.contains(c)) el.className = (el.className ? el.className + " " : "") + c; },
    },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] || ""; },
    append(...nodes) { for (const n of nodes) if (n != null) this.children.push(n); },
    addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); },
    dispatch(ev) { for (const fn of this.listeners[ev] || []) fn(); },
  };
  return el;
}

function findAll(root, pred, out = []) {
  if (!root || typeof root !== "object") return out;
  if (pred(root)) out.push(root);
  for (const ch of root.children || []) findAll(ch, pred, out);
  return out;
}

function loadActivityHelpers() {
  const src = fs.readFileSync(consoleJsPath, "utf8");
  const start = src.indexOf("function splitThinkingFromText(");
  const end = src.indexOf("function fmtCompactTok(", start);
  assert.ok(start > 0 && end > start, "could not locate activity group helpers in console.js");
  const snippet = src.slice(start, end);

  const timers = [];
  const sandbox = {
    document: { createElement: (tag) => makeFakeElement(tag) },
    t: (_k, fb) => fb,
    setTimeout: (fn) => { timers.push(fn); return timers.length; },
    renderDockMarkdown: (parent, md) => {
      const p = makeFakeElement("p");
      p.textContent = String(md || "");
      parent.append(p);
    },
    renderMdToolArgs: (parent, raw) => {
      const pre = makeFakeElement("pre");
      pre.className = "md-tool-args";
      pre.textContent = String(raw || "");
      parent.append(pre);
    },
  };
  vm.runInNewContext(
    `${snippet}\nthis.__exports = { createDockFold, createDockActivityGroup, parseToolCallLine };`,
    sandbox
  );
  return {
    ...sandbox.__exports,
    flushTimers: () => { while (timers.length) timers.shift()(); },
  };
}

test("CASE-NERV-759: activity group renders running spinner -> done checkmark -> failed X and preserves _foldState", () => {
  const { createDockActivityGroup, flushTimers } = loadActivityHelpers();
  const foldState = Object.create(null);

  // 1) Running state: collapsed by default, shows spinner + live tool name
  const runningGrp = createDockActivityGroup({
    entries: [
      { kind: "thinking", text: "파일 구조를 확인합니다." },
      { kind: "tool", line: "[tool] read_file | {\"path\":\"a.go\"} => ok" },
      { kind: "tool", line: "[tool:start] edit_file | {\"path\":\"a.go\"}" },
    ],
    running: true,
    foldState,
    foldKey: "activity:0",
    elapsedSec: 4.2,
  });
  assert.equal(runningGrp.dataset.status, "running");
  assert.equal(runningGrp.open, false);
  const spinners = findAll(runningGrp, el => el.classList.contains("dock-activity-spinner"));
  assert.ok(spinners.length >= 1, "running group must show spinner");
  const runTitle = findAll(runningGrp, el => el.classList.contains("dock-activity-title"))[0];
  assert.match(runTitle.textContent, /작업 중 · edit_file/);

  // User expands the group during streaming -> _foldState records open=true
  flushTimers();
  runningGrp.open = true;
  runningGrp.dispatch("toggle");
  assert.equal(foldState["activity:0"], true);

  // 2) Re-render on completion: preserves user-opened state, transitions spinner -> ✓
  const doneGrp = createDockActivityGroup({
    entries: [
      { kind: "thinking", text: "파일 구조를 확인합니다." },
      { kind: "tool", line: "[tool] read_file | {\"path\":\"a.go\"} => ok" },
      { kind: "tool", line: "[tool:done] edit_file | {\"path\":\"a.go\"} => updated" },
      { kind: "harness", tag: "council", detail: "검토 힌트 반영" },
    ],
    running: false,
    foldState,
    foldKey: "activity:0",
    elapsedSec: 8.5,
  });
  assert.equal(doneGrp.dataset.status, "done");
  assert.equal(doneGrp.open, true, "re-render must preserve user-expanded state");
  const okMk = findAll(doneGrp, el => el.classList.contains("dock-mk") && el.classList.contains("ok"))[0];
  assert.ok(okMk, "done group must render .dock-mk.ok marker");
  assert.equal(okMk.textContent, "+");
  const doneTitle = findAll(doneGrp, el => el.classList.contains("dock-activity-title"))[0];
  assert.match(doneTitle.textContent, /도구 2회/);
  assert.match(doneTitle.textContent, /생각 1회/);
  assert.match(doneTitle.textContent, /개입 1회/);

  // 3) Failed state: fresh foldState is collapsed by default and shows fail marker + failure count
  const failGrp = createDockActivityGroup({
    entries: [
      { kind: "tool", line: "[tool:fail] run_command | {\"cmd\":\"go test\"} => exit 1" },
    ],
    running: false,
    foldState: Object.create(null),
    foldKey: "activity:0",
  });
  assert.equal(failGrp.dataset.status, "failed");
  assert.equal(failGrp.open, false);
  const failMk = findAll(failGrp, el => el.classList.contains("dock-mk") && el.classList.contains("fail"))[0];
  assert.ok(failMk, "failed group must render .dock-mk.fail marker");
  assert.equal(failMk.textContent, "!");
  const failTitle = findAll(failGrp, el => el.classList.contains("dock-activity-title"))[0];
  assert.match(failTitle.textContent, /실패 1/);
});

test("CASE-NERV-759: console.css includes NERV HUD styles, spinner, reduced-motion, and mobile rules for activity group", () => {
  const css = fs.readFileSync(consoleCssPath, "utf8");
  assert.match(css, /\.dock-activity-group\s*\{/);
  assert.match(css, /\.dock-activity-spinner\s*\{/);
  assert.match(css, /\.dock-harness-row\s*\{/);
  assert.match(css, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{[^}]*\.dock-activity-spinner/);
  assert.match(css, /@media\s*\(max-width:\s*720px\)\s*\{[^}]*\.dock-activity-summary/);
});
