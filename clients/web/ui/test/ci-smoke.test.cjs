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
  write("test/plugin-residue-shell.cjs", "console.log('PASS shell ko')");
  const partial = run(0, "ci", actions);
  assert.equal(partial.status, 1);
  assert.match(partial.stderr, /Missing plugin residue/);
  write("test/plugin-residue-shell.cjs", `for(const lang of ["ko","en"]){
    console.log("PASS hidden-button "+lang);
    console.log("PASS shell "+lang);
  }`);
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

test("coupling QA checks both binaries and all signed files before and after execution", t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "coupling-qa-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const digest = data => require("node:crypto").createHash("sha256").update(data).digest("hex");
  const files = ["core.test", "regular.test"];
  const stub = `#!/bin/sh
echo "$0" >> ran
if [ "$0" = "$EMPTY_BINARY" ]; then echo PASS; exit 0; fi
if [ "$0" = "$SKIP_BINARY" ]; then
  echo "--- SKIP: TestPinnedCouplingLifecycle (0.00s)"
  exit 0
fi
for state in absent active updated rollback failure disabled removed restarted; do
  if [ "$0" = "$DUPLICATE_BINARY" ] && [ "$state" = active ]; then echo "PASS core state=active checks=8"; fi
  if [ "$0" = "$REORDER_BINARY" ]; then
    case "$state" in active) state=updated ;; updated) state=active ;; esac
  fi
  if [ "$0" = "$STOP_BINARY" ] && [ "$state" = failure ]; then
    echo "--- FAIL: TestPinnedCouplingLifecycle (2.01s)"
    exit 1
  fi
  if [ "$state" = failure ]; then
    echo 'analysis plugin=ext-org-coupling version=1.0.0 workspace="one" status=503'
    if [ "$0" = "$BAD_ISOLATION" ]; then
      echo 'analysis plugin=ext-org-coupling version=1.0.0 workspace="two" status=503'
    else
      echo 'analysis plugin=ext-org-coupling version=1.0.0 workspace="two" status=200'
    fi
  fi
  [ "$state" = "$OMIT" ] || echo "PASS core state=$state checks=8"
done
echo 'analysis plugin=ext-org-coupling version=1.0.0 workspace="two" status=200'
echo "--- PASS: TestPinnedCouplingLifecycle (0.01s)"
if [ "$TAMPER" = yes ]; then echo changed >> SHA256SUMS; fi
if [ "$0" = "$FAIL_BINARY" ]; then exit 1; fi
`;
  for (const binary of files) fs.writeFileSync(path.join(dir, binary), stub, {mode: 0o755});
  for (const version of ["1.0.0", "1.1.0"]) {
    fs.mkdirSync(path.join(dir, version, "dist"), {recursive: true});
    for (const name of ["artifact.bin", "manifest.json", "manifest.sig"]) {
      const file = version + "/dist/" + name;
      files.push(file);
      fs.writeFileSync(path.join(dir, file), name);
    }
  }
  const receipt = files.map(f => digest(fs.readFileSync(path.join(dir, f))) + "  " + f + "\n").join("");
  function run(expected, count, env = {}, list = receipt, hash = digest(list)) {
    fs.writeFileSync(path.join(dir, "SHA256SUMS"), list);
    const ran = path.join(dir, "ran");
    fs.writeFileSync(ran, "");
    const script = path.resolve(__dirname, "../../../../scripts/verify-org-coupling.sh");
    const result = spawnSync("sh", [script, "--qa", dir, hash],
      {encoding: "utf8", env: {...process.env, OMIT:"", TAMPER:"", SKIP_BINARY:"", FAIL_BINARY:"", STOP_BINARY:"", BAD_ISOLATION:"", EMPTY_BINARY:"", DUPLICATE_BINARY:"", REORDER_BINARY:"", ...env}});
    assert.equal(result.status, expected, result.stdout + result.stderr);
    assert.equal(fs.readFileSync(ran, "utf8"), ["./regular.test\n", "./core.test\n"].slice(0, count).join(""));
    return result;
  }
  run(0, 2);
  // A worker timeout after rollback must identify every unverified state.
  const stopped = run(1, 2, {STOP_BINARY:"./core.test"});
  assert.deepEqual(stopped.stderr.split("\n").filter(line => line.includes("missing core regression")),
    ["failure", "disabled", "removed", "restarted"].map(state => `core.test missing core regression ${state}`));
  run(1, 0, {}, receipt, "0".repeat(64));
  run(1, 0, {}, receipt.slice(receipt.indexOf("\n") + 1));
  run(1, 1, {TAMPER:"yes"});
  run(1, 2, {OMIT:"rollback"});
  // A successful sibling must never mask a skipped test or a late process failure.
  for (const binary of ["./regular.test", "./core.test"]) {
    const isolation = run(1, 2, {BAD_ISOLATION:binary});
    assert.ok(isolation.stderr.includes(binary.slice(2) + " missing failure isolation one=503 two=200"));
    for (const field of ["DUPLICATE_BINARY", "REORDER_BINARY", "EMPTY_BINARY"]) {
      const result = run(1, 2, {[field]: binary});
      assert.ok(result.stderr.includes(binary.slice(2) + " unexpected core state sequence"));
    }
    run(1, 2, {SKIP_BINARY:binary});
    run(1, 2, {FAIL_BINARY:binary});
  }
  fs.appendFileSync(path.join(dir, files.at(-1)), "changed");
  run(1, 0);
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

test("all CI jobs restore a reused checkout and isolate the source-free host", t => {
  const ci = fs.readFileSync(path.resolve(__dirname, "../../../../.github/workflows/ci.yml"), "utf8");
  const job = name => ci.split("\n  " + name + ":\n")[1].split(/\n  \S/)[0];
  const host = job("org-coupling-host");
  const analysis = job("org-analysis-host");
  assert.ok(analysis.includes("script=examples/ext-org-coupling/verify.sh"));
  const verify = fs.readFileSync(path.resolve(__dirname, "../../../../examples/ext-org-coupling/verify.sh"), "utf8");
  assert.ok(verify.split("\n  integration)")[1].includes('python3 "$src/verify-residue.py"'));
  assert.ok(verify.split("\n  integration)")[1].includes('sh "$src/../ext-org-analysis/qa.sh" "$COUPLING_RELEASES"'));
  const jobs = ["changes", "pr-go-test", "pr-ui-test", "go-test-core", "go-test-app",
    "console-smoke", "org-coupling-plugin", "org-coupling-host", "org-analysis-host"];
  assert.equal(ci.match(/uses: actions\/checkout@v4/g).length, jobs.length);
  for (const name of jobs) {
    const body = job(name);
    assert.doesNotMatch(body, /sparse-checkout:/);
    const afterCheckout = body.split("actions/checkout@v4\n")[1];
    const firstStep = afterCheckout.match(/^      - (.*)$/m);
    assert.equal(firstStep?.[1], name === "changes" ? "&restore-full-checkout" : "*restore-full-checkout", name);
  }
  const block = (body, name) => body.split(name)[1].split("run: |\n")[1]
    .split("\n      - ")[0].replace(/^          /gm, "");
  // The UI jobs default to clients/web/ui, even when sparse checkout hid it.
  assert.match(job("changes"), /&restore-full-checkout\n        name: .*\n        working-directory: \.\n/);
  const restore = block(job("changes"), "&restore-full-checkout");
  const isolate = block(host, "Start clean core").split("go build")[0];
  assert.match(isolate, /cd "\$out\/src"/);
  assert.match(analysis, /sh "\$script" integration/);
  assert.ok(analysis.includes('sh sdk/verify-services.sh "$out/services"'));
  assert.ok(!job("org-coupling-plugin").includes("sdk/verify-services.sh"));

  const temp = fs.mkdtempSync(path.join(os.tmpdir(), "org-checkout-"));
  t.after(() => fs.rmSync(temp, {recursive: true, force: true}));
  const cwd = path.join(temp, "workspace");
  const script = "examples/ext-org-coupling/verify.sh";
  const qa = "examples/ext-org-analysis/qa.sh";
  const pins = "scripts/testdata/org-coupling";
  for (const file of [script, qa, pins + "/releases.json", "cmd/nerv/main.go"]) {
    fs.mkdirSync(path.dirname(path.join(cwd, file)), {recursive: true});
    fs.writeFileSync(path.join(cwd, file), "fixture");
  }
  const env = {...process.env, RUNNER_TEMP: temp, GITHUB_WORKSPACE: cwd,
    GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: os.devNull};
  const run = (cmd, ...args) => {
    const result = spawnSync(cmd, args, {cwd, env, encoding: "utf8"});
    assert.equal(result.status, 0, result.stderr);
    return result.stdout;
  };
  const git = (...args) => run("git", ...args);
  git("init", "-q");
  git("add", ".");
  git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "-qm", "fixture");
  git("config", "--local", "core.sparseCheckout", "true");
  fs.writeFileSync(path.join(cwd, ".git/info/sparse-checkout"), "/*\n!/examples/ext-org-coupling/\n!/examples/ext-org-analysis/\n");
  git("checkout", "-qf", "--detach", "HEAD");
  assert.match(git("ls-files", "-t", script), /^S /);
  assert.match(git("ls-files", "-t", qa), /^S /);
  for (let round = 0; round < 2; round++) {
    for (const task of [host, analysis]) {
      git("sparse-checkout", "disable");
      git("config", "--local", "--unset-all", "extensions.worktreeConfig");
      git("checkout", "-qf", "--detach", "HEAD");
      run("bash", "-eo", "pipefail", "-c", restore);
      if (task === host) {
        run("bash", "-eo", "pipefail", "-c", isolate +
          "test -f cmd/nerv/main.go && test ! -e examples/ext-org-coupling && test ! -e " + pins);
      }
      assert.ok(fs.existsSync(path.join(cwd, script)));
      assert.ok(fs.existsSync(path.join(cwd, qa)));
      assert.doesNotMatch(git("ls-files", "-t"), /^S /m);
      assert.doesNotMatch(git("config", "--list"), /^(core\.sparsecheckout(cone)?|index\.sparse)=/mi);
      assert.equal(fs.existsSync(path.join(cwd, ".git/info/sparse-checkout")), false);
      assert.equal(git("status", "--porcelain"), "");
    }
  }
});

