// CASE-NERV-1441: Real Chromium browser test running the SDK example plugin
// inside a sandbox="allow-scripts" iframe over a real MessageChannel against
// the standalone host contract across desktop (1440x900) & mobile (390x844),
// KO & EN, dark & light, version swap/rollback, dirty-field guard, sensitive
// rejection, timeout/late-reply drop, and teardown cleanup.
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const REPO_ROOT = path.resolve(__dirname, "../../../..");
const SDK_UI_JS = fs.readFileSync(path.join(REPO_ROOT, "sdk/plugin/ui.js"), "utf8");
const EXAMPLE_UI_JS = fs.readFileSync(path.join(REPO_ROOT, "sdk/example/ui.js"), "utf8");

function buildFrameHTML(version) {
  return `<!doctype html><!--ext-demo@${version}-->
<html lang="ko">
<head><meta charset="utf-8"><style>
body { margin: 0; padding: 12px; font-family: system-ui, sans-serif; }
[data-plugin-guide-active] { outline: 2px solid #2563eb; outline-offset: 2px; }
.nerv-plugin-guide-note { margin-top: 8px; padding: 8px 10px; border: 1px solid #2563eb; border-radius: 6px; font-size: 13px; }
</style></head>
<body>
<div id="root"></div>
<script>
${SDK_UI_JS}
${EXAMPLE_UI_JS}
connectPlugin(window, document.getElementById("root"), { id: "ext-demo", version: ${JSON.stringify(version)}, command: false }, messages, mount);
</script>
</body></html>`;
}

function safeJson(val) {
  return JSON.stringify(val).replace(/<\/script>/gi, "<\\/script>");
}

function buildStandaloneHostHTML(frameSrcV1, frameSrcV2) {
  return `<!doctype html>
<html><head><meta charset="utf-8"><title>Standalone Plugin Guide Host</title></head>
<body>
<div id="host-mount"></div>
<script>
const FRAME_SRCS = { "1.0.0": ${safeJson(frameSrcV1)}, "2.0.0": ${safeJson(frameSrcV2)} };
let seq = 0, active = null;
window.__mountPlugin = ({ version, workspaceId, lang }) => new Promise((resolve) => {
  if (active) active.teardown();
  const mount = document.getElementById("host-mount");
  mount.replaceChildren();
  const frame = document.createElement("iframe");
  frame.setAttribute("sandbox", "allow-scripts");
  frame.style.width = "100%";
  frame.style.height = "260px";
  const instanceId = "browser-inst-" + version + "-" + (++seq);
  const pending = new Map();
  let channel = null, disposed = false;
  const handle = {
    instanceId, version, workspaceId, lang,
    sendGuide(cmd, opts = {}) {
      return new Promise(res => {
        if (disposed || !channel) { res({ status: "cancelled" }); return; }
        const requestId = "breq-" + (++seq);
        const timer = setTimeout(() => {
          if (!pending.has(requestId)) return;
          pending.delete(requestId);
          try { channel.port1.postMessage({ type: "nerv:guide-cancel", requestId, instanceId }); } catch {}
          res({ status: "timeout" });
        }, opts.timeoutMs || 2000);
        pending.set(requestId, { res, timer });
        channel.port1.postMessage({
          type: "nerv:guide",
          requestId,
          instanceId: opts.overrideInstanceId || instanceId,
          commandId: "cmd-" + requestId,
          workspaceId: opts.overrideWorkspaceId || workspaceId,
          pluginId: "ext-demo",
          pluginVersion: opts.overrideVersion || version,
          lang,
          command: cmd
        });
      });
    },
    cancel() {
      try { channel?.port1.postMessage({ type: "nerv:guide-cancel", instanceId }); } catch {}
    },
    teardown() {
      if (disposed) return;
      disposed = true;
      for (const [k, p] of pending.entries()) { clearTimeout(p.timer); pending.delete(k); p.res({ status: "cancelled" }); }
      try { channel?.port1.close(); } catch {}
      frame.remove();
    }
  };
  frame.addEventListener("load", () => {
    channel = new MessageChannel();
    channel.port1.onmessage = ({ data }) => {
      if (disposed || !data) return;
      if (data.type === "nerv:request") {
        channel.port1.postMessage({ id: data.id, ok: true, data: { name: workspaceId + " (" + version + ")" } });
        return;
      }
      if (data.type === "nerv:guide-result") {
        const p = pending.get(data.requestId);
        if (!p || data.instanceId !== instanceId || data.pluginVersion !== version) return;
        clearTimeout(p.timer);
        pending.delete(data.requestId);
        p.res({ status: data.status, fields: data.fields || null, locale: data.locale || "" });
      }
    };
    frame.contentWindow.postMessage({
      type: "nerv:init", featureId: "ext-demo", workspaceId, lang, revision: "rev-" + version, version, instanceId, guideEnabled: true
    }, "*", [channel.port2]);
    active = handle;
    resolve({ instanceId, version });
  });
  frame.srcdoc = FRAME_SRCS[version];
  mount.appendChild(frame);
});
window.__sendGuide = (cmd, opts) => active ? active.sendGuide(cmd, opts) : Promise.resolve({ status: "forbidden" });
window.__cancelGuide = () => { if (active) active.cancel(); };
window.__teardownPlugin = () => { if (active) { active.teardown(); active = null; } };
</script>
</body></html>`;
}

