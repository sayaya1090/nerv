"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname,
  "../shell-ui/src/main/webapp/js/15-seats-cases-and-decisions.js"), "utf8");
const commands = source.slice(source.indexOf("const CONFIRM_ACTION_HANDLERS"),
  source.indexOf("function unwrapTokenInput"));

function modal(pending) {
  const apply = {disabled: false};
  const events = [];
  const ctx = {
    pending, submitting: false, epoch: 1, $: () => apply,
    startConfirmProgress() {}, closeConfirm() {},
    bgOpKeyForAction: action => action.kind, bgOpLabelForAction: () => "",
    startBackgroundOp: key => events.push(key),
    finishBackgroundOp: (_, op) => events.push(op.status),
    request: async (url, opts) => { events.push([url, JSON.parse(opts.body)]); return {}; },
    refresh: async () => events.push("refresh"), t: key => key,
    showNotice: key => events.push(key), fail: err => events.push(err.message)
  };
  vm.runInNewContext(commands, ctx);
  return {ctx, events, apply};
}

test("decision command sends evidence once and releases the submit guard", async () => {
  const body = {decision_id: "d", evidence_token: "ev", snapshot_token: "s"};
  const {ctx, events, apply} = modal({kind: "decision", body});
  await Promise.all([ctx.submitDecision(), ctx.submitDecision()]);
  assert.deepEqual(events, ["decision", ["/api/decisions/resolve", body], "refresh", "shell.done.decision", "done"]);
  assert.equal(ctx.pending, null);
  assert.equal(apply.disabled, false);
});

test("leaving a dirty editor closes once before navigation and preserves the next prompt", async () => {
  const {ctx, events} = modal({kind: "leave_dirty", targetPath: "/companions/operator"});
  const next = {kind: "decision"};
  ctx.clearFormDirty = () => events.push("clear");
  ctx.closeConfirm = () => events.push("close");
  ctx.go = path => {
    events.push(path);
    ctx.pending = next;
  };
  await ctx.submitDecision();
  assert.deepEqual(events, ["clear", "close", "/companions/operator"]);
  assert.equal(ctx.pending, next);
  assert.equal(ctx.submitting, false);
});

test("local unlock runs only its callback", async () => {
  let count = 0;
  const {ctx, events} = modal({kind: "unlock_shared_workspace_edit", onConfirm: () => count++});
  await ctx.submitDecision();
  assert.equal(count, 1);
  assert.deepEqual(events, []);
});

test("unregistered and inherited command names cannot resolve decisions", async () => {
  for (const kind of ["unknown", "constructor", "__proto__"]) {
    const {ctx, events, apply} = modal({kind, body: {decision_id: "d"}});
    await ctx.submitDecision();
    assert.deepEqual(events, [kind, "Unknown confirmation action: " + kind, "error"]);
    assert.equal(ctx.submitting, false);
    assert.equal(apply.disabled, false);
  }
});