test("coupling lifecycle waits for builds and browser checks on PR and release", () => {
  const ci = fs.readFileSync(path.resolve(__dirname, "../../../../.github/workflows/ci.yml"), "utf8");
  const host = ci.split("\n  org-coupling-host:\n")[1].split(/\n  \S/)[0];
  const needs = host.match(/needs: \[([^\]]+)\]/)[1].split(/,\s*/);
  for (const job of ["changes", "org-coupling-plugin", "pr-go-test", "pr-ui-test",
                     "go-test-core", "go-test-app", "console-smoke"]) {
    assert.ok(needs.includes(job), "host must wait for " + job);
  }
  assert.match(host, /!cancelled\(\).*workflow_dispatch.*needs\.changes\.outputs\.coupling/);
  for (const cmd of ["nerv", "nerv-web"]) {
    assert.ok(host.includes(`go build -o "$out/${cmd}" ./cmd/${cmd}\n`));
  }
  assert.ok(host.includes("runs-on: [self-hosted, nerv-local, macOS]"));
  assert.match(host, /test "\$\(uname -s\)" = Darwin[\s\S]*command -v sandbox-exec\n[\s\S]*go test -race[^\n]*TestDarwinShortTempSeatbelt/);
  assert.ok(host.includes("TestDarwinShortTempSeatbelt"));
  assert.ok(host.includes("TestReviewRound11_LiveStreamOutputClosedCaseCASExternalSandboxVerifierHistoryAndSubpathGateway"));
  assert.match(host, /scripts\/check-coupling-absent\.py[\s\S]*scripts\/verify-org-coupling\.sh/);
});

