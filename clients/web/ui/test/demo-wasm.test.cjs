const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {execFileSync} = require("node:child_process");

const repoRoot = path.resolve(__dirname, "../../../..");
const demoDir = path.join(repoRoot, "clients/web/ui/demo");

test("CASE-257: demo-mock.js wires __nervCoreWasm loader with safe JS fallback", () => {
  const src = fs.readFileSync(path.join(demoDir, "demo-mock.js"), "utf8");
  assert.match(src, /dataset\.wasm/);
  assert.match(src, /window\.__nervWasmReady\s*=\s*loadCoreWasm\(\)/);
  assert.match(src, /globalThis\.__nervCoreWasm/);
  assert.match(src, /wasmEvaluateReleaseReadiness/);
  assert.match(src, /wasmCheckZoneFlow/);
  assert.match(src, /engine:\s*"go-wasm"/);
  assert.match(src, /engine:\s*"js-fallback"/);
  // Syntax check via node --check
  execFileSync(process.execPath, ["--check", path.join(demoDir, "demo-mock.js")]);
});

test("CASE-257: build-demo.mjs compiles nerv-core.wasm, copies wasm_exec.js, and injects HTML tags", () => {
  const tmpBase = fs.mkdtempSync(path.join(os.tmpdir(), "nerv-demo-wasm-test-"));
  const stubSrc = path.join(tmpBase, "src");
  const stubOut = path.join(tmpBase, "out");
  try {
    fs.mkdirSync(stubSrc, {recursive: true});
    fs.writeFileSync(path.join(stubSrc, "console.js"), 'script.src = BASE + "/" + id + "/" + id + ".nocache.js";\n');
    fs.writeFileSync(path.join(stubSrc, "console.css"), "body { margin: 0; }\n");
    fs.writeFileSync(
      path.join(stubSrc, "index.html"),
      [
        "<!doctype html><html><head>",
        "<title>NERV - 운영 콘솔</title>",
        '<link rel="icon" href="/favicon.svg">',
        '<link rel="stylesheet" href="/console.css">',
        '<script src="/vendor/sayaya-ui.js"></script>',
        '<script src="/vendor/rxjs.umd.min.js"></script>',
        '<script src="/vendor/marked.umd.js"></script>',
        '<script defer src="/console.js"></script>',
        '<script src="/shell/shell.nocache.js"></script>',
        "</head><body></body></html>",
      ].join("\n"),
    );

    execFileSync(
      process.execPath,
      [path.join(demoDir, "build-demo.mjs"), stubSrc, stubOut, "/nerv", "v0.10.45", "--require-wasm"],
      {cwd: repoRoot, stdio: "pipe"},
    );

    const wasmPath = path.join(stubOut, "nerv-core.wasm");
    const wasmExecPath = path.join(stubOut, "wasm_exec.js");
    assert.ok(fs.existsSync(wasmPath), "expected nerv-core.wasm to be generated");
    assert.ok(fs.existsSync(wasmExecPath), "expected wasm_exec.js to be copied");

    // Verify WASM binary magic bytes: \0asm (0x00 0x61 0x73 0x6d)
    const header = fs.readFileSync(wasmPath).subarray(0, 4);
    assert.deepEqual([...header], [0x00, 0x61, 0x73, 0x6d], "expected valid WASM binary header");

    const indexHtml = fs.readFileSync(path.join(stubOut, "index.html"), "utf8");
    const notFoundHtml = fs.readFileSync(path.join(stubOut, "404.html"), "utf8");
    assert.match(indexHtml, /<script src="\/nerv\/wasm_exec\.js\?v=[0-9a-f]{10}"><\/script>/);
    assert.match(indexHtml, /data-wasm="\/nerv\/nerv-core\.wasm\?v=[0-9a-f]{10}"/);
    assert.equal(indexHtml, notFoundHtml, "404.html should match index.html");
  } finally {
    fs.rmSync(tmpBase, {recursive: true, force: true});
  }
});
