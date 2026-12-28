const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {spawnSync} = require("node:child_process");

test("CI demo smoke serves the selected base, preserves failures and closes the server", async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "smoke-fixture-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  for (const folder of ["test", "demo", "build/demo", "tmp"]) {
    fs.mkdirSync(path.join(dir, folder), {recursive: true});
  }
  const write = (file, text) => fs.writeFileSync(path.join(dir, file), text, {mode: 0o700});
  fs.copyFileSync(path.join(__dirname, "../demo/ci-smoke.py"), path.join(dir, "demo/ci-smoke.py"));
  write("build/demo/index.html", "fixture");
  write("test/package-lock.json", "{}");
  write("npm", `#!/bin/sh
echo "$@" >> ../commands
mkdir -p node_modules/playwright
echo 'exports.chromium={executablePath:()=> "browser"};' > node_modules/playwright/index.js
`);
  write("npx", `#!/bin/sh
echo "$@" >> ../commands
touch browser
`);
  write("demo/demo-smoke.cjs", `
    const url = process.argv[2];
    fetch(url).then(r => r.text()).then(body => {
      require("node:assert/strict").equal(body, "fixture");
      console.error("browser diagnostic");
      process.exitCode = Number(process.env.EXIT_CODE);
    });`);
  const run = exit => spawnSync("python3", ["demo/ci-smoke.py"], {
    cwd: dir, encoding: "utf8", timeout: 15000,
    env: {...process.env, PATH: dir + path.delimiter + process.env.PATH,
      DEMO_BASE: "/fixture", TMPDIR: path.join(dir, "tmp"), EXIT_CODE: String(exit)}
  });
  for (const code of [0, 37]) {
    const result = run(code);
    assert.equal(result.status, code, result.stderr);
    assert.match(result.stderr, /browser diagnostic/);
    const url = result.stdout.match(/http:\/\/127\.0\.0\.1:\d+\/fixture\//)[0];
    await assert.rejects(fetch(url), err => err.cause?.code === "ECONNREFUSED");
    assert.deepEqual(fs.readdirSync(path.join(dir, "tmp")), []);
  }
  assert.deepEqual(fs.readFileSync(path.join(dir, "commands"), "utf8").trim().split("\n"),
    ["ci --no-audit --no-fund --prefer-offline", "playwright install chromium"]);
  write("test/package-lock.json", "changed");
  write("npm", "#!/bin/sh\necho install-failed >&2\nexit 23\n");
  const failed = run(0);
  assert.equal(failed.status, 23);
  assert.match(failed.stderr, /install-failed/);
  assert.doesNotMatch(failed.stdout, /Chromium smoke/);
});

test("CI checks assets before assembly and shares only the Chromium demo smoke", () => {
  const read = file => fs.readFileSync(path.resolve(__dirname, file), "utf8");
  const ci = read("../../../../.github/workflows/ci.yml");
  const pages = read("../../../../.github/workflows/console-demo-pages.yml");
  const pr = ci.slice(ci.indexOf("  pr-ui-test:"), ci.indexOf("  pr-gate:"));
  const candidate = ci.slice(ci.indexOf("  console-smoke:"));
  assert.match(pr, /node shell-ui\/assemble-assets\.mjs --check[\s\S]*\.\/gradlew assembleConsole/);
  assert.doesNotMatch(pr, /node --test|\s-x\s+uiUnitTest/);
  const gradle = read("../build.gradle.kts");
  assert.match(gradle, /include\("\*\.test\.\*"\)/);
  assert.match(gradle, /"assembleConsole"\)\s*\{\s*dependsOn\([^)]*uiUnitTest/);
  for (const job of [pr, candidate, pages]) {
    assert.equal(job.match(/python3 demo\/ci-smoke\.py/g)?.length, 1);
    assert.match(job, /node demo\/build-demo\.mjs[\s\S]*python3 demo\/ci-smoke\.py/);
    assert.equal(job.includes("npm run test:e2e"), job !== pages);
  }
  assert.match(pages, /if: \$\{\{ inputs\.run_smoke == true \}\}\s+run: python3 demo\/ci-smoke\.py/);
});
