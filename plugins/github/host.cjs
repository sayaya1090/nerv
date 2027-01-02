const assert = require('node:assert/strict');
const {spawnSync} = require('node:child_process');
const fs = require('node:fs');
const {WASI} = require('node:wasi');
const [file, version, mode] = process.argv.slice(2);
if (mode === 'guest') {
  const wasi = new WASI({version:'preview1', returnOnExit:true});
  const instance = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(file)),
    {wasi_snapshot_preview1:wasi.wasiImport});
  process.exit(wasi.start(instance));
}
for (const operation of ['repository.read','issue.read','pr.read','ci.read']) {
  const input = JSON.stringify({contract_version:1,id:'ext-github',version,operation:'read',
    workspace:{id:'one'},grants:['workspace.read','source.configuration.read'],
    payload:{schema_version:1,interface:'SourceControl',major:1,operation}});
  const result = spawnSync(process.execPath,[__filename,file,version,'guest'],{input,timeout:10000});
  assert.equal(result.status,0,result.stderr?.toString());
  assert.deepEqual(JSON.parse(result.stdout),{contract_version:1,data:{accepted:true,delegate:operation}});
  console.log('PASS independent',version,operation);
}

const configuration = repositories => {
  const input = JSON.stringify({contract_version:1,id:'ext-github',version,operation:'read',
    workspace:{id:'one'},grants:['workspace.read','source.configuration.read'],
    payload:{schema_version:1,interface:'SourceControl',major:1,operation:'configuration.read',
      provider:'github',repositories}});
  assert.ok(Buffer.byteLength(input) <= 256 * 1024);
  return spawnSync(process.execPath,[__filename,file,version,'guest'],{input,timeout:10000});
};
const targets = Array.from({length:12000}, (_,i) => 'org/repo-' + i);
const accepted = configuration(targets.slice(0,6000));
assert.equal(accepted.status,0,accepted.stderr?.toString());
assert.deepEqual(JSON.parse(accepted.stdout).data.repositories,
  targets.slice(0,6000).map(full_name => ({full_name})));
for (const repos of [targets,['org/repo','org/repo?token=value']]) {
  const rejected = configuration(repos);
  assert.equal(rejected.status,1,rejected.stderr?.toString());
  assert.equal(rejected.stdout.length,0);
}
console.log('PASS independent',version,'configuration.bounds');
