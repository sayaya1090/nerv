// CASE-NERV-1315: Custom plugin installation, permission approval, version management,
// isolated external iframe lifecycle (#1313), and error/KO-EN/mobile browser regressions.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { spawn } = require("node:child_process");

const uiRoot = path.join(__dirname, "..");
const webappDir = path.join(uiRoot, "shell-ui/src/main/webapp");
const pkgMgmtSrc = fs.readFileSync(path.join(webappDir, "js/20d-package-management.js"), "utf8");
const wsPkgSrc = fs.readFileSync(path.join(webappDir, "js/01d-workspace-packages.js"), "utf8");
const extRegSrc = fs.readFileSync(path.join(webappDir, "js/01b-ui-extension-registry.js"), "utf8");
const cssSrc = fs.readFileSync(path.join(webappDir, "console.css"), "utf8");
const settingsCssSrc = fs.readFileSync(path.join(webappDir, "packages/settings/bundle.css"), "utf8");
const koLabels = JSON.parse(fs.readFileSync(path.join(uiRoot, "settings-ui/src/main/i18n/language.ko.json"), "utf8"));
const enLabels = JSON.parse(fs.readFileSync(path.join(uiRoot, "settings-ui/src/main/i18n/language.en.json"), "utf8"));

const CHROME_CANDIDATES = [
  process.env.NERV_CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  "/usr/bin/chromium",
  "/usr/bin/chromium-browser",
  "/usr/bin/google-chrome",
].filter(Boolean);

function findChromeBinary() {
  return CHROME_CANDIDATES.find((p) => fs.existsSync(p)) || "";
}

test("CASE-NERV-1315: KO/EN packageAdmin i18n keys are symmetric and non-empty", () => {
  const koKeys = Object.keys(koLabels).filter((k) => k.startsWith("packageAdmin.")).sort();
  const enKeys = Object.keys(enLabels).filter((k) => k.startsWith("packageAdmin.")).sort();
  assert.deepEqual(koKeys, enKeys, "packageAdmin.* keys must match between KO and EN");
  for (const k of koKeys) {
    assert.ok(String(koLabels[k] || "").trim().length > 0, `Empty KO label: ${k}`);
    assert.ok(String(enLabels[k] || "").trim().length > 0, `Empty EN label: ${k}`);
  }
  for (const required of [
    "packageAdmin.rollback",
    "packageAdmin.kind.builtin",
    "packageAdmin.kind.external",
    "packageAdmin.source",
    "packageAdmin.signature.verified",
    "packageAdmin.signature.invalid",
    "packageAdmin.runtime.running",
    "packageAdmin.runtime.blocked",
    "packageAdmin.permissionDiff",
    "packageAdmin.reapprovalCheck",
    "packageAdmin.reason.signature_invalid",
    "packageAdmin.reason.rollback_failed",
  ]) {
    assert.ok(koKeys.includes(required), `Missing required key ${required}`);
  }
});

test("CASE-NERV-1315: isolated external plugin contract enforces sandbox=allow-scripts without allow-same-origin", () => {
  assert.match(wsPkgSrc, /setAttribute\("sandbox",\s*"allow-scripts"\)/);
  assert.doesNotMatch(wsPkgSrc, /allow-same-origin/);
  assert.match(wsPkgSrc, /new MessageChannel\(\)/);
  assert.match(wsPkgSrc, /isSafePackageAsset\(prefix,\s*framePath\)/);
  assert.match(wsPkgSrc, /teardownFrame/);
});

