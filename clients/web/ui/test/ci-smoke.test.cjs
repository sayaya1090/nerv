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
  write("test/ci-browser-files.txt", "browser.test.cjs\n");
  write("test/browser.test.cjs", `const test = require('node:test');
    test('full-app assembleConsole regression', {skip: process.env.FIXTURE === 'skip'}, () => {
      if (process.env.FIXTURE === 'fail') throw Error('misaligned footer');
    });
    if (process.env.FIXTURE !== 'missing') test('CASE-NERV-1336 (Browser)', () => {});`);
  write("npm", `#!/bin/sh
echo "$@" >> ../commands
mkdir -p node_modules/playwright
echo 'exports.chromium={executablePath:()=> require("path").resolve("browser")};' > node_modules/playwright/index.js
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
      NODE_TEST_CONTEXT: undefined, CHROME_BIN: undefined, NERV_CHROME_PATH: undefined,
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
  for (const FIXTURE of ["skip", "missing", "fail"]) {
    const result = run(0, "ci", {FIXTURE});
    assert.equal(result.status, 1);
    if (FIXTURE === "fail") assert.match(result.stdout, /misaligned footer/);
    else assert.match(result.stderr, /missing or skipped/);
  }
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
  assert.match(ci, /^name: ci$/m);
  const pages = read("../../../../.github/workflows/console-demo-pages.yml");
  const pr = ci.slice(ci.indexOf("  pr-ui-test:"), ci.indexOf("  pr-gate:"));
  const candidate = ci.slice(ci.indexOf("  console-smoke:"));
  assert.match(pr, /node shell-ui\/assemble-assets\.mjs --check[\s\S]*\.\/gradlew assembleConsole/);
  assert.doesNotMatch(pr, /node --test|\s-x\s+uiUnitTest/);
  const gradle = read("../build.gradle.kts");
  assert.match(gradle, /include\("\*\.test\.\*"\)/);
  assert.match(gradle, /"assembleConsole"\)\s*\{\s*dependsOn\([^)]*uiUnitTest/);
  for (const job of [pr, candidate, pages]) {
    assert.equal(job.includes("assembleConsole -PciPostBuildChecks"), job !== pages);
    assert.equal(job.match(/python3 demo\/ci-smoke\.py/g)?.length, 1);
    assert.match(job, /node demo\/build-demo\.mjs[\s\S]*python3 demo\/ci-smoke\.py/);
    assert.equal(job.includes("npm run test:e2e"), job !== pages);
  }
  assert.match(pages, /if: \$\{\{ inputs\.run_smoke == true \}\}\s+run: python3 demo\/ci-smoke\.py/);
});

test("PR filter and gate preserve changed packages and reject missing required jobs", t => {
  const root = path.resolve(__dirname, "../../../..");
  const ci = fs.readFileSync(path.join(root, ".github/workflows/ci.yml"), "utf8");
  const integration = ci.slice(ci.indexOf("  org-coupling:"), ci.indexOf("  pr-ui-test:"));
  assert.match(integration, /needs: \[changes, pr-go-test, pr-ui-test, go-test-core, go-test-app, console-smoke, agent-runtime\]/);
  assert.match(integration, /!cancelled\(\).*workflow_dispatch.*outputs\.coupling/);
  const runtimeJob = ci.split("\n  agent-runtime:\n")[1].split(/\n  \S/)[0];
  assert.match(runtimeJob, /!cancelled\(\).*workflow_dispatch.*outputs\.runtime == 'true'/);
  assert.match(runtimeJob, /run: sh scripts\/verify-agent-runtime\.sh\s*$/);
  assert.match(ci, /needs: \[changes, pr-go-test, pr-ui-test, org-coupling, agent-runtime\]/);
  assert.match(ci, /needs: \[go-test-core, go-test-app, agent-runtime\]/);
  assert.equal(ci.split("RUNTIME_RESULT: ${{ needs.agent-runtime.result }}").length, 3);
  const run = (job, env, stub = "") => {
    const body = ci.split("\n  " + job + ":\n")[1]
      .split("run: |\n")[1].split(/\n  \S/)[0];
    return spawnSync("bash", ["-e", "-c", stub + "\n" + body.replace(/^          /gm, "")],
      {cwd: root, encoding: "utf8", env: {...process.env, RUNNER_TEMP:dir, ...env}});
  };
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pr-filter-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const GITHUB_OUTPUT = path.join(dir, "output");
  for (const [FILES, packages, ui, coupling = false, runtime = false] of [
    ["docs/readme.md", "", false],
    ["go.sum", "./...", false, false, true],
    ["scripts/verify-agent-runtime.sh", "", false, false, true],
    ["sdk/agentruntime/bundled/magi/runtime.json", "", false, true, true],
    ["sdk/agentruntime/profile.go", "./sdk/agentruntime", false, true, true],
    ["internal/adapter/delegate/cli_exec.go\ndocs/readme.md", "./internal/adapter/delegate", false, false, true],
    ["internal/adapter/engine/bootstrap.go", "./internal/adapter/engine", false, false, true],
    ["internal/adapter/config/toml_parse.go", "./internal/adapter/config", false, false, true],
    ["internal/port/port.go", "./internal/port", false, false, true],
    ["internal/app/runtime_plugins.go", "./internal/app", false, false, true],
    ["internal/adapter/web/runtime_plugin_test.go", "./internal/adapter/web", false, false, true],
    ["internal/adapter/web/projection_seats.go", "./internal/adapter/web", false, false, true],
    ["internal/app/a.go\ninternal/app/b.go\ninternal/adapter/web/a.go", "./internal/app ./internal/adapter/web", false],
    ["clients/web/ui/test/a.cjs", "", true],
    ["scripts/verify-package-isolation.py", "", true],
    [".github/workflows/ci.yml", "", true, true, true],
    ["examples/ext-org-coupling/main.go.tmpl", "", false, true],
    ["examples/ext-org-coupling/ui.js", "", false, true],
    ["examples/ext-org-analysis/main.go.tmpl", "", false, true],
    ["examples/ext-org-analysis/ui.js", "", false, true],
    ["internal/app/org_impact.go", "./internal/app", false, true],
    ["internal/adapter/web/org_analysis.go", "./internal/adapter/web", false, true],
    ["sdk/organalysis/contract.go", "./sdk/organalysis", false, true],
    ["sdk/pluginmanifest/manifest.go", "./sdk/pluginmanifest", false, true],
    ["internal/adapter/pluginruntime/worker.go", "./internal/adapter/pluginruntime", false, true],
    ["internal/app/org_coupling.go", "./internal/app", false, true],
    ["internal/adapter/web/org_coupling_plugin.go\ndocs/readme.md", "./internal/adapter/web", false, true],
  ]) {
    fs.writeFileSync(GITHUB_OUTPUT, "");
    const result = run("changes", {FILES, GITHUB_OUTPUT}, 'git() { echo "$FILES"; }');
    assert.equal(result.status, 0, result.stderr);
    assert.equal(fs.readFileSync(GITHUB_OUTPUT, "utf8"),
      `go=${!!packages}\ngo_packages=${packages}\nui=${ui}\ncoupling=${coupling}\nruntime=${runtime}\ndocs_only=${!packages && !ui && !coupling && !runtime}\n`);
  }
  assert.notEqual(run("changes", {GITHUB_OUTPUT}, "git() { return 1; }").status, 0);
  assert.notEqual(run("changes", {GITHUB_OUTPUT}, "git() { return 0; }").status, 0);
  assert.notEqual(run("changes", {GITHUB_OUTPUT, RUNNER_TEMP:path.join(dir, "missing")}, "git() { echo go.sum; }").status, 0);
  const gate = {CHANGES_RESULT:"success", GO_REQUIRED:"true", UI_REQUIRED:"false", GO_RESULT:"success", UI_RESULT:"skipped",
    COUPLING_REQUIRED:"false", COUPLING_RESULT:"skipped", RUNTIME_REQUIRED:"false", RUNTIME_RESULT:"skipped"};
  assert.equal(run("pr-gate", gate).status, 0);
  const required = {...gate, RUNTIME_REQUIRED:"true", RUNTIME_RESULT:"success"};
  const release = {CORE_RESULT:"success", APP_RESULT:"success", RUNTIME_RESULT:"success"};
  assert.equal(run("pr-gate", required).status, 0);
  assert.equal(run("pr-gate", {...required, RUNTIME_REQUIRED:""}).status, 1);
  assert.equal(run("go-test", release).status, 0);
  for (const result of ["skipped", "failure", "cancelled", ""]) {
    assert.equal(run("pr-gate", {...required, RUNTIME_RESULT:result}).status, 1);
    for (const key of Object.keys(release)) {
      assert.equal(run("go-test", {...release, [key]:result}).status, 1);
    }
  }
  const plugin = {...gate, GO_REQUIRED:"false", GO_RESULT:"skipped", COUPLING_REQUIRED:"true"};
  assert.equal(run("pr-gate", {...plugin, COUPLING_RESULT:"success"}).status, 0);
  for (const COUPLING_RESULT of ["skipped", "failure", "cancelled", ""]) {
    assert.equal(run("pr-gate", {...plugin, COUPLING_RESULT}).status, 1);
  }
  for (const invalid of [{GO_RESULT:"skipped"}, {UI_REQUIRED:"true"}, {GO_RESULT:"failure"}, {CHANGES_RESULT:"failure"}]) {
    assert.equal(run("pr-gate", {...gate, ...invalid}).status, 1);
  }
});

test("CI defers every browser-dependent test file exactly once", () => {
  const files = fs.readFileSync(path.join(__dirname, "ci-browser-files.txt"), "utf8").trim().split("\n");
  const matrix = "optional-feature-packages.test.cjs";
  const browserFiles = fs.readdirSync(__dirname).filter(name =>
    name.endsWith(".test.cjs") && /\bt\.skip\(/.test(fs.readFileSync(path.join(__dirname, name), "utf8")));
  assert.deepEqual([...files, matrix].sort(), browserFiles.sort());
  assert.ok(fs.readFileSync(path.resolve(__dirname, "../../../../scripts/verify-package-isolation.py"), "utf8").includes(matrix));
});

test("organization QA requires every release file and lifecycle state", t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "org-qa-"));
  t.after(() => fs.rmSync(root, {recursive: true, force: true}));
  const script = path.resolve(__dirname, "../../../../examples/ext-org-analysis/qa.sh");
  const files = ["core.test", "race.test", "SOURCE"];
  const candidate = "a".repeat(40);
  fs.writeFileSync(path.join(root, "SOURCE"), candidate + " " + "b".repeat(64) + "\n");
  for (const prefix of ["", "analysis/"]) {
    for (const version of ["1.0.0", "1.1.0"]) {
      const dir = prefix + version + "/dist";
      fs.mkdirSync(path.join(root, dir), {recursive: true});
      for (const file of ["artifact.bin", "manifest.json"]) {
        files.push(dir + "/" + file);
        fs.writeFileSync(path.join(root, dir, file), version);
      }
    }
  }
  const states = "absent coupling_only active updated rollback failure analysis_only disabled removed restarted";
  for (const binary of files.slice(0, 2)) fs.writeFileSync(path.join(root, binary), `#!/bin/sh
if [ "$0" != "./$TARGET" ]; then OMIT=""; CODE=0; fi
if [ "$OMIT" = skip ]; then echo "    --- SKIP: TestCouplingLifecycle/required (0.00s)"; fi
for state in ${states}; do
  if [ "$OMIT" = "stop-$state" ]; then
    echo "--- FAIL: TestCouplingLifecycle (2.00s)"
    exit 1
  fi
  if [ "$OMIT" = "short-$state" ]; then
    echo "PASS core state=$state checks=7"
  elif [ "$state" != "$OMIT" ]; then
    echo "PASS core state=$state checks=8"
  fi
done
echo "--- PASS: TestCouplingLifecycle (0.01s)"
exit "$CODE"
`, {mode: 0o755});
  const run = (OMIT = "", CODE = "0", TARGET = "core.test", revision = candidate) => spawnSync("sh", [
    script, root, require("node:crypto").createHash("sha256").update(fs.readFileSync(receipt)).digest("hex"), revision,
  ], {
    env: {...process.env, OMIT, CODE, TARGET}, encoding: "utf8",
  });
  const sums = spawnSync("shasum", ["-a", "256", ...files], {cwd: root, encoding: "utf8"});
  assert.equal(sums.status, 0, sums.stderr);
  const receipt = path.join(root, "SHA256SUMS");
  fs.writeFileSync(receipt, sums.stdout);
  const ok = run();
  assert.equal(ok.status, 0, ok.stderr);
  assert.match(ok.stdout, /QA exit=0\n$/);
  for (const binary of files.slice(0, 2)) {
    // A PASS line can precede a nonzero process exit. Check the shell result
    // and the receipt independently for each host.
    const late = run("", "17", binary);
    assert.equal(late.status, 1);
    assert.match(late.stdout, /QA exit=1\n$/);
    assert.equal(run("skip", "0", binary).status, 1);
    const partial = run("restarted", "0", binary);
    assert.equal(partial.status, 1);
    assert.ok(partial.stderr.includes(binary + " missing core state restarted"));
  }
  // A complete regular run must not mask a race host stopping during
  // coupling installation, analysis installation, or rollback.
  const ordered = states.split(" ");
  for (const firstMissing of ["coupling_only", "active", "rollback"]) {
    const stopped = run("stop-" + firstMissing, "0", "race.test");
    assert.equal(stopped.status, 1);
    assert.match(stopped.stdout, /QA exit=1\n$/);
    assert.deepEqual(stopped.stderr.trim().split("\n"),
      ordered.slice(ordered.indexOf(firstMissing))
        .map(state => `race.test missing core state ${state}`));
  }
  const short = run("short-active", "0", "race.test");
  assert.equal(short.status, 1);
  assert.equal(short.stderr.trim(), "race.test missing core state active");
  const wrong = run("", "0", "core.test", "c".repeat(40));
  assert.equal(wrong.status, 1);
  assert.match(wrong.stderr, /candidate revision mismatch/);
  assert.doesNotMatch(wrong.stdout, /Running core/);
  const lines = sums.stdout.trimEnd().split("\n");
  lines[0] = lines[1];
  fs.writeFileSync(receipt, lines.join("\n") + "\n");
  assert.equal(run().status, 1);
});
