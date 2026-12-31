const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const testHostPath = fs.existsSync(path.join(__dirname, "sdk/test-host.cjs"))
  ? path.join(__dirname, "sdk/test-host.cjs")
  : path.resolve(__dirname, "../plugin/test-host.cjs");
const {createStandalonePluginHost} = require(testHostPath);

function loadSDK(dir) {
  const sdkUiPath = fs.existsSync(path.join(dir, "sdk/ui.js"))
    ? path.join(dir, "sdk/ui.js")
    : path.resolve(dir, "../plugin/ui.js");
  return fs.readFileSync(sdkUiPath, "utf8");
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
      dataset: {},
      value: "",
      textContent: "",
      setAttribute(k, v) {
        this.attrs[k] = String(v);
        if (k === "data-guide-field") this.dataset.guideField = String(v);
      },
      getAttribute(k) { return this.attrs[k] ?? null; },
      removeAttribute(k) { delete this.attrs[k]; },
      appendChild(c) { this.children.push(c); c.parentNode = this; return c; },
      remove() {
        if (!this.parentNode) return;
        const i = this.parentNode.children.indexOf(this);
        if (i >= 0) this.parentNode.children.splice(i, 1);
      },
      replaceChildren(...nodes) { this.children = []; for (const n of nodes) this.appendChild(n); },
      addEventListener(k, fn) { (listeners[k] ||= []).push(fn); },
      removeEventListener(k, fn) { listeners[k] = (listeners[k] || []).filter(f => f !== fn); },
      dispatch(k, ev) { for (const fn of listeners[k] || []) fn(ev); }
    };
  };
  ownerDocument.createElement = makeEl;
  const root = makeEl("div");
  return { root, ownerDocument };
}

test("frame SDK scope, translations, channel and cleanup", async () => {
  const context = vm.createContext({setTimeout, clearTimeout});
  const {connectPlugin, messages, mount} = vm.runInContext(
    loadSDK(__dirname) + "\n" + fs.readFileSync(path.join(__dirname, "ui.js"), "utf8") +
    "\n;({connectPlugin, messages, mount})", context);
  const listeners = {};
  const win = {parent:{}, addEventListener:(k,fn)=>listeners[k]=fn, removeEventListener:k=>delete listeners[k]};
  const root = {ownerDocument:{createElement:()=>({})},replaceChildren(view){this.view=view;}};
  const port = () => ({postMessage(msg){this.last=msg;},close(){this.closed=true;}});
  const a = port(), b = port();
  let api, cleaned = 0;
  const stop = connectPlugin(win,root,{id:"ext-demo",command:false},messages,(el,h)=>{
    api=h;
    h.onCleanup(()=>cleaned++);
  });
  const data = {type:"nerv:init",featureId:"ext-demo",workspaceId:"w",revision:"r",lang:"ko"};
  listeners.message({source:{},data,ports:[a]});
  assert.equal(api,undefined);
  listeners.message({source:win.parent,data,ports:[a]});
  assert.equal(api.t("title"),messages.ko.title);
  await assert.rejects(api.command({}), /undeclared_command/);
  const reply=api.read();
  assert.equal(a.last.path,"/api/packages/ext-demo/read");
  a.onmessage({data:{id:a.last.id,ok:true,data:42}});
  assert.equal(await reply,42);
  const pending=api.read();
  listeners.message({source:win.parent,data:{...data,lang:"en"},ports:[b]});
  await assert.rejects(pending,/disposed/);
  assert.equal(api.t("title"),messages.en.title);
  assert.equal(a.closed,true);
  const interrupted = api.read();
  listeners.pagehide();
  await assert.rejects(interrupted,/disposed/);
  await assert.rejects(api.read(),/disposed/);
  assert.equal(root.view,undefined);
  assert.equal(listeners.message,undefined);
  assert.equal(listeners.pagehide,undefined);
  assert.equal(b.onmessage,null);
  stop();
  assert.equal(cleaned,2);
  assert.equal(b.closed,true);
  assert.equal(typeof mount,"function");
});

