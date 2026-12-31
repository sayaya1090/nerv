const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function loadSDK(dir) {
  for (const rel of ["sdk/ui.js", "../plugin/ui.js", "../../sdk/plugin/ui.js"]) {
    const candidate = path.resolve(dir, rel);
    if (fs.existsSync(candidate)) return fs.readFileSync(candidate, "utf8");
  }
  throw new Error("SDK ui.js not found from " + dir);
}

function loadNotesUI(dir) {
  const context = vm.createContext({setTimeout, clearTimeout});
  return vm.runInContext(
    loadSDK(dir) + "\n" + fs.readFileSync(path.join(dir, "ui.js"), "utf8") +
    "\n;({connectPlugin, messages, mount})",
    context
  );
}

function makeMiniDoc() {
  const ownerDocument = {};
  const makeEl = (tag) => {
    const listeners = {};
    return {
      tagName: tag.toUpperCase(),
      ownerDocument,
      children: [],
      attrs: {},
      value: "",
      disabled: false,
      textContent: "",
      setAttribute(k, v) { this.attrs[k] = String(v); },
      getAttribute(k) { return this.attrs[k] ?? null; },
      removeAttribute(k) { delete this.attrs[k]; },
      appendChild(c) { this.children.push(c); c.parentNode = this; return c; },
      append(...nodes) { for (const n of nodes) this.appendChild(n); },
      replaceChildren(...nodes) { this.children = []; for (const n of nodes) this.appendChild(n); },
      addEventListener(k, fn) { (listeners[k] ||= []).push(fn); },
      removeEventListener(k, fn) { listeners[k] = (listeners[k] || []).filter(f => f !== fn); },
      listenerCount(k) { return (listeners[k] || []).length; },
      async dispatch(k, ev = {}) {
        const event = {preventDefault() {}, ...ev};
        for (const fn of [...(listeners[k] || [])]) await fn(event);
      }
    };
  };
  ownerDocument.createElement = makeEl;
  const root = makeEl("div");
  const findByAttr = (node, attr) => {
    if (node.attrs && attr in node.attrs) return node;
    for (const c of node.children || []) {
      const hit = findByAttr(c, attr);
      if (hit) return hit;
    }
    return null;
  };
  const findByTag = (node, tag) => {
    if (node.tagName === tag) return node;
    for (const c of node.children || []) {
      const hit = findByTag(c, tag);
      if (hit) return hit;
    }
    return null;
  };
  return {root, findByAttr, findByTag};
}

function mountHarness(dir, lang) {
  const {connectPlugin, messages, mount} = loadNotesUI(dir);
  const listeners = {};
  const win = {
    parent: {},
    addEventListener(k, fn) { listeners[k] = fn; },
    removeEventListener(k) { delete listeners[k]; }
  };
  const {root, findByAttr, findByTag} = makeMiniDoc();
  const sent = [];
  const port = {
    closed: false,
    postMessage(msg) { sent.push(msg); },
    close() { this.closed = true; }
  };
  const stop = connectPlugin(win, root, {id: "ext-notes", version: "1.0.0", command: true}, messages, mount);
  listeners.message({
    source: win.parent,
    ports: [port],
    data: {type: "nerv:init", featureId: "ext-notes", workspaceId: "qa", revision: "r1", lang}
  });
  return {root, findByAttr, findByTag, listeners, win, port, sent, messages, stop};
}

const flush = () => new Promise(r => setImmediate(r));

for (const lang of ["ko", "en"]) {
  test(`ext-notes read, empty validation, and command save (${lang})`, async () => {
    const h = mountHarness(__dirname, lang);
    const msg = h.messages[lang];
    const heading = h.findByTag(h.root, "H2");
    const meta = h.findByAttr(h.root, "data-ext-notes-meta");
    const input = h.findByAttr(h.root, "data-ext-notes-input");
    const submit = h.findByAttr(h.root, "data-ext-notes-submit");
    const status = h.findByAttr(h.root, "data-ext-notes-status");
    const saved = h.findByAttr(h.root, "data-ext-notes-saved");

    assert.equal(heading.textContent, msg.title);
    assert.equal(meta.textContent, msg.loading);
    assert.equal(h.sent.length, 1);
    assert.equal(h.sent[0].path, "/api/packages/ext-notes/read");

    h.port.onmessage({data: {id: h.sent[0].id, ok: true, data: {workspace: "qa", version: "1.0.0", note: "init"}}});
    await flush();
    assert.equal(meta.textContent, `qa · ${msg.versionPrefix} 1.0.0`);
    assert.equal(saved.textContent, `${msg.savedPrefix}: init`);

    // Whitespace-only note must show emptyNote and never send a command.
    input.value = "   ";
    await submit.dispatch("click");
    assert.equal(status.textContent, msg.emptyNote);
    assert.equal(h.sent.length, 1);

    // Valid note saves via POST /api/packages/ext-notes/command.
    input.value = "  hello note  ";
    const clickDone = submit.dispatch("click");
    assert.equal(submit.disabled, true);
    assert.equal(status.textContent, msg.saving);
    assert.equal(h.sent.length, 2);
    assert.equal(h.sent[1].path, "/api/packages/ext-notes/command");
    assert.equal(h.sent[1].method, "POST");
    assert.equal(JSON.stringify(h.sent[1].body), JSON.stringify({note: "hello note"}));

    h.port.onmessage({data: {id: h.sent[1].id, ok: true, data: {note: "hello note"}}});
    await clickDone;
    assert.equal(submit.disabled, false);
    assert.equal(status.textContent, "");
    assert.equal(saved.textContent, `${msg.savedPrefix}: hello note`);

    h.stop();
  });
}

test("ext-notes handles read/command errors and re-enables submit", async () => {
  const h = mountHarness(__dirname, "ko");
  const msg = h.messages.ko;
  const meta = h.findByAttr(h.root, "data-ext-notes-meta");
  const input = h.findByAttr(h.root, "data-ext-notes-input");
  const submit = h.findByAttr(h.root, "data-ext-notes-submit");
  const status = h.findByAttr(h.root, "data-ext-notes-status");

  h.port.onmessage({data: {id: h.sent[0].id, ok: false, status: 500, error: "boom"}});
  await flush();
  assert.equal(meta.textContent, msg.readFailed);

  input.value = "retry";
  const enterDone = input.dispatch("keydown", {key: "Enter", isComposing: false});
  assert.equal(submit.disabled, true);
  assert.equal(h.sent.length, 2);
  h.port.onmessage({data: {id: h.sent[1].id, ok: false, status: 403, error: "denied"}});
  await enterDone;
  assert.equal(submit.disabled, false);
  assert.equal(status.textContent, msg.saveFailed);

  h.stop();
});

test("ext-notes cleanup detaches listeners and drops late responses on pagehide/revoke", async () => {
  const h = mountHarness(__dirname, "en");
  const meta = h.findByAttr(h.root, "data-ext-notes-meta");
  const input = h.findByAttr(h.root, "data-ext-notes-input");
  const submit = h.findByAttr(h.root, "data-ext-notes-submit");
  assert.equal(submit.listenerCount("click"), 1);
  assert.equal(input.listenerCount("keydown"), 1);

  const pendingReadId = h.sent[0].id;
  h.listeners.pagehide();
  await flush();

  assert.equal(h.port.closed, true);
  assert.equal(h.port.onmessage, null);
  assert.equal(submit.listenerCount("click"), 0);
  assert.equal(input.listenerCount("keydown"), 0);
  assert.equal(h.root.children.length, 0);
  assert.equal(meta.textContent, h.messages.en.loading);
  assert.ok(pendingReadId);

  h.stop();
});
