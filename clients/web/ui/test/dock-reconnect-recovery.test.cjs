"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const read = (rel) => fs.readFileSync(path.join(uiRoot, rel), "utf8");

function extractFunction(src, name) {
  const sig = `  function ${name}(`;
  const start = src.indexOf(sig);
  assert(start > 0, `function ${name} not found`);
  let depth = 0;
  let inBrace = false;
  for (let i = start; i < src.length; i++) {
    const ch = src[i];
    if (ch === "{") {
      depth++;
      inBrace = true;
    } else if (ch === "}") {
      depth--;
      if (inBrace && depth === 0) {
        return src.slice(start, i + 1);
      }
    }
  }
  throw new Error(`unterminated function ${name}`);
}

test("CASE-NERV-313: classifyDockAskFailure marks network drops as recoverable and user stop as non-recoverable", () => {
  const src = read("shell-ui/src/main/webapp/js/41-dock-activity-format.js");
  const classifyDockAskFailure = new Function(
    "t",
    `${extractFunction(src, "classifyDockAskFailure")}\nreturn classifyDockAskFailure;`
  )((_key, fallback) => fallback);

  const drop = classifyDockAskFailure(new TypeError("Failed to fetch"), false);
  assert.equal(drop.recoverable, true);
  assert.equal(drop.status, "interrupted");

  const userStop = classifyDockAskFailure(Object.assign(new Error("aborted"), { name: "AbortError" }), true);
  assert.equal(userStop.recoverable, false);
  assert.equal(userStop.status, "cancelled");

  const serverErr = classifyDockAskFailure(new Error("HTTP 500"), false);
  assert.equal(serverErr.recoverable, false);
  assert.equal(serverErr.error, true);
});

test("CASE-NERV-313: reconcileReconnectingDockMessages resumes active runs and only interrupts after 2 misses", () => {
  const src = read("shell-ui/src/main/webapp/js/31-agent-dock-sync.js");
  const bootSrc = read("shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");

  assert.match(bootSrc, /if \(classified\.recoverable\)/);
  assert.match(bootSrc, /pendingMsg\._reconnecting = true/);
  assert.match(bootSrc, /scheduleDockRecoverySync\(currentEpoch/);
  assert.match(bootSrc, /window\.addEventListener\("online"/);

  const dockSeats = [{ seat_id: "agy" }];
  const msg = { role: "assistant", requestId: "req-1", pending: true, _reconnecting: true, _reconnectMisses: 0, status: "reconnecting", text: "waiting" };
  const dockMessagesBySeat = { agy: [msg] };
  let replaced = 0;
  let scheduled = 0;

  const reconcile = new Function(
    "dockSeats",
    "dockMessagesBySeat",
    "replaceDockMessage",
    "scheduleDockRecoverySync",
    "epoch",
    "t",
    `${extractFunction(src, "reconcileReconnectingDockMessages")}\nreturn reconcileReconnectingDockMessages;`
  )(
    dockSeats,
    dockMessagesBySeat,
    () => { replaced++; },
    () => { scheduled++; },
    1,
    (_k, fb) => fb
  );

  // 1. If server still reports active run for request_id, clear _reconnecting and keep pending=true.
  reconcile([{ run_id: "run-1", request_id: "req-1" }]);
  assert.equal(msg.pending, true);
  assert.equal(msg._reconnecting, false);
  assert.equal(msg.status, "");
  assert.equal(replaced, 1);

  // 2. If server is reachable without active run or inquiry: 1st miss schedules retry, 2nd miss finalizes interrupted.
  msg._reconnecting = true;
  msg._reconnectMisses = 0;
  reconcile([]);
  assert.equal(msg.pending, true);
  assert.equal(msg._reconnectMisses, 1);
  assert.equal(scheduled, 1);

  reconcile([]);
  assert.equal(msg.pending, false);
  assert.equal(msg._reconnecting, false);
  assert.equal(msg.status, "interrupted");
});

test("CASE-NERV-313: shell-ui KO/EN i18n keys for dock.reconnecting are present and symmetric", () => {
  const ko = JSON.parse(read("shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("shell-ui/src/main/i18n/language.en.json"));
  assert.ok(ko["dock.reconnecting"], "missing ko dock.reconnecting");
  assert.ok(en["dock.reconnecting"], "missing en dock.reconnecting");
  assert.deepEqual(Object.keys(ko).sort(), Object.keys(en).sort());
});
