"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { EventEmitter } = require("node:events");

const uiRoot = path.resolve(__dirname, "..");
const guideSrcPath = path.join(uiRoot, "shell-ui/src/main/webapp/js/42-ui-guide.js");
const consolePath = path.join(uiRoot, "shell-ui/src/main/webapp/console.js");
const rxjsPath = path.join(uiRoot, "shell-ui/src/main/webapp/vendor/rxjs.umd.min.js");

const guideSrc = fs.readFileSync(guideSrcPath, "utf8");
const consoleSrc = fs.readFileSync(consolePath, "utf8");

function loadRxJS() {
  const sandbox = { console, setTimeout, clearTimeout, setInterval, clearInterval, Promise };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;
  vm.runInNewContext(fs.readFileSync(rxjsPath, "utf8"), sandbox, { filename: "rxjs.umd.min.js" });
  return sandbox.rxjs;
}

function extractPipelineHarness(rx, overrides = {}) {
  const start = guideSrc.indexOf("  // --- RxJS Guide Command & Cancellation Pipeline");
  const end = guideSrc.indexOf("  function showGuideOverlay(", start);
  assert.ok(start >= 0 && end > start, "RxJS pipeline section must exist at top of 42-ui-guide.js");
  const snippet = guideSrc.slice(start, end);

  let dockGuideSeq = 0;
  let dockGuideExecuting = false;
  let screenHelpTourRunning = false;
  let hideCalls = 0;
  const executed = [];

  const hideGuideOverlay = () => { hideCalls++; };
  const waitForGuideTarget = async () => null;
  const executeScreenHelpTour = async () => {};
  const executeDockUICommands = overrides.executeDockUICommands || (async (cmds, abort$) => {
    dockGuideExecuting = true;
    executed.push({ cmds, aborted: false });
    const entry = executed[executed.length - 1];
    if (overrides.stepDelayMs) {
      const ok = await harness.guideDelay(overrides.stepDelayMs, abort$);
      if (!ok || (abort$ && abort$.closed)) {
        entry.aborted = true;
        dockGuideExecuting = false;
        return;
      }
    }
    entry.completed = true;
    dockGuideExecuting = false;
  });

  const win = {};
  const factory = new Function(
    "rx", "window", "hideGuideOverlay", "waitForGuideTarget",
    "executeDockUICommands", "executeScreenHelpTour",
    "getSeq", "setSeq", "getExec", "setExec", "getTour", "setTour",
    snippet
      .replace(/\bdockGuideSeq\+\+/g, "setSeq(getSeq() + 1)")
      .replace(/typeof dockGuideSeq !== "undefined"/g, "true")
      .replace(/\bdockGuideExecuting = false;/g, "setExec(false);")
      .replace(/typeof dockGuideExecuting !== "undefined" && dockGuideExecuting/g, "getExec()")
      .replace(/\bscreenHelpTourRunning = false;/g, "setTour(false);")
      .replace(/\bscreenHelpTourRunning\b/g, "getTour()") +
    "\nreturn { guideCommand$, cancelGuide$, cancelActiveGuide, guideDelay, guidePollUntil, guideWaitDockClose, guidePulseClass, dispatchGuideCommand };"
  );

  const harness = factory(
    rx,
    win,
    hideGuideOverlay,
    waitForGuideTarget,
    executeDockUICommands,
    executeScreenHelpTour,
    () => dockGuideSeq,
    (v) => { dockGuideSeq = v; },
    () => dockGuideExecuting,
    (v) => { dockGuideExecuting = v; },
    () => screenHelpTourRunning,
    (v) => { screenHelpTourRunning = v; }
  );

  return {
    ...harness,
    win,
    executed,
    getHideCalls: () => hideCalls,
    getSeq: () => dockGuideSeq,
    isExec: () => dockGuideExecuting
  };
}

