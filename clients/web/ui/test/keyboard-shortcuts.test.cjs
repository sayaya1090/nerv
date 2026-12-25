"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const kbJs = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/js/45-keyboard-and-palette.js"), "utf8");

function makeHarness(platform = "MacIntel") {
  const docListeners = {};
  const winListeners = {};
  const elementsById = new Map();
  const navigated = [];
  const timers = [];
  let dockOpen = false;
  let dockToggles = 0;
  let inboxDrawerOpen = false;
  let inboxDrawerCloses = 0;
  let selectionText = "";

  const makeEl = (tag) => {
    const classes = new Set();
    const attrs = new Map();
    const el = {
      tagName: String(tag || "DIV").toUpperCase(),
      nodeType: 1,
      id: "",
      className: "",
      hidden: false,
      isConnected: true,
      style: {},
      children: [],
      classList: {
        add(c) { classes.add(c); },
        remove(c) { classes.delete(c); },
        contains(c) { return classes.has(c); }
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.get(k) || null; },
      addEventListener() {},
      appendChild(c) { el.children.push(c); if (c.id) elementsById.set(c.id, c); return c; },
      append(...nodes) { for (const n of nodes) el.appendChild(n); },
      replaceChildren(...nodes) { el.children = []; for (const n of nodes) el.appendChild(n); },
      getBoundingClientRect() { return { left: 10, top: 10, width: 80, height: 28 }; }
    };
    return el;
  };

  const doc = {
    hidden: false,
    body: makeEl("body"),
    addEventListener(ev, fn) { (docListeners[ev] ||= []).push(fn); },
    createElement(tag) { return makeEl(tag); },
    querySelectorAll() { return []; },
    querySelector() { return null; }
  };
  const win = {
    innerWidth: 1280,
    addEventListener(ev, fn) { (winListeners[ev] ||= []).push(fn); },
    getSelection: () => ({ toString: () => selectionText }),
    __nervInboxDrawer: {
      isOpen: () => inboxDrawerOpen,
      close: () => { inboxDrawerOpen = false; inboxDrawerCloses++; }
    }
  };
  const nav = { platform, userAgent: platform };
  const fakeSetTimeout = (fn, ms) => {
    const t = { fn, ms, cleared: false };
    timers.push(t);
    return t;
  };
  const fakeClearTimeout = (t) => { if (t) t.cleared = true; };

  const fn = new Function(
    "document", "window", "navigator", "setTimeout", "clearTimeout",
    "$", "zone", "go", "t", "setDockDrawerOpen", "dockOpen", "dockSeats",
    "mountedOutput", "mountedReleases", "closeConfirm", "rx",
    kbJs
  );
  fn(
    doc, win, nav, fakeSetTimeout, fakeClearTimeout,
    (id) => elementsById.get(id) || null,
    "secure",
    (p) => navigated.push(p),
    (k, fb) => fb || k,
    (open) => { dockOpen = Boolean(open); dockToggles++; },
    dockOpen,
    [],
    null,
    null,
    () => {},
    null
  );

  const fire = (ev, payload) => {
    let prevented = false;
    const event = {
      repeat: false,
      metaKey: false,
      ctrlKey: false,
      altKey: false,
      shiftKey: false,
      preventDefault() { prevented = true; },
      ...payload
    };
    for (const h of (docListeners[ev] || [])) h(event);
    return prevented;
  };

  return {
    fire,
    timers,
    navigated,
    elementsById,
    getDockToggles: () => dockToggles,
    setInboxDrawerOpen: (v) => { inboxDrawerOpen = Boolean(v); },
    getInboxDrawerCloses: () => inboxDrawerCloses,
    setSelection: (s) => { selectionText = String(s || ""); }
  };
}

