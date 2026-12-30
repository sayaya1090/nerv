const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

test("frame SDK scope, translations, channel and cleanup", async () => {
  const context = vm.createContext({setTimeout, clearTimeout});
  const {connectPlugin, messages, mount} = vm.runInContext(
    fs.readFileSync("sdk/ui.js", "utf8") + "\n" + fs.readFileSync("ui.js", "utf8") +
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
  const connect = vm.runInContext(fs.readFileSync("sdk/ui.js","utf8")+"\nconnectPlugin",ctx);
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
