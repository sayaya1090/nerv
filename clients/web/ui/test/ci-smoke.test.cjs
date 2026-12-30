const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {spawnSync} = require("node:child_process");

test("integrated QA rejects missing and partial document packages before running Go", t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "package-candidate-"));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  const script = "scripts/verify-document-package.py";
  fs.mkdirSync(path.join(root, "scripts"));
  fs.copyFileSync(path.resolve(__dirname, "../../../..", script), path.join(root, script));
  const pkg = path.join(root, "internal/adapter/documentapproval");
  fs.mkdirSync(pkg, {recursive: true});
  for (const partial of [false, true]) {
    if (partial) fs.writeFileSync(path.join(pkg, "package.go"), "package documentapproval");
    const result = spawnSync("python3", [script], {cwd: root, encoding: "utf8"});
    assert.equal(result.status, 1);
    assert.match(result.stderr, /BLOCKED: document-approval package missing from candidate/);
    assert.equal(result.stderr.includes("documentapproval/package.go"), !partial);
    assert.match(result.stderr, /documentapproval\/bundle\.mjs/);
    assert.match(result.stderr, /document_package_test\.go/);
    assert.match(result.stderr, /document-package\.cjs/);
  }
});

test("CI demo smoke serves the selected base, preserves failures and closes the server", async t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "smoke-fixture-"));
  const dir = path.join(root, "clients/web/ui");
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  for (const folder of ["test", "demo", "build/demo", "tmp"]) {
    fs.mkdirSync(path.join(dir, folder), {recursive: true});
  }
  const write = (file, text) => fs.writeFileSync(path.join(dir, file), text, {mode: 0o700});
  fs.copyFileSync(path.join(__dirname, "../demo/ci-smoke.py"), path.join(dir, "demo/ci-smoke.py"));
  fs.mkdirSync(path.join(root, "scripts"));
  write("go", '#!/bin/sh\necho "$@" >> checks\n');
  write("../../../scripts/verify-package-isolation.py", 'import sys; assert sys.argv[1:] == ["--matrix"]; open("checks", "a").write("isolated\\n")');
  write("../../../scripts/verify-document-package.py", 'open("checks", "a").write("matrix\\n")\nraise SystemExit(23)');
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
  const run = (exit, workflow = "demo", overrides = {}) => spawnSync("python3", ["demo/ci-smoke.py"], {
    cwd: dir, encoding: "utf8", timeout: 15000,
    env: {...process.env, PATH: dir + path.delimiter + process.env.PATH,
      GITHUB_ACTIONS: "false", GITHUB_WORKFLOW: workflow, DEMO_BASE: "/fixture",
      TMPDIR: path.join(dir, "tmp"), EXIT_CODE: String(exit), ...overrides}
  });
  for (const code of [0, 37]) {
    const result = run(code);
    assert.equal(result.status, code, result.stderr);
    assert.match(result.stderr, /browser diagnostic/);
    const url = result.stdout.match(/http:\/\/127\.0\.0\.1:\d+\/fixture\//)[0];
    await assert.rejects(fetch(url), err => err.cause?.code === "ECONNREFUSED");
    assert.deepEqual(fs.readdirSync(path.join(dir, "tmp")), []);
  }
  const checks = path.join(root, "checks");
  assert.equal(fs.existsSync(checks), false);
  const ci = run(0, "ci");
  assert.equal(ci.status, 23, ci.stderr);
  assert.doesNotMatch(ci.stdout, /PASS package QA/);
  assert.deepEqual(fs.readFileSync(checks, "utf8").trim().split("\n"), [
    "test ./internal/arch -run ^TestPackageBoundaries$ -count=1 -v", "isolated", "matrix"
  ]);
  assert.deepEqual(fs.readFileSync(path.join(dir, "commands"), "utf8").trim().split("\n"),
    ["ci --no-audit --no-fund --prefer-offline", "playwright install chromium"]);
  write("git", '#!/bin/sh\necho checkout\necho candidate-tree\n');
  const actions = {GITHUB_ACTIONS: "true", GITHUB_SHA: "checkout", GITHUB_SERVER_URL: "https://github.com",
    GITHUB_REPOSITORY: "fixture/project", GITHUB_RUN_ID: "42", GITHUB_RUN_ATTEMPT: "2"};
  const mismatch = run(0, "ci", {...actions, GITHUB_SHA: "other"});
  assert.equal(mismatch.status, 1);
  assert.match(mismatch.stderr, /does not match GITHUB_SHA/);
  write("../../../scripts/verify-document-package.py", "pass");
  const passed = run(0, "ci", actions);
  assert.equal(passed.status, 0, passed.stderr);
  assert.ok(passed.stdout.includes("commit=checkout tree=candidate-tree run=https://github.com/fixture/project/actions/runs/42/attempts/2"));
  assert.match(passed.stdout, /PASS package QA/);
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