test("PR filter and gate preserve changed packages and reject missing required jobs", t => {
  const root = path.resolve(__dirname, "../../../..");
  const ci = fs.readFileSync(path.join(root, ".github/workflows/ci.yml"), "utf8");
  const jobName = ci.includes("\n  org-analysis-host:\n") ? "org-analysis-host" : "org-coupling";
  const integration = ci.split("\n  " + jobName + ":\n")[1].split(/\n  \S/)[0];
  const expected = ["changes", "pr-go-test", "pr-ui-test", "go-test-core", "go-test-app", "console-smoke"];
  if (jobName === "org-analysis-host") expected.splice(1, 0, "org-coupling-host");
  assert.ok(integration.includes("needs: [" + expected.join(", ") + "]"));
  assert.match(integration, /!cancelled\(\).*workflow_dispatch.*outputs\.coupling/);
  const run = (job, env, stub = "") => {
    const section = ci.split("\n  " + job + ":\n")[1].split(/\n  \S/)[0];
    const step = job === "changes" ? section.split("id: filter\n")[1] : section;
    const body = step.split("run: |\n")[1].split("\n      - ")[0];
    return spawnSync("bash", ["-e", "-c", stub + "\n" + body.replace(/^          /gm, "")],
      {cwd: root, encoding: "utf8", env: {...process.env, ...env}});
  };
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "pr-filter-"));
  t.after(() => fs.rmSync(dir, {recursive: true, force: true}));
  const GITHUB_OUTPUT = path.join(dir, "output");
  for (const [FILES, packages, ui, coupling = false] of [
    ["docs/readme.md", "", false],
    ["go.sum", "./...", false],
    ["internal/app/a.go\ninternal/app/b.go\ninternal/adapter/web/a.go", "./internal/app ./internal/adapter/web", false],
    ["clients/web/ui/test/a.cjs", "", true],
    ["scripts/verify-package-isolation.py", "", true],
    [".github/workflows/ci.yml", "", true, true],
    ["examples/ext-org-coupling/main.go.tmpl", "", false, true],
    ["examples/ext-org-coupling/ui.js", "", false, true],
    ["examples/ext-org-analysis/main.go.tmpl", "", false, true],
    ["examples/ext-org-analysis/ui.js", "", false, true],
    ["examples/ext-org-analysis/qa.sh", "", false, true],
    ["examples/ext-org-coupling/verify-residue.py", "", false, true],
    ["internal/adapter/web/org_coupling_residue_test.go", "./internal/adapter/web", false, true],
    ["clients/web/ui/test/plugin-residue-shell.cjs", "", true],
    ["examples/ext-org-coupling/verify.sh", "", false, true],
    ["internal/adapter/web/org_coupling_integration_test.go", "./internal/adapter/web", false, true],
    ["internal/app/org_impact.go", "./internal/app", false, true],
    ["internal/app/connectors.go", "./internal/app", false, true],
    ["internal/adapter/web/package_services.go", "./internal/adapter/web", false, true],
    ["sdk/testdata/services/standalone.py", "", false, true],
    ["internal/adapter/web/org_analysis.go", "./internal/adapter/web", false, true],
    ["sdk/organalysis/contract.go", "./sdk/organalysis", false, true],
    ["scripts/verify-org-coupling.sh", "", false, true],
    ["scripts/check-coupling-absent.py", "", false, true],
    ["scripts/testdata/org-coupling/releases.json", "", false, true],
    ["sdk/pluginmanifest/manifest.go", "./sdk/pluginmanifest", false, true],
    ["internal/adapter/pluginruntime/worker.go", "./internal/adapter/pluginruntime", false, true],
    ["internal/app/org_coupling.go", "./internal/app", false, true],
    ["internal/adapter/web/org_coupling_plugin.go\ndocs/readme.md", "./internal/adapter/web", false, true],
  ]) {
    fs.writeFileSync(GITHUB_OUTPUT, "");
    const result = run("changes", {FILES, GITHUB_OUTPUT}, 'git() { echo "$FILES"; }');
    assert.equal(result.status, 0, result.stderr);
    assert.equal(fs.readFileSync(GITHUB_OUTPUT, "utf8"),
      `go=${!!packages}\ngo_packages=${packages}\nui=${ui}\ncoupling=${coupling}\ndocs_only=${!packages && !ui && !coupling}\n`);
  }
  assert.notEqual(run("changes", {GITHUB_OUTPUT}, "git() { return 1; }").status, 0);
  assert.equal(run("org-coupling", {ANALYSIS:"success", PLUGIN:"success", HOST:"success"}).status, 0);
  for (const result of ["skipped", "cancelled", "failure", ""]) {
    assert.equal(run("org-coupling", {ANALYSIS:result, PLUGIN:"success", HOST:"success"}).status, 1);
    assert.equal(run("org-coupling", {ANALYSIS:"success", PLUGIN:result, HOST:"success"}).status, 1);
    assert.equal(run("org-coupling", {ANALYSIS:"success", PLUGIN:"success", HOST:result}).status, 1);
  }
  const gate = {CHANGES_RESULT:"success", GO_REQUIRED:"true", UI_REQUIRED:"false", GO_RESULT:"success", UI_RESULT:"skipped",
    COUPLING_REQUIRED:"false", COUPLING_RESULT:"skipped"};
  assert.equal(run("pr-gate", gate).status, 0);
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
  const analysisHash = require("node:crypto").createHash("sha256").update("1.0.0").digest("hex");
  for (const binary of files.slice(0, 2)) fs.writeFileSync(path.join(root, binary), `#!/bin/sh
[ "$1" = -test.run ] && [ "$2" = '^(TestCouplingLifecycle|TestAnalysisOnlyFirstInstall)$' ] &&
  [ "$3" = -test.timeout ] && [ "$4" = 3m ] && [ "$5" = -test.v ] || exit 2
if [ "$0" != "./$TARGET" ]; then OMIT=""; CODE=0; fi
if [ "$OMIT" = empty ]; then echo "PASS"; exit 0; fi
echo "=== RUN   TestCouplingLifecycle"
if [ "$OMIT" = skip ]; then echo "    --- SKIP: TestCouplingLifecycle/required (0.00s)"; fi
for state in ${states}; do
  if [ "$OMIT" = duplicate ] && [ "$state" = active ]; then echo "PASS core state=active checks=8"; fi
  if [ "$OMIT" = reordered ]; then
    case "$state" in
      updated) state=rollback ;;
      rollback) state=updated ;;
    esac
  fi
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
if [ "$OMIT" != lifecycle ]; then echo "--- PASS: TestCouplingLifecycle (0.01s)"; fi
if [ "$OMIT" = first ]; then exit 0; fi
if [ "$OMIT" != run ]; then echo "=== RUN   TestAnalysisOnlyFirstInstall"; fi
if [ "$OMIT" = timeout ]; then echo "panic: test timed out after 3m"; exit 2; fi
if [ "$OMIT" = first-skip ]; then echo "--- SKIP: TestAnalysisOnlyFirstInstall (0.01s)"; fi
hash=${analysisHash}
if [ "$OMIT" = hash ]; then hash=wrong; fi
echo "    test.go:1: registered analysis-only 1.0.0 $hash"
if [ "$OMIT" != access ]; then echo "PASS analysis_only_first_install impact=200(verdict=inconclusive) diagnose=403 analysis_read=200 workspace_two=403"; fi
if [ "$OMIT" != frame ]; then echo "PASS analysis_only_first_install frame_match=true revoked_disable_remove=403 core_checks=8"; fi
if [ "$OMIT" = duplicate-first ]; then echo "--- PASS: TestAnalysisOnlyFirstInstall (0.01s)"; fi
if [ "$OMIT" != result ]; then echo "--- PASS: TestAnalysisOnlyFirstInstall (0.01s)"; fi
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
    const summary = binary + " candidate=" + candidate + " receipt=" +
      require("node:crypto").createHash("sha256").update(sums.stdout).digest("hex") +
      " analysis_1.0.0=" + analysisHash + " exit=";
    assert.ok(ok.stdout.includes(summary + "0\n"));
    for (const invalid of ["lifecycle", "first", "run", "result", "first-skip", "duplicate-first",
                           "hash", "access", "frame", "timeout"]) {
      const rejected = run(invalid, "0", binary);
      assert.equal(rejected.status, 1, binary + " " + invalid);
      assert.ok(rejected.stdout.includes(summary + (invalid === "timeout" ? "2" : "0") + "\n"));
    }
    // A PASS line can precede a nonzero process exit. Check the shell result
    // and the receipt independently for each host.
    const late = run("", "17", binary);
    assert.equal(late.status, 1);
    assert.ok(late.stdout.includes(summary + "17\n"));
    assert.match(late.stdout, /QA exit=1\n$/);
    assert.equal(run("skip", "0", binary).status, 1);
    const empty = run("empty", "0", binary);
    assert.equal(empty.status, 1);
    assert.deepEqual(empty.stderr.trim().split("\n"),
      states.split(" ").map(state => binary + " missing core state " + state));
    for (const invalid of ["duplicate", "reordered"]) {
      const result = run(invalid, "0", binary);
      assert.equal(result.status, 1);
      assert.ok(result.stderr.includes(binary + " unexpected core state sequence"));
    }
    const partial = run("restarted", "0", binary);
    assert.equal(partial.status, 1);
    assert.ok(partial.stderr.includes(binary + " missing core state restarted"));
  }
  // Include interruptions during the analysis update and the second
  // workspace read after fault injection, before analysis_only.
  const ordered = states.split(" ");
  for (const firstMissing of ["coupling_only", "active", "updated", "rollback", "analysis_only"]) {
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
