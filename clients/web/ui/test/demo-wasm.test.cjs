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

test("CASE-NERV-546: demo-mock.js exposes refreshed seeds and mock APIs for recent features", async () => {
  const vm = require("node:vm");
  const src = fs.readFileSync(path.join(demoDir, "demo-mock.js"), "utf8");
  let capturedFetch = null;
  const fakeWindow = {
    location: new URL("http://demo.local/"),
    WebSocket: class {},
    fetch: () => { throw new Error("unexpected real fetch"); },
  };
  const sandbox = {
    window: fakeWindow,
    globalThis: fakeWindow,
    location: fakeWindow.location,
    document: {
      currentScript: {dataset: {base: "", version: "v0.10.75", wasm: ""}},
      readyState: "loading",
      addEventListener: () => {},
    },
    Headers,
    Response,
    URL,
    TextEncoder,
    Buffer,
    setTimeout,
    clearTimeout,
    setInterval: () => 0,
    clearInterval: () => {},
    crypto: globalThis.crypto,
    console,
  };
  vm.runInNewContext(src, sandbox, {filename: "demo-mock.js"});
  capturedFetch = fakeWindow.fetch;

  const api = async (method, p, body) => {
    const res = await capturedFetch("http://demo.local" + p, {
      method,
      headers: {"X-Nerv-Token": "demo-manager", "Content-Type": "application/json"},
      ...(body !== undefined ? {body: JSON.stringify(body)} : {}),
    });
    return {status: res.status, data: await res.json()};
  };

  // 1. Cases, Inbox, active_releases, workspace_projects, release-options, proposal_override
  const connectorCI = await api("GET", "/api/releases/ci?zone=secure");
  assert.ok(Array.isArray(connectorCI.data.connector_ci));
  const casesRes = await api("GET", "/api/cases?zone=secure");
  assert.equal(casesRes.status, 200);
  assert.ok(casesRes.data.active_releases.some(r => r.release_id === "REL-2026.12.01" && r.release_branch === "release/v1.8.0"));
  assert.ok(casesRes.data.workspace_projects.some(p => p.project_id === "orders-core"));
  const c18 = casesRes.data.cases.find(c => c.case_id === "CASE-18");
  assert.equal(c18.target_release_id, "REL-2026.12.01");
  assert.equal(c18.auto_merge_on_verify, true);
  assert.equal(c18.project_id, "orders-core");

  const badRelOpt = await api("POST", "/api/cases/CASE-11/release-options", {target_release_id: "", auto_merge_on_verify: true});
  assert.equal(badRelOpt.status, 400);
  const okRelOpt = await api("POST", "/api/cases/CASE-11/release-options", {target_release_id: "REL-2026.12.01", auto_merge_on_verify: true});
  assert.equal(okRelOpt.status, 200);
  assert.equal(okRelOpt.data.auto_merge_on_verify, true);

  const inboxRes = await api("GET", "/api/inbox?zone=secure");
  assert.equal(inboxRes.status, 200);
  assert.ok(inboxRes.data.active_releases.length >= 1);
  assert.ok(inboxRes.data.workspace_projects.length >= 1);

  // Propose case from ISS-58 and resolve with proposal_override
  const propRes = await api("POST", "/api/issues/propose", {issue_ids: ["ISS-58"]});
  assert.equal(propRes.status, 201);
  const inboxAfterProp = await api("GET", "/api/inbox?zone=secure");
  const resolveRes = await api("POST", "/api/decisions/resolve", {
    case_id: propRes.data.case_id,
    decision_id: propRes.data.decision_id,
    option: "admit_case",
    snapshot_token: inboxAfterProp.data.snapshot_token,
    proposal_override: {
      target_release_id: "REL-2026.12.01",
      auto_merge_on_verify: true,
      project_id: "billing-core",
    },
  });
  assert.equal(resolveRes.status, 200);
  const casesAfterProp = await api("GET", "/api/cases?zone=secure");
  const admitted = casesAfterProp.data.cases.find(c => c.case_id === propRes.data.case_id);
  assert.equal(admitted.target_release_id, "REL-2026.12.01");
  assert.equal(admitted.auto_merge_on_verify, true);
  assert.equal(admitted.project_id, "billing-core");
  assert.equal(admitted.target_branch, "release/v1.8.0");

  // 2. Companion autonomous routines CRUD + run & /settings scheduler_status
  const agentsRes = await api("GET", "/api/agents?zone=secure");
  assert.equal(agentsRes.status, 200);
  assert.ok(agentsRes.data.scheduler.routines.length >= 3);
  assert.ok(agentsRes.data.seats.length >= 4);

  const filteredRts = await api("GET", "/api/scheduler/routines?zone=secure&seat_id=orders-api");
  assert.equal(filteredRts.status, 200);
  assert.ok(filteredRts.data.routines.every(r => r.seat_id === "orders-api"));

  const createdRt = await api("POST", "/api/scheduler/routines", {
    seat_id: "orders-api",
    title: "데모 자동 점검 루틴",
    schedule: "24h",
    prompt: "매일 핵심 지표를 점검하세요.",
    notify_on_change: true,
  });
  assert.equal(createdRt.status, 201);
  const rtId = createdRt.data.routine.id;
  const toggledRt = await api("PUT", `/api/scheduler/routines/${rtId}`, {enabled: false});
  assert.equal(toggledRt.status, 200);
  assert.equal(toggledRt.data.routine.enabled, false);
  const runRt = await api("POST", `/api/scheduler/routines/${rtId}/run`, {});
  assert.equal(runRt.status, 200);
  assert.equal(runRt.data.routine.runs_total, 1);
  const delRt = await api("DELETE", `/api/scheduler/routines/${rtId}`);
  assert.equal(delRt.status, 200);
  assert.equal(delRt.data.deleted, true);

  const settingsRes = await api("GET", "/api/settings?zone=secure");
  assert.equal(settingsRes.status, 200);
  assert.equal(settingsRes.data.can_manage_workspace_scheduler, true);
  assert.ok(Array.isArray(settingsRes.data.scheduler_status.jobs));

  // 3. Pre-seeded archived cases & releases with distinct archived_at
  assert.equal(casesRes.data.cases.some(c => c.archived), false);
  const history = await api("GET", "/api/cases?zone=secure&include_archived=1");
  const archivedCases = history.data.cases.filter(c => c.archived && c.archived_at);
  assert.ok(archivedCases.length >= 2);
  const archived = await api("GET", "/api/cases/" + encodeURIComponent(archivedCases[0].case_id) + "?zone=secure");
  assert.deepEqual(archived.data.cases.map(c => c.case_id), [archivedCases[0].case_id]);
  const relsRes = await api("GET", "/api/releases?zone=secure");
  const archivedRels = relsRes.data.releases.filter(r => r.archived && r.archived_at);
  assert.ok(archivedRels.length >= 2);

  // 4. Workspace config, PUT /api/workspaces, and cluster join workspace_meta
  const wsCfg = await api("GET", "/api/workspace/config");
  assert.equal(wsCfg.status, 200);
  assert.ok(wsCfg.data.workspaces.some(w => w.workspace_id === "orders-service"));
  assert.ok(wsCfg.data.workspace_peer_counts["orders-service"] >= 1);
  assert.ok(wsCfg.data.workspace_meta_revisions["orders-service"] >= 1);

  const wsSave = await api("PUT", "/api/workspaces", {
    workspace_id: "orders-service",
    name: "주문 서비스 워크스페이스 (갱신)",
    description: "갱신된 설명",
    repositories: ["orders-service"],
    seats: ["orders-api"],
    connectors: ["github-orders"],
  });
  assert.equal(wsSave.status, 200);
  assert.ok(wsSave.data.revision > wsCfg.data.workspace_meta_revisions["orders-service"]);

  const pairAccept = await api("POST", "/api/peers/pair/accept", {project: "orders-service", node_id: "node-busan"});
  assert.equal(pairAccept.status, 200);
  assert.equal(pairAccept.data.workspace_meta.workspace_id, "orders-service");
  assert.ok(Array.isArray(pairAccept.data.workspace_meta.repo_hints));
  assert.ok(Array.isArray(pairAccept.data.workspace_meta.stages));

  const peersRes = await api("GET", "/api/peers");
  assert.equal(peersRes.status, 200);

  // 5. Companion required_capabilities seed & edit
  const seatsRes = await api("GET", "/api/seats?zone=secure");
  assert.equal(seatsRes.status, 200);
  assert.ok(Array.isArray(seatsRes.data.routines));
  const ordersSeat = seatsRes.data.seats.find(s => s.seat_id === "orders-api");
  assert.deepEqual(ordersSeat.required_capabilities, ["vision_input"]);
  const swRes = await api("POST", "/api/seats/orders-api/switch", {new_required_capabilities: ["vision_input", "external_publish"]});
  assert.equal(swRes.status, 200);
  const seatsAfterSw = await api("GET", "/api/seats?zone=secure");
  assert.deepEqual(seatsAfterSw.data.seats.find(s => s.seat_id === "orders-api").required_capabilities, ["vision_input", "external_publish"]);
});