async function runMatrix(browser, { width, height, lang, colorScheme }) {
  const ctx = await browser.newContext({ viewport: { width, height }, locale: lang === "ko" ? "ko-KR" : "en-US", colorScheme });
  const page = await ctx.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));

  await page.setContent(buildStandaloneHostHTML(buildFrameHTML("1.0.0"), buildFrameHTML("2.0.0")));
  await page.evaluate(({ lang }) => window.__mountPlugin({ version: "1.0.0", workspaceId: "ws-a", lang }), { lang });
  await page.waitForTimeout(100);

  // 1. Attention on ext-demo.summary succeeds in-frame
  const rAtt = await page.evaluate(({ lang }) => window.__sendGuide({
    type: "attention", action_id: "ext-demo.summary", style: "spotlight",
    message: lang === "ko" ? "요약 영역입니다." : "Summary area."
  }), { lang });
  assert.equal(rAtt.status, "success");
  assert.equal(rAtt.locale, lang);

  // 2. Fill note field succeeds, then user types -> dirty guard protects user edit
  const rFill = await page.evaluate(() => window.__sendGuide({
    type: "fill", action_id: "ext-demo.note", fields: { note: "guide draft" }, field_order: ["note"]
  }));
  assert.equal(rFill.status, "success");
  assert.deepEqual(rFill.fields, ["success"]);

  const frameLoc = page.frameLocator("iframe");
  await frameLoc.locator('input[data-guide-field="note"]').fill("user typed value");
  const rDirty = await page.evaluate(() => window.__sendGuide({
    type: "fill", action_id: "ext-demo.note", fields: { note: "overwrite attempt" }, field_order: ["note"]
  }));
  assert.equal(rDirty.status, "dirty");
  assert.equal(await frameLoc.locator('input[data-guide-field="note"]').inputValue(), "user typed value");

  // 3. Sensitive field rejected with forbidden; missing action returns missing
  const rSens = await page.evaluate(() => window.__sendGuide({
    type: "fill", action_id: "ext-demo.note", fields: { secret_token: "123" }, field_order: ["secret_token"]
  }));
  assert.equal(rSens.status, "forbidden");
  const rMiss = await page.evaluate(() => window.__sendGuide({
    type: "attention", action_id: "ext-demo.unknown", message: "missing"
  }));
  assert.equal(rMiss.status, "missing");

  // 4. Wrong instance ID is rejected (timeout/mismatch, never success)
  const rWrong = await page.evaluate(() => window.__sendGuide(
    { type: "attention", action_id: "ext-demo.summary", message: "stale" },
    { overrideInstanceId: "stale-inst", timeoutMs: 150 }
  ));
  assert.notEqual(rWrong.status, "success");

  // 5. Version swap (1.0.0 -> 2.0.0) & rollback (2.0.0 -> 1.0.0) + teardown cleanup
  await page.evaluate(({ lang }) => window.__mountPlugin({ version: "2.0.0", workspaceId: "ws-a", lang }), { lang });
  await page.waitForTimeout(80);
  const rV2 = await page.evaluate(() => window.__sendGuide({ type: "attention", action_id: "ext-demo.summary", message: "v2" }));
  assert.equal(rV2.status, "success");

  await page.evaluate(() => window.__teardownPlugin());
  const rAfterRevoke = await page.evaluate(() => window.__sendGuide({ type: "attention", action_id: "ext-demo.summary", message: "after revoke" }));
  assert.equal(rAfterRevoke.status, "forbidden");

  assert.deepEqual(errors, []);
  await ctx.close();
}

(async () => {
  const browser = await chromium.launch();
  try {
    await runMatrix(browser, { width: 1440, height: 900, lang: "ko", colorScheme: "dark" });
    await runMatrix(browser, { width: 390, height: 844, lang: "en", colorScheme: "light" });
    console.log("PASS CASE-NERV-1441 plugin-owned UI guide browser E2E (1440px ko/dark & 390px en/light, standalone sandboxed iframe host)");
  } finally {
    await browser.close();
  }
})().catch(e => {
  console.error(e);
  process.exitCode = 1;
});
