// Trusted local fixtures only. Node WASI does not sandbox arbitrary modules.
const { readFileSync } = require('node:fs');
const { execFile } = require('node:child_process');
const assert = require('node:assert/strict');
const file = process.argv[2];
if (process.argv[3] === 'guest') {
  const { WASI } = require('node:wasi');
  const wasi = new WASI({ version: 'preview1', args: [], env: {}, preopens: {} });
  const mod = new WebAssembly.Module(readFileSync(file));
  process.exit(wasi.start(new WebAssembly.Instance(mod, wasi.getImportObject())));
}

const req = { contract_version: 1, id: 'ext-demo', version: '1.0.0', operation: 'read',
  workspace: { id: 'qa', name: 'Demo' }, grants: ['workspace.read'] };
function run(label, input) {
  const python = file.endsWith('.py');
  return new Promise((resolve, reject) => {
    const start = Date.now();
    const child = execFile(python ? 'python3' : process.execPath,
      python ? ['-I', file] : ['--liftoff-only', '--no-wasm-tier-up', __filename, file, 'guest'],
      { timeout: 2000, maxBuffer: 256 * 1024, encoding: 'utf8' },
      (error, stdout, stderr) => {
        const status = error ? error.code : 0;
        console.log(label, Date.now() - start, 'ms', status, error?.signal);
        if (error && (error.killed || error.signal || status !== 1)) return reject(error);
        resolve({ status, stdout, stderr });
      });
    child.stdin.on('error', reject);
    child.stdin.end(input);
  });
}

async function check() {
  const ok = await run('read', JSON.stringify(req));
  assert.equal(ok.status, 0, ok.stderr);
  assert.deepEqual(JSON.parse(ok.stdout), { contract_version: 1, data: req.workspace });
  const invalid = [{ id: 'ext-other' }, { version: '2.0.0' }, { contract_version: 2 },
    { operation: 'command' }, { workspace: {} }, { grants: ['case.read'] },
    { payload: 'a'.repeat(256 * 1024) }];
  const vectors = invalid.map(patch => [Object.keys(patch)[0], JSON.stringify({ ...req, ...patch })]);
  vectors.push(['malformed', '{']);
  for (const [label, input] of vectors) {
    const denied = await run(label, input);
    assert.equal(denied.status, 1, denied.stderr);
    assert.equal(denied.stdout, '');
  }
  console.log('PASS read=1 rejected=8');
}
check().catch(error => { console.error(error); process.exitCode = 1; });