test("CASE-305: demo-smoke.cjs capability labels stay synced with seats-ui ko i18n", () => {
  const smokeSrc = fs.readFileSync(path.join(demoDir, "demo-smoke.cjs"), "utf8");
  const seatsKo = JSON.parse(
    fs.readFileSync(path.join(repoRoot, "clients/web/ui/seats-ui/src/main/i18n/language.ko.json"), "utf8"),
  );
  const visionLabel = seatsKo["seats.cap.vision_input"];
  assert.ok(visionLabel, "expected seats.cap.vision_input in seats-ui language.ko.json");
  assert.ok(
    smokeSrc.includes(`hasText: '${visionLabel}'`),
    `demo-smoke.cjs must assert current vision_input label (${visionLabel})`,
  );
  assert.equal(
    smokeSrc.includes("이미지 입력 필수"),
    false,
    "demo-smoke.cjs must not reference removed '이미지 입력 필수' label",
  );
  execFileSync(process.execPath, ["--check", path.join(demoDir, "demo-smoke.cjs")]);
});

test("CASE-310: demo-smoke.cjs asserts #workspace-form badges under #settings-tab-resources matching Settings.java tab mapping", () => {
  const smokeSrc = fs.readFileSync(path.join(demoDir, "demo-smoke.cjs"), "utf8");
  const settingsJava = fs.readFileSync(
    path.join(repoRoot, "clients/web/ui/settings-ui/src/main/java/dev/sayaya/nerv/settings/Settings.java"),
    "utf8",
  );
  assert.match(
    settingsJava,
    /"settings-workspaces":\s*\["resources"\]/,
    "Settings.java must map settings-workspaces panel to resources tab",
  );
  const accessIdx = smokeSrc.indexOf("locator('#settings-tab-access').click()");
  const resourcesIdx = smokeSrc.indexOf("locator('#settings-tab-resources').click()");
  const badgeIdx = smokeSrc.indexOf("locator('#workspace-form .sync-scope-badge.is-shared')");
  assert.ok(accessIdx > 0 && resourcesIdx > accessIdx, "demo-smoke.cjs must click #settings-tab-access before #settings-tab-resources");
  assert.ok(
    badgeIdx > resourcesIdx,
    "demo-smoke.cjs must wait for #workspace-form .sync-scope-badge.is-shared after switching to #settings-tab-resources",
  );
  execFileSync(process.execPath, ["--check", path.join(demoDir, "demo-smoke.cjs")]);
});
