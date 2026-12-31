// Run against the isolated production binary built by verify-package-isolation.py.
// Only the fixture process has this key. No private key is written to disk.
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {setTimeout: delay} = require("node:timers/promises");
const {checkScreen} = require("./external-screen.cjs");

const [url, work, phase, projectRoot] = process.argv.slice(2);
const id = "ext-notes";
const v1 = "1.0.0", v2 = "2.0.0";
const sha = data => crypto.createHash("sha256").update(data).digest("hex");
const bytes = file => fs.readFileSync(path.join(work, file));
const pins = path.join(work, "pins.json");
const example = path.resolve(__dirname, "../../../../examples/ext-notes");
const cli = path.join(work, "nerv-plugin");

function build(version, privateKey, publicKey, problem) {
  const dir = path.join(projectRoot, version);
  const env = {...process.env, GOWORK:"off", GOPROXY:"off", GOFLAGS:""};
  delete env.NERV_WEB_TOKEN;
  const run = (...args) => execFileSync(cli, args, {cwd:projectRoot, env, stdio:"inherit"});
  run("init", dir, id);
  const manifest = path.join(dir, "manifest.json");
  const spec = JSON.parse(fs.readFileSync(manifest));
  spec.version = version;
  spec.extensions.push("api.command");
  spec.permissions.push("plugin.data.write");
  fs.writeFileSync(manifest, JSON.stringify(spec));
  let server = fs.readFileSync(path.join(example,"main.go.tmpl"), "utf8");
  if (problem === "startup") {
    server = server.replace("if release.Serve", 'if release.Version != "" { os.Exit(1) }; if release.Serve');
  }
  fs.writeFileSync(path.join(dir, "main.go"), server);
  fs.copyFileSync(path.join(example, "ui.js"), path.join(dir,"ui.js"));
  fs.copyFileSync(path.join(example, "ui.test.cjs"), path.join(dir,"ui.test.cjs"));
  run("test", dir);
  run("pack", dir);
  const directory = path.join(dir, "dist");
  run("inspect", directory);
  const raw = fs.readFileSync(path.join(directory,"manifest.json"));
  fs.writeFileSync(path.join(directory,"manifest.sig"), crypto.sign(null,raw,privateKey));
  if (problem === "tamper") fs.appendFileSync(path.join(directory,"artifact.bin"),"!");
  return {id,version,source:spec.source,key_id:spec.key_id,public_key:publicKey,
    manifest_sha256:sha(raw), directory};
}

function publish(entries) {
  fs.writeFileSync(pins+".new",JSON.stringify(entries));
  fs.renameSync(pins+".new",pins);
}

async function api(endpoint, ws, body, status=200, zone="secure") {
  const query = new URLSearchParams({zone});
  if(ws) query.set("workspace_id",ws);
  const headers = {"X-Nerv-Token":process.env.NERV_WEB_TOKEN, Origin:url, "Content-Type":"application/json"};
  if(ws) headers["X-Nerv-Workspace"] = ws;
  const response = await fetch(url+endpoint+"?"+query, {headers, method:body?"POST":"GET",
    body:JSON.stringify(body),signal:AbortSignal.timeout(8000)});
  assert.equal(response.status,status,endpoint+" "+ws+" "+(body?.action||"")+" status "+response.status);
  if (status===200 || status===503) return response.json();
}

const management = "/api/package-management";
const prefix = "/api/packages/"+id+"/";
const row = result => result.packages.find(p=>p.id===id);

async function waitFor(version) {
  for(let i=0;i<100;i++){
    const current = row(await api(management,"qa"));
    if (current?.version === version) return;
    await delay(150);
  }
  throw Error("pin not observed: "+version);
}

async function act(action,ws="qa",status=200) {
  const state = await api(management,ws);
  assert.ok(row(state)?.actions.includes(action),action+" unavailable in "+ws);
  const change = {action,id,expected_revision:state.revision};
  if (["install","update","rollback","remove"].includes(action)) {
    const preview = await api(management,ws,{...change,preview:true});
    assert.equal(preview.valid,true);
    assert.equal(preview.blocked,false);
    assert.equal(preview.signature_status,"verified");
    assert.ok(preview.confirmation);
    change.confirmation=preview.confirmation;
  }
  return api(management,ws,change,status);
}