test("42-ui-guide.js and console.js expose RxJS switchMap/takeUntil guide pipeline", () => {
  for (const token of [
    "const guideCommand$ = guideHasRx ? new rx.Subject() : null;",
    "const cancelGuide$ = guideHasRx ? new rx.Subject() : null;",
    "rx.switchMap(",
    "rx.takeUntil(cancelGuide$)",
    "rx.timer(",
    "rx.race(rx.fromEvent(drawer, \"transitionend\"), rx.timer(waitMs))",
    "window.__nervGuideRx"
  ]) {
    assert.ok(guideSrc.includes(token), `42-ui-guide.js should contain ${token}`);
    assert.ok(consoleSrc.includes(token), `assembled console.js should contain ${token}`);
  }

  // Raw setTimeout calls in 42-ui-guide.js should be limited to the non-RxJS fallback paths only (<= 2).
  const timeoutCount = (guideSrc.match(/\bsetTimeout\s*\(/g) || []).length;
  assert.ok(timeoutCount <= 2, `expected <= 2 non-Rx fallback setTimeout calls in 42-ui-guide.js, found ${timeoutCount}`);
});

test("switchMap cancels in-flight guide command when a new guide command arrives", async () => {
  const rx = loadRxJS();
  const h = extractPipelineHarness(rx, { stepDelayMs: 500 });

  h.dispatchGuideCommand([{ type: "attention", selector: "#first" }], { sameTurnBatch: false, anchor: "turn-1" });
  await new Promise(r => setTimeout(r, 20));
  assert.equal(h.executed.length, 1);

  // Dispatching a new turn command must cancel turn-1 via switchMap without waiting 500ms.
  const t0 = Date.now();
  h.dispatchGuideCommand([{ type: "attention", selector: "#second" }], { sameTurnBatch: false, anchor: "turn-2" });
  await new Promise(r => setTimeout(r, 30));

  assert.equal(h.executed.length, 2);
  assert.equal(h.executed[0].aborted, true, "first command must be aborted by switchMap");
  assert.notEqual(h.executed[0].completed, true, "first command must not complete after preemption");
  assert.ok(h.getHideCalls() >= 1, "teardown must clean up active overlay");
  assert.ok(Date.now() - t0 < 300, "preemption should happen immediately");

  // Clean up second in-flight timer
  h.cancelActiveGuide("test-cleanup");
  await new Promise(r => setTimeout(r, 10));
  assert.equal(h.executed[1].aborted, true);
  assert.equal(h.isExec(), false);
});

test("cancelGuide$ immediately cancels guideDelay and guidePollUntil without leaking timers", async () => {
  const rx = loadRxJS();
  const h = extractPipelineHarness(rx);

  const t0 = Date.now();
  const delayPromise = h.guideDelay(5000);
  const pollPromise = h.guidePollUntil(() => null, 5000, 50);

  setTimeout(() => h.cancelActiveGuide("user-close"), 25);

  const [delayRes, pollRes] = await Promise.all([delayPromise, pollPromise]);
  const elapsed = Date.now() - t0;

  assert.equal(delayRes, false, "guideDelay must resolve false on cancelGuide$");
  assert.equal(pollRes, null, "guidePollUntil must resolve null on cancelGuide$");
  assert.ok(elapsed < 500, `cancellation must settle immediately, took ${elapsed}ms`);
  assert.ok(h.getHideCalls() >= 1);
});

test("guideWaitDockClose races transitionend event against fallback timer via rx.race", async () => {
  const rx = loadRxJS();
  const h = extractPipelineHarness(rx);

  const emitter = new EventEmitter();
  const fakeDrawer = {
    addEventListener: (ev, fn) => emitter.on(ev, fn),
    removeEventListener: (ev, fn) => emitter.off(ev, fn)
  };

  const t0 = Date.now();
  const waitPromise = h.guideWaitDockClose(fakeDrawer, 5000);
  setTimeout(() => emitter.emit("transitionend"), 20);

  const settled = await waitPromise;
  const elapsed = Date.now() - t0;
  assert.equal(settled, true);
  assert.ok(elapsed < 400, `transitionend should resolve race immediately, took ${elapsed}ms`);
  assert.equal(emitter.listenerCount("transitionend"), 0, "rx.fromEvent listener must be cleaned up");
});

test("sameTurnBatch queues sequentially without cancelling active batch", async () => {
  const rx = loadRxJS();
  const h = extractPipelineHarness(rx, { stepDelayMs: 40 });

  h.dispatchGuideCommand([{ type: "navigate", path: "/cases" }], { sameTurnBatch: false, anchor: "turn-same" });
  await new Promise(r => setTimeout(r, 10));
  h.dispatchGuideCommand([{ type: "attention", selector: "#submit" }], { sameTurnBatch: true, anchor: "turn-same" });

  // Wait for the second batch itself, even when parallel suites delay timer callbacks.
  await h.guidePollUntil(() => h.executed[1]?.completed, 2000, 10);
  assert.equal(h.executed.length, 2);
  assert.equal(h.executed[0].completed, true, "batch 1 of same turn must complete");
  assert.equal(h.executed[1].completed, true, "batch 2 of same turn must run sequentially after batch 1");
});
