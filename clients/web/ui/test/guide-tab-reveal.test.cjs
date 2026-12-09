"use strict";

const fs = require("fs");
const path = require("path");
const assert = require("assert");

const consolePath = path.resolve(__dirname, "../shell-ui/src/main/webapp/console.js");
const src = fs.readFileSync(consolePath, "utf8");
const start = src.indexOf("  function activateAncestorTabPanel(el) {");
const end = src.indexOf("  function resolveGuideTarget(", start);
assert(start > 0 && end > start, "activateAncestorTabPanel / revealAndCheckVisible not found in console.js");
const snippet = src.slice(start, end);

function makeEl(tag, attrs = {}) {
  const listeners = {};
  return {
    tagName: tag.toUpperCase(),
    attrs: { ...attrs },
    children: [],
    parentElement: null,
    isConnected: true,
    open: false,
    id: attrs.id || "",
    rect: { width: 0, height: 0 },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
    setAttribute(k, v) { this.attrs[k] = String(v); if (k === "id") this.id = String(v); },
    removeAttribute(k) { delete this.attrs[k]; },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
    append(c) { c.parentElement = this; this.children.push(c); return c; },
    closest(sel) {
      let cur = this;
      while (cur) {
        if (sel === "md-tabs" && cur.tagName === "MD-TABS") return cur;
        if (sel === "[data-case-detail]" && cur.hasAttribute("data-case-detail")) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children) {
          if (sel.includes("md-primary-tab") && c.tagName === "MD-PRIMARY-TAB") out.push(c);
          else if (sel.startsWith("[data-case-tab=")) {
            const m = sel.match(/="([^"]+)"/);
            if (m && c.getAttribute("data-case-tab") === m[1]) out.push(c);
          }
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    addEventListener(ev, fn) { (listeners[ev] ||= []).push(fn); },
    dispatchEvent(ev) { (listeners[ev.type] || []).forEach(fn => fn(ev)); },
    click() { this.clicked = true; this.dispatchEvent({ type: "click" }); },
    getBoundingClientRect() { return this.rect; }
  };
}

const body = makeEl("body");
const card = body.append(makeEl("div", { "data-case-detail": "CASE-98" }));
const tabBar = card.append(makeEl("md-tabs"));
const tabOverview = tabBar.append(makeEl("md-primary-tab", { "data-case-tab": "overview", "data-active": "true" }));
const tabRuns = tabBar.append(makeEl("md-primary-tab", { "data-case-tab": "runs" }));
const tabRes = tabBar.append(makeEl("md-primary-tab", { "data-case-tab": "resources" }));
const runsSec = card.append(makeEl("div", { "data-case-section": "runs" }));
const steerBox = runsSec.append(makeEl("details"));
const steerInput = steerBox.append(makeEl("md-outlined-text-field", { id: "steer-directive-input" }));
const planSec = card.append(makeEl("div", { "data-case-section": "plan" }));
const stepsInput = planSec.append(makeEl("textarea", { id: "case-steps-textarea" }));

tabBar.addEventListener("change", () => {
  const key = tabBar.activeTab?.getAttribute("data-case-tab");
  [tabOverview, tabRuns, tabRes].forEach(t => {
    if (t.getAttribute("data-case-tab") === key) t.setAttribute("data-active", "true");
    else t.removeAttribute("data-active");
  });
  steerInput.rect = key === "runs" ? { width: 200, height: 40 } : { width: 0, height: 0 };
  stepsInput.rect = key === "resources" ? { width: 200, height: 40 } : { width: 0, height: 0 };
});

const ariaTab = body.append(makeEl("button", { role: "tab", "aria-controls": "panel-x", "aria-selected": "false" }));
const ariaPanel = body.append(makeEl("div", { role: "tabpanel", id: "panel-x" }));
const ariaField = ariaPanel.append(makeEl("input", { id: "aria-field" }));
ariaTab.addEventListener("click", () => {
  ariaTab.setAttribute("aria-selected", "true");
  ariaField.rect = { width: 120, height: 30 };
});

const document = {
  body,
  querySelector(sel) {
    if (sel.includes("panel-x")) return ariaTab;
    return null;
  },
  getElementById(id) { return id === "panel-x" ? ariaPanel : null; }
};
const Event = function(type, opts) { this.type = type; Object.assign(this, opts); };
const { revealAndCheckVisible } = new Function("document", "Event", snippet + "; return { activateAncestorTabPanel, revealAndCheckVisible };")(document, Event);

// 1. Case detail inactive runs tab + collapsed details
assert.strictEqual(revealAndCheckVisible(steerInput), steerInput, "steerInput must become visible after auto-switching to runs tab");
assert.strictEqual(tabRuns.getAttribute("data-active"), "true", "runs tab must be active");
assert.strictEqual(steerBox.open, true, "collapsed details must be opened");

// 2. Case detail plan section maps to resources tab
assert.strictEqual(revealAndCheckVisible(stepsInput), stepsInput, "stepsInput must become visible after auto-switching to resources tab");
assert.strictEqual(tabRes.getAttribute("data-active"), "true", "resources tab must be active");

// 3. Standard ARIA tabpanel via aria-controls
assert.strictEqual(revealAndCheckVisible(ariaField), ariaField, "ariaField must become visible after clicking controlling ARIA tab");
assert.strictEqual(ariaTab.getAttribute("aria-selected"), "true", "ARIA tab must be selected");

console.log("guide-tab-reveal.test.cjs: PASS");