async function hidden(ws="qa") {
  await api(prefix+"read",ws,undefined,403);
  await api(prefix+"command",ws,{note:"denied"},403);
  await api(prefix+"frame.html",ws,undefined,403);
  const catalog = await api("/api/capabilities",ws);
  assert.ok(!catalog.features.some(f=>f.id===id && f.effective_state==="enabled"));
}

async function active(ws,version) {
  const data = await api(prefix+"read",ws);
  assert.deepEqual(data,{workspace:ws,version});
  await api(prefix+"read",ws,undefined,403,"open");
}

// SDK v1 only offers Put. Check the active pointer and content independently
// in the disposable fixture store, never by reading real user state.
function note(ws,expected) {
  const scope = {node:"local",zone:"secure",workspace:ws};
  const snapshot = workspace => JSON.parse(bytes(path.join("state","feature-settings",
    sha(JSON.stringify({...scope,workspace}))+".json")));
  const policy = JSON.parse(Buffer.from(snapshot("@package-policy").package_policy,"base64"));
  const root = policy[id].data_roots?.[ws];
  const name = sha(JSON.stringify({...scope,Feature:id,Provider:"local"}));
  const data = snapshot("@package/data/"+name+(root?"/"+root:""));
  assert.deepEqual(JSON.parse(Buffer.from(data.plugin_data,"base64")),{note:expected});
}

async function startup() {
  const {privateKey,publicKey} = crypto.generateKeyPairSync("ed25519");
  const key = Buffer.from(publicKey.export({format:"jwk"}).x,"base64url").toString("base64");
  const first = build(v1,privateKey,key);
  const second = build(v2,privateKey,key);
  const bad = build("3.0.0",privateKey,key,"tamper");
  const broken = build("4.0.0",privateKey,key,"startup");
  // Both invalid versions would outrank v1 if accepted.
  publish([bad,{...first,version:"5.0.0"},first]);
  await waitFor(v1);
  await checkScreen(url,"qa",null,"ko");
  assert.equal(row(await api(management,"qa")).version,v1);
  publish([first]);
  await hidden();
  await act("allow","");
  await act("install");
  await hidden();
  await act("enable");
  await active("qa",v1);
  await hidden("other");
  await checkScreen(url,"qa",v1,"ko");
  await act("install","other");
  await act("enable","other");
  await active("other",v1);
  await api(prefix+"command","other",{note:"second"});
  await api(prefix+"command","qa",{note:" first "});
  note("qa"," first ");
  note("other","second");
  publish([first,broken]);
  await waitFor(broken.version);
  assert.equal((await act("update","qa",503)).reason_code,"activation_failed");
  await active("qa",v1);
  await checkScreen(url,"qa",v1,"en",false);
  note("qa"," first ");
  console.log("PASS rejected tamper, version mismatch, failed startup preserved v1");
  publish([first,second]);
  await waitFor(v2);
  await act("update");
  await hidden();
  await checkScreen(url,"qa",null,"en");
  await active("other",v1);
  await act("enable");
  await active("qa",v2);
  note("qa"," first ");
  await checkScreen(url,"qa",v2,"en");
  assert.deepEqual(await api(prefix+"command","qa",{note:" updated "}),{note:"updated"});
  note("qa","updated");
  note("other","second");
  await act("disable");
  await hidden();
  await active("other",v1);
  await act("enable");
  note("qa","updated");
  console.log("PASS install, approval, two workspaces, update, revoke and reauthorize");
}

async function restart() {
  await waitFor(v2);
  await hidden();
  await hidden("other");
  for(const ws of ["qa","other"]) await act("enable",ws);
  await active("qa",v2);
  await active("other",v1);
  note("qa","updated");
  note("other","second");
  await act("rollback");
  await hidden();
  await act("enable");
  await active("qa",v1);
  note("qa"," first ");
  await checkScreen(url,"qa",v1,"ko",false);
  await act("deny","");
  await hidden();
  await hidden("other");
  await checkScreen(url,"qa",null,"ko");
  await act("allow","");
  await hidden();
  await act("enable");
  await act("remove");
  await hidden();
  await checkScreen(url,"qa",null,"en");
  await act("install");
  await hidden();
  await act("enable");
  await active("qa",v2);
  note("qa"," first ");
  note("other","second");
  await checkScreen(url,"qa",v2,"en",false);
  note("qa"," first ");
  console.log("PASS restart, data recovery, rollback, global deny, remove, reinstall");
}

(phase==="startup"?startup():restart()).catch(err=>{console.error(err);process.exitCode=1;});
