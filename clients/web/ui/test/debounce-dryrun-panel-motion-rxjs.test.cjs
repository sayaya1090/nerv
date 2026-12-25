"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { EventEmitter } = require("node:events");

const uiRoot = path.resolve(__dirname, "..");
const bindingsSrc = fs.readFileSync(path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/RxBindings.java"), "utf8");
const hubTreeSrc = fs.readFileSync(path.join(uiRoot, "hub-ui/src/main/java/dev/sayaya/nerv/hub/HubTreePanel.java"), "utf8");
const panelEngineSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/02-core-panel-engine.js"), "utf8");
const projectsSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/10-workspace-projects.js"), "utf8");
const wizardReviewSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/26-setup-wizard-review.js"), "utf8");
const consoleSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.js"), "utf8");
const rxjsPath = path.join(uiRoot, "shell-ui/src/main/webapp/vendor/rxjs.umd.min.js");

function loadRxJS() {
  const sandbox = { console, setTimeout, clearTimeout, setInterval, clearInterval, Promise };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;
  vm.runInNewContext(fs.readFileSync(rxjsPath, "utf8"), sandbox, { filename: "rxjs.umd.min.js" });
  return sandbox.rxjs;
}

test("CASE-NERV-706: RxBindings exposes debouncedInput and screens use debounced input streams", () => {
  assert.match(bindingsSrc, /public static Observable<String> debouncedInput\(HTMLElement el, int ms\)/);
  assert.match(bindingsSrc, /return debouncedInput\(input, debounceMs\);/);
  assert.match(hubTreeSrc, /RxBindings\.debouncedInput\(homeSearch, 140\)/);
  assert.match(projectsSrc, /rx\.fromEvent\(searchInput, "input"\)[\s\S]*rx\.debounceTime\(140\)/);
  assert.ok(consoleSrc.includes("rx.debounceTime(140)"));
});

test("CASE-NERV-706: provisioning wizard Dry-Run uses debounceTime(300) + switchMap(runDryRun$) + AbortController", () => {
  assert.match(wizardReviewSrc, /dryRunTrigger\$\.pipe\(rx\.debounceTime\(300\)\)/);
  assert.match(wizardReviewSrc, /rx\.switchMap\(\(\) => rx\.defer\(\(\) => runDryRun\$\(\)\)/);
  assert.match(wizardReviewSrc, /rx\.takeUntil\(wizardDestroy\$\)/);
  assert.match(wizardReviewSrc, /fetchOpts\.signal = abortCtrl\.signal;/);
  assert.match(wizardReviewSrc, /if \(err && err\.name === "AbortError"\) return;/);
  assert.ok(consoleSrc.includes("dryRunTrigger$.pipe(rx.debounceTime(300))"));
});

test("CASE-NERV-706: 02-core-panel-engine.js uses rx.race(fromEvent, timer) + take(1) + takeUntil for motion & leavingPanels", () => {
  assert.match(panelEngineSrc, /rx\.race\(rx\.fromEvent\(el, eventName\), rx\.timer\(fallbackMs\)\)\.pipe\(rx\.take\(1\)\)/);
  assert.match(panelEngineSrc, /obs = obs\.pipe\(rx\.takeUntil\(cancel\$\)\)/);
  assert.match(panelEngineSrc, /raceElementEnd\(ghost, "animationend", 190, leaveCancel\$, finishLeave\)/);
  assert.match(panelEngineSrc, /raceElementEnd\(el, "animationend", fallbackMs, panelMotionCancel\$,/);
  assert.match(panelEngineSrc, /raceElementEnd\(el, "transitionend", 280, panelMotionCancel\$,/);
  assert.match(panelEngineSrc, /panelMotionCancel\$\?\.next\(\);/);
});

test("CASE-NERV-706: behavioral Dry-Run debounce + switchMap cancels stale response when newer input arrives", async () => {
  const rx = loadRxJS();
  const dryRunTrigger$ = new rx.Subject();
  const wizardDestroy$ = new rx.Subject();
  const aborted = [];
  const committed = [];
  const pending = [];

  const runDryRun$ = (label) => new rx.Observable(observer => {
    const abortCtrl = new AbortController();
    const entry = { label, abortCtrl };
    abortCtrl.signal.addEventListener("abort", () => aborted.push(label));
    pending.push(entry);
    entry.resolve = () => {
      if (!abortCtrl.signal.aborted) {
        committed.push(label);
        observer.next(label);
        observer.complete();
      }
    };
    return () => {
      if (!abortCtrl.signal.aborted) abortCtrl.abort();
    };
  });

  const sub = dryRunTrigger$
    .pipe(
      rx.debounceTime(25),
      rx.switchMap(label => rx.defer(() => runDryRun$(label)).pipe(rx.catchError(() => rx.EMPTY))),
      rx.takeUntil(wizardDestroy$)
    )
    .subscribe();

  // Rapid burst collapses to single run ("v2")
  dryRunTrigger$.next("v1");
  dryRunTrigger$.next("v2");
  await new Promise(r => setTimeout(r, 45));
  assert.equal(pending.length, 1);
  assert.equal(pending[0].label, "v2");

  // Newer input while "v2" is still in-flight cancels "v2" via switchMap
  dryRunTrigger$.next("v3");
  await new Promise(r => setTimeout(r, 45));
  assert.equal(pending.length, 2);
  assert.deepEqual(aborted, ["v2"]);

  // Resolve out-of-order: stale v2 must NOT commit, only v3 commits
  pending[0].resolve();
  pending[1].resolve();
  assert.deepEqual(committed, ["v3"]);

  wizardDestroy$.next();
  wizardDestroy$.complete();
  sub.unsubscribe();
});

test("CASE-NERV-706: behavioral raceElementEnd resolves immediately on animationend and cancels cleanly on takeUntil", async () => {
  const rx = loadRxJS();
  const emitter = new EventEmitter();
  const fakeEl = {
    addEventListener: (ev, fn) => emitter.on(ev, fn),
    removeEventListener: (ev, fn) => emitter.off(ev, fn)
  };
  const cancel$ = new rx.Subject();
  let calls = 0;

  const t0 = Date.now();
  await new Promise(resolve => {
    rx.race(rx.fromEvent(fakeEl, "animationend"), rx.timer(5000))
      .pipe(rx.take(1), rx.takeUntil(cancel$))
      .subscribe({
        next: () => { calls++; resolve(); },
        complete: () => resolve()
      });
    setTimeout(() => emitter.emit("animationend"), 15);
  });

  assert.equal(calls, 1);
  assert.ok(Date.now() - t0 < 400, "animationend should settle immediately without waiting for fallback timer");
  assert.equal(emitter.listenerCount("animationend"), 0, "listener must be cleaned up");

  // Verify cancel$ cleans up without waiting for timer
  const t1 = Date.now();
  let cancelled = false;
  await new Promise(resolve => {
    rx.race(rx.fromEvent(fakeEl, "animationend"), rx.timer(5000))
      .pipe(rx.take(1), rx.takeUntil(cancel$))
      .subscribe({
        complete: () => { cancelled = true; resolve(); }
      });
    setTimeout(() => cancel$.next(), 15);
  });
  assert.equal(cancelled, true);
  assert.ok(Date.now() - t1 < 400);
  assert.equal(emitter.listenerCount("animationend"), 0);
});
