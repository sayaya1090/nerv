const {spawnSync} = require("node:child_process");
const assert = require("node:assert/strict");
const path = require("node:path");
const [dir,version] = process.argv.slice(2);
function invoke(payload) {
  const r = spawnSync(process.execPath,[path.join(__dirname,"wasi-host.cjs"),path.join(dir,"server.wasm")],{
    input:JSON.stringify({contract_version:1,id:"ext-org-analysis",version,operation:"read",
      workspace:{id:"qa",name:"QA"},grants:["workspace.read","org.analysis.read"],payload}),
    encoding:"utf8", timeout:10000
  });
  assert.ifError(r.error);
  assert.equal(r.signal, null);
  return r;
}
function run(payload) {
  const r = invoke(payload);
  assert.equal(r.status,0,r.stderr);
  const {contract_version,data,writes} = JSON.parse(r.stdout);
  assert.equal(contract_version,1);
  assert.equal(writes,undefined);
  assert.equal(data.v,1);
  assert.equal(data.kind,payload.kind);
  assert.deepEqual(Object.keys(data).sort(), ["kind","v",payload.kind].sort());
  return data[payload.kind];
}
const rows = wait_ms => Array(3).fill({completed:true,wait_ms,handoffs:0,interventions:0});
const result = run({v:1,kind:"impact",impact:{before:rows(12000),after:rows(4000),min_samples:3}});
assert.equal(result.verdict,"improved");
assert.equal(result.before.cost_per_completed_case_usd,null);
assert.equal(result.delta.avg_exec_wait_delta_ms,-8000);
const decision = run({v:1,kind:"diagnosis",diagnosis:{min_samples:3,confirmed:4,
  domains:[{domain:"d",area:"a",cases:3,seats:{s:3}}],
  seats:[{seat:"s",cases:4,retries:1,reworks:0}],pairs:[]}});
assert.equal(decision.recommended_action,"provision_seat");
assert.equal(decision.alternatives.length,3);
assert.equal(decision.decision_factors.length,3);
// Each negative case changes one field from a known valid projection.
const impact = {v:1, kind:"impact", impact:{
  before:[{completed:false, handoffs:0, interventions:0}], after:[], min_samples:3,
}};
const diagnosis = {v:1, kind:"diagnosis", diagnosis:{
  min_samples:3, confirmed:0, domains:[], pairs:[],
  seats:[{seat:"s", cases:0, retries:0, reworks:0}],
}};
assert.equal(run(impact).before.completed_cases, 0);
assert.equal(run(diagnosis).insufficient_samples, true);

let rejected = 0;
function reject(payload, field) {
  const r = invoke(payload);
  assert.equal(r.status, 1, field);
  assert.match(r.stderr, /^WASI guest exit=1$/m, field);
  assert.equal(r.stdout, "", field);
  rejected++;
}
for (const [input, select, fields] of [
  [impact, x => x.impact.before[0], ["completed", "handoffs", "interventions"]],
  [impact, x => x.impact, ["min_samples"]],
  [diagnosis, x => x.diagnosis, ["confirmed", "min_samples"]],
  [diagnosis, x => x.diagnosis.seats[0], ["cases", "retries", "reworks"]],
]) {
  for (const key of fields) {
    const payload = structuredClone(input);
    delete select(payload)[key];
    reject(payload, input.kind + "." + key + " omitted");
    select(payload)[key] = null;
    reject(payload, input.kind + "." + key + " null");
  }
}
assert.equal(rejected, 18);
console.log("PASS required fields", version, "zero=2", "rejected=" + rejected);

// An empty list is valid. A missing list or an incomplete nonempty pair is not.
const paired = structuredClone(diagnosis);
Object.assign(paired.diagnosis, {
  confirmed: 5,
  domains: [{domain: "a", cases: 5}, {domain: "b", cases: 1}],
  pairs: [{from: "a", to: "b", ab: 0.2, ba: 1}],
});
run(paired);
const prior = rejected;
for (const key of ["pairs", "ab", "ba"]) {
  const input = structuredClone(paired);
  const target = key === "pairs" ? input.diagnosis : input.diagnosis.pairs[0];
  delete target[key];
  reject(input, key + " omitted");
  target[key] = null;
  reject(input, key + " null");
  if (key !== "pairs") {
    target[key] = 0;
    reject(input, key + " zero");
  }
}
assert.equal(rejected - prior, 8);
console.log("PASS diagnosis pairs", version, "rejected=" + (rejected - prior));
console.log("PASS independent WASI",version);