// Minimal CDP browser helper using Node's built-in WebSocket (works without Playwright)
async function launchCdpBrowser(chromePath) {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "nerv-1315-chrome-"));
  const proc = spawn(chromePath, [
    ...(process.platform === "darwin" ? ["--use-mock-keychain", "--password-store=basic"] : []),
    "--headless=new", "--no-sandbox", "--disable-gpu", "--disable-crash-reporter",
    "--no-first-run", "--no-default-browser-check", "--remote-debugging-port=0",
    "--remote-allow-origins=*", `--user-data-dir=${userDataDir}`, "about:blank",
  ], { stdio: ["ignore", "pipe", "pipe"] });

  const wsUrl = await new Promise((resolve, reject) => {
    let buf = "";
    const timer = setTimeout(() => reject(new Error("Chrome CDP timeout: " + buf)), 15000);
    proc.stderr.on("data", (d) => {
      buf += d.toString();
      const m = buf.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) { clearTimeout(timer); resolve(m[1]); }
    });
    proc.on("exit", (code) => { clearTimeout(timer); reject(new Error("Chrome exited " + code)); });
  });

  const httpPort = new URL(wsUrl).port;
  const targets = await (await fetch(`http://127.0.0.1:${httpPort}/json/list`)).json();
  const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
  await new Promise((r) => ws.addEventListener("open", r));

  let seq = 0;
  const pending = new Map();
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message));
      else resolve(msg.result);
    }
  });
  function cdp(method, params = {}) {
    const id = ++seq;
    ws.send(JSON.stringify({ id, method, params }));
    return new Promise((resolve, reject) => {
      const t = setTimeout(() => { pending.delete(id); reject(new Error("CDP timeout: " + method)); }, 10000);
      pending.set(id, { resolve: (v) => { clearTimeout(t); resolve(v); }, reject: (e) => { clearTimeout(t); reject(e); } });
    });
  }
  async function evaluate(expr) {
    const res = await cdp("Runtime.evaluate", { expression: expr, returnByValue: true, awaitPromise: true });
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.text + " " + (res.exceptionDetails.exception?.description || ""));
    }
    return res.result.value;
  }
  await cdp("Page.enable");
  await cdp("Runtime.enable");
  return {
    cdp,
    evaluate,
    close() {
      try { ws.close(); } catch (_) {}
      try { proc.kill("SIGKILL"); } catch (_) {}
      try { fs.rmSync(userDataDir, { recursive: true, force: true }); } catch (_) {}
    },
  };
}

