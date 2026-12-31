const {spawnSync} = require("node:child_process");
const assert = require("node:assert/strict");
const path = require("node:path");
const [dir,version] = process.argv.slice(2);
function run(payload) {
  const r = spawnSync(process.execPath,[path.join(__dirname,"wasi-host.cjs"),path.join(dir,"server.wasm")],{
    input:JSON.stringify({contract_version:1,id:"ext-org-analysis",version,operation:"read",
      workspace:{id:"qa",name:"QA"},grants:["workspace.read","org.analysis.read"],payload}),
    encoding:"utf8", timeout:10000
  });
  assert.equal(r.status,0,r.stderr);
  const {contract_version,data,writes} = JSON.parse(r.stdout);
  assert.equal(contract_version,1);
  assert.equal(writes,undefined);
  assert.equal(data.v,1);
  assert.equal(data.kind,payload.kind);
  return data[payload.kind];
}
const rows = wait_ms => Array(3).fill({completed:true,wait_ms,handoffs:0,interventions:0});
const result = run({v:1,kind:"impact",impact:{before:rows(12000),after:rows(4000),min_samples:3}});
assert.equal(result.verdict,"improved");
assert.equal(result.before.cost_per_completed_case_usd,null);
assert.equal(result.delta.avg_exec_wait_delta_ms,-8000);
const decision = run({v:1,kind:"diagnosis",diagnosis:{min_samples:3,confirmed:4,
  domains:[{domain:"d",area:"a",cases:3,seats:{s:3}}],
  seats:[{seat:"s",cases:4,retries:1}],pairs:[]}});
assert.equal(decision.recommended_action,"provision_seat");
assert.equal(decision.alternatives.length,3);
assert.equal(decision.decision_factors.length,3);
console.log("PASS independent WASI",version);
