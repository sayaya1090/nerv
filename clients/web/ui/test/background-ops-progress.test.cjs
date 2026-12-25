"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");

function read(rel) {
  return fs.readFileSync(path.join(uiRoot, rel), "utf8");
}

function makeClassList() {
  const set = new Set();
  return {
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    contains: (c) => set.has(c),
    toggle: (c, force) => {
      const next = force !== undefined ? Boolean(force) : !set.has(c);
      if (next) set.add(c);
      else set.delete(c);
      return next;
    }
  };
}

function makeFakeEl(tag = "div") {
  const el = {
    tagName: tag.toUpperCase(),
    className: "",
    classList: makeClassList(),
    dataset: {},
    hidden: false,
    disabled: false,
    textContent: "",
    children: [],
    attrs: {},
    listeners: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    addEventListener(ev, fn) { (this.listeners[ev] ||= []).push(fn); },
    append(...nodes) { this.children.push(...nodes); },
    replaceChildren(...nodes) { this.children = [...nodes]; }
  };
  return el;
}

test("CASE-NERV-710: #bg-ops-toggle / #bg-ops-popover markup, controller, and styles are wired", () => {
  const indexHtml = read("shell-ui/src/main/webapp/index.html");
  const actionsJs = read("shell-ui/src/main/webapp/js/08-confirm-and-actions.js");
  const decisionsJs = read("shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js");
  const consoleJs = read("shell-ui/src/main/webapp/console.js");
  const cssPart = read("shell-ui/src/main/webapp/css/18-domain-hubs-and-drawers.css");
  const consoleCss = read("shell-ui/src/main/webapp/console.css");

  assert.match(indexHtml, /id="bg-ops-toggle"/);
  assert.match(indexHtml, /id="bg-ops-popover"/);
  assert.match(indexHtml, /id="bg-ops-clear-done"/);
  assert.match(actionsJs, /const BG_OP_DONE_TTL_MS = 60 \* 1000;/);
  assert.match(actionsJs, /function finishBackgroundOp\(opKey, result = \{\}\)/);
  assert.match(actionsJs, /function clearCompletedBackgroundOps\(\)/);
  assert.match(decisionsJs, /startBackgroundOp\(bgOpKey,/);
  assert.match(decisionsJs, /finishBackgroundOp\(bgOpKey,/);
  assert.ok(consoleJs.includes("function finishBackgroundOp("));
  assert.match(cssPart, /\.bg-ops-toggle\.has-error\s*\{/);
  assert.match(cssPart, /\.bg-op-error-msg\s*\{/);
  assert.ok(consoleCss.includes(".bg-ops-popover"));
});

test("CASE-NERV-710: finishBackgroundOp retains done/error history, auto-prunes done after TTL, keeps errors until cleared", async () => {
  const actionsJs = read("shell-ui/src/main/webapp/js/08-confirm-and-actions.js");
  const start = actionsJs.indexOf("  const BG_OP_DONE_TTL_MS = 60 * 1000;");
  const end = actionsJs.indexOf("  let confirmProgressSub = null;", start);
  assert.ok(start >= 0 && end > start, "bg-ops block not found in 08-confirm-and-actions.js");
  const snippet = actionsJs.slice(start, end);

  const els = {
    "bg-ops-toggle": makeFakeEl("button"),
    "bg-ops-badge": makeFakeEl("span"),
    "bg-ops-popover": makeFakeEl("section"),
    "bg-ops-clear-done": makeFakeEl("button"),
    "bg-ops-list": makeFakeEl("div")
  };
  els["bg-ops-toggle"].hidden = true;
  els["bg-ops-popover"].hidden = true;

  const doc = {
    createElement: (tag) => makeFakeEl(tag),
    addEventListener: () => {}
  };
  const win = {};
  const navRoutes = [];

  const api = new Function(
    "rx", "$", "document", "window", "t", "go",
    snippet + "\nreturn { backgroundOpsMap, startBackgroundOp, updateBackgroundOp, finishBackgroundOp, dismissBackgroundOp, clearCompletedBackgroundOps };"
  )(
    null,
    (id) => els[id] || null,
    doc,
    win,
    (k, fb) => fb || k,
    (p) => navRoutes.push(p)
  );

  // 1. Done op stays in history immediately and auto-prunes after TTL
  api.startBackgroundOp("deploy:REL-1", { kind: "deploy", targetId: "REL-1", label: "Deploy REL-1" });
  assert.equal(api.backgroundOpsMap.get("deploy:REL-1").status, "running");
  assert.equal(els["bg-ops-toggle"].hidden, false);

  api.finishBackgroundOp("deploy:REL-1", { status: "done", message: "배포 완료", ttlMs: 35 });
  assert.equal(api.backgroundOpsMap.has("deploy:REL-1"), true, "done op must NOT be deleted immediately");
  assert.equal(api.backgroundOpsMap.get("deploy:REL-1").status, "done");
  assert.equal(els["bg-ops-clear-done"].disabled, false);

  await new Promise(r => setTimeout(r, 60));
  assert.equal(api.backgroundOpsMap.has("deploy:REL-1"), false, "done op must auto-prune after TTL");

  // 2. Error op stays persistently, marks toolbar toggle with .has-error, and clears on clearCompletedBackgroundOps while keeping running ops
  api.startBackgroundOp("merge_release_prs:REL-2", { kind: "merge_release_prs", targetId: "REL-2", label: "Merge REL-2" });
  api.startBackgroundOp("deploy:REL-3", { kind: "deploy", targetId: "REL-3", label: "Deploy REL-3" });
  api.finishBackgroundOp("merge_release_prs:REL-2", { status: "error", message: "PR conflict on #42" });

  await new Promise(r => setTimeout(r, 50));
  assert.equal(api.backgroundOpsMap.has("merge_release_prs:REL-2"), true, "failed op must remain until user dismisses/clears");
  assert.equal(els["bg-ops-toggle"].classList.contains("has-error"), true, "toolbar toggle must show error state");
  assert.equal(els["bg-ops-badge"].textContent, "!1");

  api.clearCompletedBackgroundOps();
  assert.equal(api.backgroundOpsMap.has("merge_release_prs:REL-2"), false, "clearCompletedBackgroundOps must remove failed/done ops");
  assert.equal(api.backgroundOpsMap.has("deploy:REL-3"), true, "clearCompletedBackgroundOps must keep still-running ops");
  assert.equal(els["bg-ops-toggle"].classList.contains("has-error"), false);

  // Clean up running op
  api.dismissBackgroundOp("deploy:REL-3");
  assert.equal(els["bg-ops-toggle"].hidden, true);
});
