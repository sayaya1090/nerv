// Standalone host for trusted fixtures. Keep the distribution read-only.
const { WASI } = require('node:wasi');
const fs = require('node:fs');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const { execFileSync } = require('node:child_process');
const path = require('node:path');

const dir = process.argv[2];
const m = JSON.parse(fs.readFileSync(path.join(dir, 'dist/manifest.json')));
const bundle = path.join(dir, 'dist/artifact.bin');
assert.equal(crypto.createHash('sha256').update(fs.readFileSync(bundle)).digest('hex'), m.artifact_sha256);
if (process.argv[3] === '--guest') {
  const bytes = execFileSync('unzip', ['-p', bundle, m.id + '@' + m.version + '/server.wasm'], {maxBuffer: 16 << 20});
  const wasi = new WASI({version: 'preview1', returnOnExit: true});
  const instance = new WebAssembly.Instance(new WebAssembly.Module(bytes), {wasi_snapshot_preview1: wasi.wasiImport});
  assert.equal(wasi.start(instance), 0);
} else {
  const input = {contract_version: 1, id: m.id, version: m.version, workspace: {id: 'fixture', name: 'Fixture'},
    grants: ['workspace.read'], operation: 'read', payload: {schema_version: 1, interface: 'SourceControl', major: 1, operation: 'pr.read', number: 7}};
  const output = execFileSync(process.execPath, [__filename, dir, '--guest'], {input: JSON.stringify(input), timeout: 10000});
  const reply = JSON.parse(output);
  assert.equal(reply.contract_version, 1);
  assert.deepEqual(reply.data, {delegate: 'pr.read', accepted: true});
  console.log('PASS independent', m.id, m.version);
}