test("command uses only the declared host path and propagates denials", async () => {
  const ctx = vm.createContext({setTimeout, clearTimeout});
  const connect = vm.runInContext(loadSDK(__dirname)+"\nconnectPlugin",ctx);
  const win = {parent:{}, addEventListener(k,fn){this[k]=fn;},removeEventListener(k){delete this[k];}};
  const root = {ownerDocument:{createElement:()=>({})}, replaceChildren(){}};
  const port = {postMessage(msg){this.last=msg;},close(){}};
  let api;
  const stop=connect(win,root,{id:"ext-demo",command:true},{},(_,h)=>{api=h;});
  win.message({source:win.parent, ports:[port], data:{type:"nerv:init", featureId:"ext-demo",workspaceId:"qa",revision:"r1"}});
  const result=api.command({value:1});
  assert.equal(port.last.path,"/api/packages/ext-demo/command");
  assert.equal(port.last.method,"POST");
  port.onmessage({data:{id:port.last.id,ok:false,status:403,error:"denied"}});
  await assert.rejects(result,{status:403});
  stop();
});

test("CASE-NERV-1441: standalone test host runs plugin-owned UI guide with KO/EN, dirty-field guard, sensitive rejection, instance mismatch, and cleanup", async () => {
  const context = vm.createContext({setTimeout, clearTimeout});
  const {connectPlugin, messages, mount} = vm.runInContext(
    loadSDK(__dirname) + "\n" + fs.readFileSync(path.join(__dirname, "ui.js"), "utf8") +
    "\n;({connectPlugin, messages, mount})", context);

  const listeners = {};
  const win = {parent:{}, addEventListener:(k,fn)=>listeners[k]=fn, removeEventListener:k=>delete listeners[k]};
  const { root } = makeMiniDoc();

  const host = createStandalonePluginHost({
    featureId: "ext-demo",
    version: "1.0.0",
    workspaceId: "ws-alpha",
    lang: "ko",
    onRead: async () => ({ name: "Alpha" })
  });
  const stop = connectPlugin(win, root, { id: "ext-demo", version: "1.0.0", command: false }, messages, mount);
  listeners.message({ source: win.parent, data: host.initMessage(), ports: [host.guestPort] });
  await new Promise(r => setTimeout(r, 20));

  // 1. Attention on declared target succeeds and renders in-frame note
  const r1 = await host.executeGuide({ type: "attention", action_id: "ext-demo.summary", style: "spotlight", message: "요약을 확인하세요." });
  assert.equal(r1.status, "success");
  assert.equal(r1.locale, "ko");

  // 2. Missing target returns missing (never success)
  const rMissing = await host.executeGuide({ type: "attention", action_id: "ext-demo.nonexistent", message: "missing" });
  assert.equal(rMissing.status, "missing");

  // 3. Non-sensitive fill succeeds, then user edits field -> dirty guard prevents overwrite!
  const rFill = await host.executeGuide({ type: "fill", action_id: "ext-demo.note", fields: { note: "초안 메모" }, field_order: ["note"] });
  assert.equal(rFill.status, "success");
  assert.deepEqual(rFill.fields, ["success"]);

  const view = root.children[0];
  const noteInput = view.children.find(c => c.attrs["data-guide-field"] === "note");
  assert.equal(noteInput.value, "초안 메모");
  noteInput.value = "사용자가 직접 수정한 내용";
  view.dispatch("input", { target: noteInput });

  const rDirty = await host.executeGuide({ type: "fill", action_id: "ext-demo.note", fields: { note: "덮어쓰기 시도" }, field_order: ["note"] });
  assert.equal(rDirty.status, "dirty");
  assert.deepEqual(rDirty.fields, ["dirty"]);
  assert.equal(noteInput.value, "사용자가 직접 수정한 내용", "guide must never overwrite user-edited fields");

  // 4. Sensitive field is rejected with forbidden; mixed fields return partial
  const rMixed = await host.executeGuide({ type: "fill", action_id: "ext-demo.note", fields: { api_token: "secret", note: "x" }, field_order: ["api_token", "note"] });
  assert.equal(rMixed.status, "partial");
  assert.deepEqual(rMixed.fields, ["forbidden", "dirty"]);

  // 5. Wrong instance / wrong workspace is rejected with timeout/mismatch (never success)
  const rWrongInst = await host.executeGuide({ type: "attention", action_id: "ext-demo.summary", message: "wrong" }, { overrideInstanceId: "inst-stale", timeoutMs: 120 });
  assert.notEqual(rWrongInst.status, "success");

  // 6. Cancel & dispose cleans up overlay and closes port
  host.cancelGuide();
  host.dispose();
  stop();
  assert.equal(host.isClosed(), true);
});