test("CASE-NERV-1315 (Browser): KO/EN desktop+mobile custom plugin flows, error paths, and isolated iframe cleanup", async (t) => {
  const chromePath = findChromeBinary();
  if (!chromePath) {
    t.skip("No local Chrome/Chromium binary found");
    return;
  }

  // Mock HTTP server hosting the test harness + /api/package-management + /api/capabilities + /api/packages/*
  let scenario = {
    lang: "ko",
    zone: "secure",
    workspaceID: "team",
    revision: "rev-1",
    getStatus: 200,
    postStatus: 200,
    postErrorBody: null,
    postRequests: [],
    extActive: true,
    extInstalledVer: "1.1.0",
    extRuntime: "running",
    previewMode: "ok", // ok | blocked_sig | reapprove
  };

  function buildPackages() {
    return [
      {
        id: "releases",
        kind: "builtin",
        version: "2.0.0",
        installed_version: "2.0.0",
        scopes: { installation: "node", execution: "workspace", settings: "workspace", data: "workspace" },
        manager: "workspace",
        installed: true,
        active: true,
        runtime_status: "running",
        reason: "",
        actions: ["disable"],
      },
      {
        id: "ext-audit",
        kind: "external",
        version: "1.2.0",
        installed_version: scenario.extInstalledVer,
        rollback_version: "1.0.0",
        scopes: { installation: "workspace", execution: "workspace", settings: "workspace", data: "workspace" },
        manager: "workspace",
        installed: Boolean(scenario.extInstalledVer),
        active: scenario.extActive,
        runtime_status: scenario.extRuntime,
        reason: scenario.extActive ? "" : "approval_required",
        source: "trusted-registry",
        signature_status: "verified",
        granted_permissions: ["workspace.read"],
        requested_permissions: ["workspace.read", "case.read"],
        actions: scenario.extInstalledVer ? ["update", "rollback", "remove"] : ["install"],
      },
      {
        id: "ext-unsigned",
        kind: "external",
        version: "0.9.0",
        installed_version: "",
        scopes: { installation: "workspace", execution: "workspace", settings: "workspace", data: "workspace" },
        manager: "workspace",
        installed: false,
        active: false,
        runtime_status: "blocked",
        reason: "signature_invalid",
        source: "unverified-feed",
        signature_status: "invalid",
        granted_permissions: [],
        requested_permissions: ["workspace.write"],
        actions: [],
      },
    ];
  }

  const server = http.createServer((req, res) => {
    const u = new URL(req.url, "http://127.0.0.1");
    if (u.pathname === "/console.css") {
      res.writeHead(200, { "Content-Type": "text/css; charset=utf-8" });
      res.end(cssSrc + "\n" + settingsCssSrc);
      return;
    }
    if (u.pathname === "/api/packages/ext-audit/frame.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      res.end(`<!doctype html><html><body><div id="ext-out">booting</div><script>
        window.addEventListener("message", (ev) => {
          if (ev.data && ev.data.type === "nerv:init" && ev.ports && ev.ports[0]) {
            const port = ev.ports[0];
            port.onmessage = (r) => { document.getElementById("ext-out").textContent = JSON.stringify(r.data); };
            port.postMessage({ id: "req-1", type: "nerv:request", path: "/api/packages/ext-audit/read", method: "GET" });
          }
        });
      </script></body></html>`);
      return;
    }
    if (u.pathname === "/api/packages/ext-audit/read") {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ ok: true, items: ["audit-1"] }));
      return;
    }
    if (u.pathname === "/api/capabilities") {
      const features = scenario.extActive ? [{
        id: "ext-audit",
        kind: "external",
        title: "External Audit",
        effective_state: "enabled",
        ui_extension_ids: ["ext-audit-ui"],
        package: {
          kind: "external",
          isolation: "iframe",
          frame_path: "/api/packages/ext-audit/frame.html",
          api_path: "/api/packages/ext-audit/read",
          route: "/plugins/ext-audit",
        },
      }] : [];
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({
        contract_version: 1,
        zone: scenario.zone,
        workspace_id: scenario.workspaceID,
        revision: scenario.revision,
        features,
      }));
      return;
    }
    if (u.pathname === "/api/package-management") {
      if (req.method === "GET") {
        if (scenario.getStatus !== 200) {
          res.writeHead(scenario.getStatus, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ error: "status_" + scenario.getStatus }));
          return;
        }
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({
          contract_version: 1,
          zone: scenario.zone,
          workspace_id: u.searchParams.get("workspace_id") || "",
          revision: scenario.revision,
          packages: buildPackages(),
          impact: [],
          valid: true,
        }));
        return;
      }
      let raw = "";
      req.on("data", (c) => (raw += c));
      req.on("end", () => {
        const cmd = JSON.parse(raw || "{}");
        scenario.postRequests.push(cmd);
        if (scenario.postStatus !== 200) {
          res.writeHead(scenario.postStatus, { "Content-Type": "application/json" });
          res.end(JSON.stringify(scenario.postErrorBody || { error: "failed" }));
          return;
        }
        if (cmd.preview) {
          const isBlockedSig = scenario.previewMode === "blocked_sig";
          const isReapprove = scenario.previewMode === "reapprove" || cmd.action === "update";
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify({
            contract_version: 1,
            zone: scenario.zone,
            workspace_id: u.searchParams.get("workspace_id") || "",
            revision: scenario.revision,
            valid: !isBlockedSig,
            blocked: isBlockedSig,
            reason_code: isBlockedSig ? "signature_invalid" : "",
            confirmation: isBlockedSig ? "" : "confirm-tok-1",
            target_version: cmd.action === "rollback" ? "1.0.0" : "1.2.0",
            source: "trusted-registry",
            signature_status: isBlockedSig ? "invalid" : "verified",
            requested_permissions: ["workspace.read", "case.read"],
            permission_diff: cmd.action === "update"
              ? { added: ["case.read"], removed: [] }
              : cmd.action === "rollback"
                ? { added: [], removed: ["case.read"] }
                : { added: [], removed: [] },
            requires_reapproval: isReapprove && !isBlockedSig,
            impact: [{ workspace_id: "team", workspace_name: "Team", features: [cmd.id] }],
            packages: buildPackages(),
          }));
          return;
        }
        // Apply confirmed mutation
        if (cmd.action === "update") {
          scenario.extInstalledVer = "1.2.0";
          scenario.revision = "rev-2";
        } else if (cmd.action === "rollback") {
          scenario.extInstalledVer = "1.0.0";
          scenario.revision = "rev-3";
        }
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({
          contract_version: 1,
          zone: scenario.zone,
          workspace_id: u.searchParams.get("workspace_id") || "",
          revision: scenario.revision,
          packages: buildPackages(),
          impact: [],
          valid: true,
        }));
      });
      return;
    }
    if (u.pathname === "/harness") {
      const lang = u.searchParams.get("lang") || "ko";
      const dict = lang === "en" ? enLabels : koLabels;
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      res.end(`<!doctype html><html lang="${lang}" color-theme="dark"><head>
        <meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
        <link rel="stylesheet" href="/console.css">
      </head><body style="padding:12px;">
        <main id="pkg-root"></main>
        <section id="plugin-stage"></section>
        <script>
          var BASE = "";
          var zone = "secure";
          var workspaceID = "team";
          var nodeAdmin = false;
          var token = "";
          var lang = ${JSON.stringify(lang)};
          var DICT = ${JSON.stringify(dict)};
          function t(k, fb) { return DICT[k] || fb || k; }
          var currentPath = "/settings";
          function appPath() { return currentPath; }
          var renderCalls = 0;
          function render() { renderCalls++; }
          async function request(p, opts = {}) {
            const res = await fetch(p, opts);
            if (!res.ok) {
              const body = await res.json().catch(() => ({}));
              const err = new Error(body.error || String(res.status));
              err.status = res.status;
              err.reason_code = body.reason_code || "";
              throw err;
            }
            return res.json();
          }
          ${extRegSrc}
          ${wsPkgSrc}
          ${pkgMgmtSrc}
          window.__harness = {
            mount: () => NervPackageManagement.mount(document.getElementById("pkg-root"), workspaceID),
            syncPackages: () => workspacePackages.sync(),
            clearPackages: () => workspacePackages.clear(),
            setZone: (z) => { zone = z; },
            setPath: (p) => { currentPath = p; },
            getRenderCalls: () => renderCalls,
            registry: NervExtensionRegistry
          };
        </script>
      </body></html>`);
      return;
    }
    res.writeHead(404);
    res.end();
  });

  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  const baseUrl = `http://127.0.0.1:${server.address().port}`;
  const browser = await launchCdpBrowser(chromePath);

  try {
    // 1. Mobile (390x844) + Korean: builtin/external distinction, signature, permissions, re-approval, update, errors
    await browser.cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
    await browser.cdp("Page.navigate", { url: `${baseUrl}/harness?lang=ko` });
    await new Promise((r) => setTimeout(r, 400));

    const koInitial = await browser.evaluate(`(async () => {
      await window.__harness.mount();
      const root = document.getElementById("pkg-root");
      const extCard = root.querySelector('[data-package-id="ext-audit"]');
      const unsignedCard = root.querySelector('[data-package-id="ext-unsigned"]');
      const builtinCard = root.querySelector('[data-package-id="releases"]');
      return {
        overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        extKind: extCard?.dataset.packageKind,
        builtinKind: builtinCard?.dataset.packageKind,
        unsignedRuntime: unsignedCard?.dataset.runtimeStatus,
        unsignedSig: unsignedCard?.dataset.signatureStatus,
        unsignedActions: unsignedCard?.querySelectorAll("md-outlined-button").length,
        extText: extCard?.textContent || "",
        unsignedText: unsignedCard?.textContent || "",
        extActions: Array.from(extCard?.querySelectorAll("md-outlined-button") || []).map(b => b.dataset.packageAction)
      };
    })()`);

    assert.equal(koInitial.overflow, 0, "Mobile 390px must have zero horizontal overflow");
    assert.equal(koInitial.extKind, "external");
    assert.equal(koInitial.builtinKind, "builtin");
    assert.equal(koInitial.unsignedRuntime, "blocked");
    assert.equal(koInitial.unsignedSig, "invalid");
    assert.equal(koInitial.unsignedActions, 0, "Server-disallowed package must show zero action buttons");
    assert.ok(koInitial.extText.includes("trusted-registry"), "Source must be shown");
    assert.ok(koInitial.extText.includes("서명 검증됨"), "Verified signature badge must be shown in KO");
    assert.ok(koInitial.extText.includes("1.0.0"), "Rollback version must be shown");
    assert.ok(koInitial.unsignedText.includes("서명 검증에 실패"), "Block reason must be shown");
    assert.deepEqual(koInitial.extActions, ["update", "rollback", "remove"]);

    // 2. Update preview -> permission diff + re-approval checkbox blocks confirm until checked
    const previewState = await browser.evaluate(`(async () => {
      const btn = document.querySelector('[data-package-id="ext-audit"] md-outlined-button[data-package-action="update"]');
      btn.click();
      await new Promise(r => setTimeout(r, 250));
      const confirmBtn = document.querySelector('md-outlined-button[data-package-action="confirm"]');
      const chk = document.querySelector('input[data-reapproval-checkbox="true"]');
      const beforeDisabled = Boolean(confirmBtn?.disabled);
      const previewText = document.querySelector('.pkg-admin-preview')?.textContent || "";
      chk.checked = true;
      chk.dispatchEvent(new Event("change", { bubbles: true }));
      const afterDisabled = Boolean(confirmBtn?.disabled);
      confirmBtn.click();
      await new Promise(r => setTimeout(r, 250));
      const updatedText = document.querySelector('[data-package-id="ext-audit"]')?.textContent || "";
      return { beforeDisabled, afterDisabled, previewText, updatedText };
    })()`);

    assert.equal(previewState.beforeDisabled, true, "Confirm must be disabled until re-approval checkbox is checked");
    assert.equal(previewState.afterDisabled, false, "Confirm must enable after re-approval checkbox is checked");
    assert.ok(previewState.previewText.includes("+ case.read"), "Added permission diff must be shown");
    assert.ok(previewState.previewText.includes("Team (team) · ext-audit"), "Impact scope must be shown");
    assert.ok(previewState.updatedText.includes("1.2.0"), "Updated version must be reflected after confirm");
    // Verify POST payload contains ONLY allowed legacy-compatible fields
    for (const reqBody of scenario.postRequests) {
      const keys = Object.keys(reqBody).sort();
      for (const k of keys) {
        assert.ok(["action", "confirmation", "expected_revision", "id", "preview"].includes(k), `Unexpected POST field: ${k}`);
      }
    }

    // 3. Error scenarios: 422 signature error, 409 conflict (no auto-retry), 500 rollback_failed (reloads actual state), 403 denied, 404 legacy server
    scenario.postStatus = 422;
    scenario.postErrorBody = { error: "signature_invalid", reason_code: "signature_invalid" };
    const sigErr = await browser.evaluate(`(async () => {
      document.querySelector('[data-package-id="ext-audit"] md-outlined-button[data-package-action="rollback"]').click();
      await new Promise(r => setTimeout(r, 250));
      return document.querySelector('.pkg-admin-notice')?.dataset.noticeCode || "";
    })()`);
    assert.equal(sigErr, "signature_invalid");

    scenario.postStatus = 409;
    const beforeConflictPosts = scenario.postRequests.length;
    const conflictCode = await browser.evaluate(`(async () => {
      document.querySelector('[data-package-id="ext-audit"] md-outlined-button[data-package-action="remove"]').click();
      await new Promise(r => setTimeout(r, 250));
      return {
        notice: document.querySelector('.pkg-admin-notice')?.dataset.noticeCode || "",
        hasPreview: Boolean(document.querySelector('.pkg-admin-preview'))
      };
    })()`);
    assert.equal(conflictCode.notice, "conflict");
    assert.equal(conflictCode.hasPreview, false, "409 conflict must close preview and reload list");
    assert.equal(scenario.postRequests.length, beforeConflictPosts + 1, "409 conflict must NOT auto-retry POST");

    scenario.postStatus = 500;
    scenario.postErrorBody = { error: "rollback_failed", reason_code: "rollback_failed" };
    const rollbackErr = await browser.evaluate(`(async () => {
      document.querySelector('[data-package-id="ext-audit"] md-outlined-button[data-package-action="rollback"]').click();
      await new Promise(r => setTimeout(r, 250));
      return {
        notice: document.querySelector('.pkg-admin-notice')?.dataset.noticeCode || "",
        hasCard: Boolean(document.querySelector('[data-package-id="ext-audit"]'))
      };
    })()`);
    assert.equal(rollbackErr.notice, "rollback_failed");
    assert.equal(rollbackErr.hasCard, true, "Rollback failure must reload actual installed version and runtime state");

    scenario.postStatus = 200;
    scenario.getStatus = 403;
    const deniedText = await browser.evaluate(`(async () => {
      await window.__harness.mount();
      return document.getElementById("pkg-root").textContent || "";
    })()`);
    assert.ok(deniedText.includes(koLabels["packageAdmin.denied"]));

    scenario.getStatus = 404;
    const legacyText = await browser.evaluate(`(async () => {
      await window.__harness.mount();
      return document.getElementById("pkg-root").innerText.trim();
    })()`);
    assert.equal(legacyText, "", "Legacy 404 server must hide package management section cleanly");

    // 4. Desktop (1440x900) + English + Isolated iframe lifecycle (#1313) & zone-switch cleanup / direct URL blocking
    scenario.getStatus = 200;
    scenario.extActive = true;
    await browser.cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 2, mobile: false });
    await browser.cdp("Page.navigate", { url: `${baseUrl}/harness?lang=en` });
    await new Promise((r) => setTimeout(r, 400));

    const enAndIframe = await browser.evaluate(`(async () => {
      await window.__harness.mount();
      await window.__harness.syncPackages();
      const rootText = document.getElementById("pkg-root").textContent || "";
      const reg = window.__harness.registry;
      const plugin = reg.getPlugin("ext-audit-ui");
      const stage = document.getElementById("plugin-stage");
      plugin.route.render(stage);
      await new Promise(r => setTimeout(r, 350));
      const frame = stage.querySelector("iframe.pkg-isolated-frame");
      const sandboxAttr = frame?.getAttribute("sandbox") || "";
      const referrerAttr = frame?.getAttribute("referrerpolicy") || "";

      // Simulate zone switch to open -> clearPackages -> iframe removed & direct URL blocked
      window.__harness.setZone("open");
      window.__harness.setPath("/plugins/ext-audit");
      await window.__harness.syncPackages();
      const frameAfterZoneSwitch = stage.querySelector("iframe.pkg-isolated-frame");
      const blockedMatch = reg.findDisabledRoute("/plugins/ext-audit", "");
      const activeMatch = reg.matchRoute("/plugins/ext-audit", []);
      return {
        hasEnTitle: rootText.includes("Package management"),
        hasEnExternal: rootText.includes("External plugins"),
        hasEnSig: rootText.includes("Verified signature"),
        sandboxAttr,
        referrerAttr,
        frameRemoved: frameAfterZoneSwitch === null,
        blockedState: blockedMatch?.state || "",
        activeMatchIsNull: activeMatch === null
      };
    })()`);

    assert.equal(enAndIframe.hasEnTitle, true);
    assert.equal(enAndIframe.hasEnExternal, true);
    assert.equal(enAndIframe.hasEnSig, true);
    assert.equal(enAndIframe.sandboxAttr, "allow-scripts", "External plugin iframe must enforce sandbox=allow-scripts only");
    assert.equal(enAndIframe.referrerAttr, "no-referrer");
    assert.equal(enAndIframe.frameRemoved, true, "Zone switch must tear down isolated iframe");
    assert.equal(enAndIframe.blockedState, "unregistered", "Direct URL access must be blocked after revoke/zone switch");
    assert.equal(enAndIframe.activeMatchIsNull, true, "Unregistered plugin route must not match active routes");
  } finally {
    browser.close();
    server.close();
  }
});
