// Test-only runner for a locally built guest. Node WASI is not a security sandbox.
const {WASI} = require("node:wasi");
const {readFileSync} = require("node:fs");
const wasi = new WASI({version:"preview1", args:[], env:{}, preopens:{}});
const moduleBytes = readFileSync(process.argv[2]);
const guest = new WebAssembly.Instance(new WebAssembly.Module(moduleBytes), wasi.getImportObject());
process.exitCode = wasi.start(guest);
