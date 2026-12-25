"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const uiRoot = path.resolve(__dirname, "..");
const coreApiSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/00-core-api-cache.js"), "utf8");
const navSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/05-core-routing-nav.js"), "utf8");
const drawerSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/07-inbox-drawer.js"), "utf8");
const actionsSrc = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/08-confirm-and-actions.js"), "utf8");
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

test("CASE-NERV-705: shell-ui publishes window.__nerv_context$, navIntent$, and sessionEnd$ with switchMap+AbortController", () => {
  for (const token of [
    "window.__nerv_context$ = contextSubject;",
    "window.__nerv_nav_intent$ = navIntent$;",
    "window.__nerv_session_end$ = sessionEnd$;"
  ]) {
    assert.ok(coreApiSrc.includes(token), `00-core-api-cache.js must include ${token}`);
    assert.ok(consoleSrc.includes(token), `assembled console.js must include ${token}`);
  }

  assert.match(navSrc, /navIntent\$\s*\.pipe\(\s*rx\.switchMap\(/, "05-core-routing-nav.js must pipe navIntent$ through rx.switchMap");
  assert.match(navSrc, /rx\.takeUntil\(sessionEnd\$\)/, "navIntent$ pipeline must cancel on sessionEnd$");
  assert.match(navSrc, /new AbortController\(\)/, "render intent must allocate an AbortController");
  assert.match(navSrc, /const reqOpts = abortCtrl \? \{signal: abortCtrl\.signal\} : \{\};/, "request must receive AbortController signal");
  assert.match(navSrc, /if \(err && err\.name === "AbortError"\) return;/, "aborted fetch must not trigger fail()");
  assert.match(navSrc, /contextSubject\s*\.pipe\([\s\S]*rx\.distinctUntilChanged\(\)/, "05-core-routing-nav.js must subscribe to contextSubject with distinctUntilChanged");
  assert.match(drawerSrc, /contextSubject\s*\.pipe\([\s\S]*rx\.distinctUntilChanged\(\)/, "07-inbox-drawer.js must subscribe to contextSubject with distinctUntilChanged");
  assert.match(actionsSrc, /sessionEnd\$\?\.next\("endSession"\)/, "endSession must emit sessionEnd$");
});

test("CASE-NERV-705: navIntent$ switchMap aborts previous in-flight render and prevents stale commit", async () => {
  const rx = loadRxJS();
  const navIntent$ = new rx.Subject();
  const sessionEnd$ = new rx.Subject();
  const abortedRoutes = [];
  const committedRoutes = [];
  const resolvers = new Map();

  function executeRender(opts, abortCtrl) {
    return new Promise((resolve, reject) => {
      const route = opts.route;
      abortCtrl.signal.addEventListener("abort", () => {
        abortedRoutes.push(route);
        const err = new Error("aborted");
        err.name = "AbortError";
        reject(err);
      });
      resolvers.set(route, () => {
        if (!abortCtrl.signal.aborted) {
          committedRoutes.push(route);
        }
        resolve();
      });
    });
  }

  let activeRenderAbort = null;
  function createRenderIntent$(intent) {
    return new rx.Observable(observer => {
      const abortCtrl = new AbortController();
      activeRenderAbort = abortCtrl;
      let settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        if (activeRenderAbort === abortCtrl) activeRenderAbort = null;
        intent.resolve();
      };
      Promise.resolve(executeRender(intent.opts, abortCtrl)).then(
        () => { done(); observer.next(true); observer.complete(); },
        err => {
          done();
          if (err && err.name === "AbortError") observer.complete();
          else observer.error(err);
        }
      );
      return () => {
        if (!abortCtrl.signal.aborted) abortCtrl.abort();
        done();
      };
    });
  }

  const sub = navIntent$
    .pipe(
      rx.switchMap(intent =>
        rx.defer(() => createRenderIntent$(intent)).pipe(
          rx.takeUntil(sessionEnd$),
          rx.catchError(() => rx.EMPTY)
        )
      )
    )
    .subscribe();

  const render = (opts) => new Promise(resolve => navIntent$.next({ opts, resolve }));

  // Fire 3 rapid route transitions
  const p1 = render({ route: "/cases" });
  const p2 = render({ route: "/releases" });
  const p3 = render({ route: "/companions" });

  assert.deepEqual(abortedRoutes, ["/cases", "/releases"], "prior in-flight routes must be aborted immediately");

  // Resolve stale responses out of order, then latest
  resolvers.get("/cases")();
  resolvers.get("/releases")();
  resolvers.get("/companions")();
  await Promise.all([p1, p2, p3]);

  assert.deepEqual(committedRoutes, ["/companions"], "only the latest route must commit");

  // Now verify sessionEnd$ aborts an active render immediately
  const p4 = render({ route: "/settings" });
  sessionEnd$.next("endSession");
  await p4;
  assert.ok(abortedRoutes.includes("/settings"), "sessionEnd$ must abort active render via takeUntil");
  assert.equal(activeRenderAbort, null, "activeRenderAbort must be cleared after sessionEnd$");

  sub.unsubscribe();
});

test("CASE-NERV-705: context$ BehaviorSubject deduplicates identical snapshots and drives distinctUntilChanged consumers", () => {
  const rx = loadRxJS();
  const contextSubject = new rx.BehaviorSubject({
    workspace: "",
    zone: "",
    route: "/",
    role: "",
    dirty: false
  });

  function emitContextState(next) {
    const prev = contextSubject.getValue();
    const merged = { ...prev, ...next };
    if (prev.workspace === merged.workspace &&
        prev.zone === merged.zone &&
        prev.route === merged.route &&
        prev.role === merged.role &&
        prev.dirty === merged.dirty) {
      return;
    }
    contextSubject.next(merged);
  }

  const zoneEvents = [];
  const drawerEvents = [];
  const dirtyEvents = [];

  const s1 = contextSubject.pipe(rx.map(c => c.zone), rx.distinctUntilChanged()).subscribe(z => zoneEvents.push(z));
  const s2 = contextSubject.pipe(rx.map(c => `${c.zone}|${c.workspace}`), rx.distinctUntilChanged()).subscribe(k => drawerEvents.push(k));
  const s3 = contextSubject.pipe(rx.map(c => Boolean(c.dirty)), rx.distinctUntilChanged()).subscribe(d => dirtyEvents.push(d));

  emitContextState({ workspace: "nerv", zone: "secure", route: "/cases", role: "admin" });
  // Duplicate state must not re-emit
  emitContextState({ workspace: "nerv", zone: "secure", route: "/cases", role: "admin" });
  // Route-only change must not trigger zone or drawer or dirty subscribers
  emitContextState({ route: "/releases" });
  // Dirty toggle triggers only dirty subscriber
  emitContextState({ dirty: true });
  // Zone switch triggers zone and drawer subscribers
  emitContextState({ zone: "open", dirty: false });

  assert.deepEqual(zoneEvents, ["", "secure", "open"]);
  assert.deepEqual(drawerEvents, ["|", "secure|nerv", "open|nerv"]);
  assert.deepEqual(dirtyEvents, [false, true, false]);

  s1.unsubscribe();
  s2.unsubscribe();
  s3.unsubscribe();
});