test("CASE-NERV-712: Control hold-to-peek does not intercept Ctrl+C, Ctrl+A, Ctrl+R, or Ctrl+S", () => {
  const h = makeHarness("Win32");
  h.fire("keydown", { key: "Control", code: "ControlLeft", ctrlKey: true });
  h.timers[h.timers.length - 1].fn();
  const ov = h.elementsById.get("shortcut-peek-overlay");
  assert.ok(ov && ov.hidden === false, "Control hold should display peek overlay");

  for (const [key, code] of [["c", "KeyC"], ["a", "KeyA"], ["r", "KeyR"], ["s", "KeyS"]]) {
    const prevented = h.fire("keydown", { key, code, ctrlKey: true });
    assert.equal(prevented, false, `Ctrl+${key.toUpperCase()} must not be prevented`);
  }
  assert.deepEqual(h.navigated, [], "Ctrl+C/A/R/S must never trigger route navigation");
  assert.equal(ov.hidden, true, "peek overlay should hide after key press");
});

test("CASE-NERV-712: macOS separates Cmd+K from Ctrl+K and uses Cmd+. instead of Ctrl+J for dock toggle", () => {
  const mac = makeHarness("MacIntel");
  // macOS Ctrl+K must NOT open command palette (preserves Emacs/macOS kill-to-EOL editing)
  const ctrlKPrevented = mac.fire("keydown", { key: "k", code: "KeyK", ctrlKey: true });
  assert.equal(ctrlKPrevented, false, "macOS Ctrl+K must not be intercepted");
  assert.equal(mac.elementsById.get("command-palette"), undefined);

  // macOS Cmd+K opens command palette
  const cmdKPrevented = mac.fire("keydown", { key: "k", code: "KeyK", metaKey: true });
  assert.equal(cmdKPrevented, true);
  assert.equal(mac.elementsById.get("command-palette")?.hidden, false);
  mac.fire("keydown", { key: "Escape" });

  // Ctrl+J / Cmd+J must NOT toggle dock (avoids browser downloads shortcut conflict)
  assert.equal(mac.fire("keydown", { key: "j", code: "KeyJ", metaKey: true }), false);
  assert.equal(mac.getDockToggles(), 0);

  // Cmd+. toggles dock on macOS
  assert.equal(mac.fire("keydown", { key: ".", code: "Period", metaKey: true }), true);
  assert.equal(mac.getDockToggles(), 1);

  // Windows Ctrl+K and Ctrl+. work on Windows/Linux
  const win = makeHarness("Win32");
  assert.equal(win.fire("keydown", { key: "k", code: "KeyK", ctrlKey: true }), true);
  assert.equal(win.elementsById.get("command-palette")?.hidden, false);
  win.fire("keydown", { key: "Escape" });
  assert.equal(win.fire("keydown", { key: ".", code: "Period", ctrlKey: true }), true);
  assert.equal(win.getDockToggles(), 1);
});

test("CASE-NERV-712: Alt+1..6 and Alt+/ are ignored inside editable targets", () => {
  const h = makeHarness("Win32");
  const fakeInput = { nodeType: 1, tagName: "INPUT", isContentEditable: false };
  const fakeMdField = { nodeType: 1, tagName: "MD-OUTLINED-TEXT-FIELD", isContentEditable: false };

  assert.equal(h.fire("keydown", { key: "1", code: "Digit1", altKey: true, target: fakeInput }), false);
  assert.equal(h.fire("keydown", { key: "2", code: "Digit2", altKey: true, target: fakeMdField }), false);
  assert.equal(h.fire("keydown", { key: "/", code: "Slash", altKey: true, target: fakeInput }), false);
  assert.deepEqual(h.navigated, [], "Alt+1..6 inside input fields must not navigate");
  assert.equal(h.elementsById.get("shortcut-cheatsheet"), undefined);
});

test("CASE-NERV-712: Escape closes #inbox-drawer in the global Escape priority chain", () => {
  const h = makeHarness("MacIntel");
  h.setInboxDrawerOpen(true);
  const prevented = h.fire("keydown", { key: "Escape" });
  assert.equal(prevented, true);
  assert.equal(h.getInboxDrawerCloses(), 1, "Escape must close open #inbox-drawer");
});
