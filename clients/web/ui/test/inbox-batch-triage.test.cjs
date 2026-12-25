const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "..", "..", "..", "..");
const read = (rel) => fs.readFileSync(path.join(repoRoot, rel), "utf8");

function extractResolveBatchRuntime(actionsSrc) {
  const start = actionsSrc.indexOf("const BATCH_APPROVE_BLOCKED_KINDS = new Set([");
  const end = actionsSrc.indexOf("async function resolveCaseProposal(");
  assert.ok(start >= 0 && end > start, "could not locate resolveBatch block in 08-confirm-and-actions.js");
  return actionsSrc.slice(start, end);
}

function createResolveBatchHarness({ requestImpl }) {
  const actionsSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/08-confirm-and-actions.js");
  const snippet = extractResolveBatchRuntime(actionsSrc);
  const toasts = [];
  let refreshCount = 0;
  const ctx = {
    submitting: false,
    pending: false,
    manager: true,
    workspaceRole: "admin",
    zone: "secure",
    epoch: 1,
    encodeURIComponent,
    request: requestImpl,
    refresh: async () => { refreshCount++; },
    showToast: (msg, opts) => { toasts.push({ msg, opts }); },
    t: (_key, fallback, vars) => {
      let out = fallback;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) {
          out = out.replace(new RegExp("\\{" + k + "\\}", "g"), String(v));
        }
      }
      return out;
    },
    resolveBatch: null,
    isBatchApproveAllowedItem: null
  };
  vm.runInNewContext(
    `${snippet}\nthis.resolveBatch = resolveBatch;\nthis.isBatchApproveAllowedItem = isBatchApproveAllowedItem;`,
    ctx
  );
  return {
    resolveBatch: ctx.resolveBatch,
    isBatchApproveAllowedItem: ctx.isBatchApproveAllowedItem,
    getToasts: () => toasts,
    getRefreshCount: () => refreshCount,
    isSubmitting: () => ctx.submitting
  };
}

test("resolveBatch chains returned snapshot_token across 2+ consecutive resolves without 409", async () => {
  let serverToken = "snap-1";
  const sentTokens = [];
  const harness = createResolveBatchHarness({
    requestImpl: async (url, opts) => {
      assert.equal(url, "/api/decisions/resolve");
      const body = JSON.parse(opts.body);
      sentTokens.push(body.snapshot_token);
      if (body.snapshot_token !== serverToken) {
        throw new Error("409 inbox queue shifted since snapshot");
      }
      serverToken = serverToken === "snap-1" ? "snap-2" : "snap-3";
      return { decision_id: body.decision_id, snapshot_token: serverToken };
    }
  });

  const payload = JSON.stringify([
    { case_id: "CASE-1", decision_id: "dec_1", kind: "case_propose", risk_tier: "low", option: "admit_case", snapshot_token: "snap-1" },
    { case_id: "CASE-2", decision_id: "dec_2", kind: "case_propose", risk_tier: "low", option: "admit_case", snapshot_token: "snap-1" }
  ]);
  await harness.resolveBatch(payload, "approve");

  assert.deepEqual(sentTokens, ["snap-1", "snap-2"]);
  assert.equal(harness.getRefreshCount(), 1);
  assert.equal(harness.isSubmitting(), false);
  const toasts = harness.getToasts();
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].opts.level, "success");
  assert.match(toasts[0].msg, /2건/);
});

test("resolveBatch refreshes /api/inbox once and retries on concurrent 409 snapshot shift", async () => {
  let serverToken = "snap-concurrent-2";
  const calls = [];
  const harness = createResolveBatchHarness({
    requestImpl: async (url, opts) => {
      calls.push({ url, body: opts?.body ? JSON.parse(opts.body) : null });
      if (url.startsWith("/api/inbox")) {
        return { snapshot_token: serverToken };
      }
      const body = JSON.parse(opts.body);
      if (body.snapshot_token !== serverToken) {
        throw new Error("409 inbox queue shifted since snapshot");
      }
      serverToken = "snap-after-retry";
      return { decision_id: body.decision_id, snapshot_token: serverToken };
    }
  });

  const payload = JSON.stringify([
    { case_id: "CASE-1", decision_id: "dec_1", kind: "case_propose", risk_tier: "low", option: "admit_case", snapshot_token: "snap-stale" }
  ]);
  await harness.resolveBatch(payload, "approve");

  assert.equal(calls.length, 3);
  assert.equal(calls[0].url, "/api/decisions/resolve");
  assert.equal(calls[0].body.snapshot_token, "snap-stale");
  assert.equal(calls[1].url, "/api/inbox?zone=secure");
  assert.equal(calls[2].url, "/api/decisions/resolve");
  assert.equal(calls[2].body.snapshot_token, "snap-concurrent-2");
  assert.equal(harness.getToasts()[0].opts.level, "success");
});

test("resolveBatch surfaces failure reason in partial/error toast and blocks high-risk kinds in approve mode", async () => {
  const sentIds = [];
  const harness = createResolveBatchHarness({
    requestImpl: async (_url, opts) => {
      const body = JSON.parse(opts.body);
      sentIds.push(body.decision_id);
      if (body.decision_id === "dec_2") {
        throw new Error("403 forbidden for operator");
      }
      return { decision_id: body.decision_id, snapshot_token: "snap-2" };
    }
  });

  const payload = JSON.stringify([
    { case_id: "CASE-1", decision_id: "dec_1", kind: "case_propose", risk_tier: "low", option: "admit_case", snapshot_token: "snap-1" },
    { case_id: "CASE-H", decision_id: "dec_high", kind: "deploy_approve", risk_tier: "high", option: "approve_deploy", snapshot_token: "snap-1" },
    { case_id: "CASE-2", decision_id: "dec_2", kind: "case_propose", risk_tier: "low", option: "admit_case", snapshot_token: "snap-1" }
  ]);
  await harness.resolveBatch(payload, "approve");

  assert.deepEqual(sentIds, ["dec_1", "dec_2"], "high-risk/deploy_approve item must be excluded from batch approve");
  const toasts = harness.getToasts();
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].opts.level, "warning");
  assert.match(toasts[0].msg, /성공 1건, 실패 1건/);
  assert.match(toasts[0].msg, /403 forbidden for operator/);
});

test("Inbox.java uses Host.rerender() for filter/select-all, syncs Lit disabled property, and preserves icon slots via .btn-label", () => {
  const inboxSrc = read("clients/web/ui/inbox-ui/src/main/java/dev/sayaya/nerv/inbox/Inbox.java");
  const cardSrc = read("clients/web/ui/inbox-ui/src/main/java/dev/sayaya/nerv/inbox/InboxDecisionCard.java");

  // Filter chip and select-all click handlers must route through Host.rerender() (drawSnapshot + commitPanels)
  const rerenderMatches = inboxSrc.match(/Host\.rerender\(\);/g) || [];
  assert.ok(rerenderMatches.length >= 2, "Inbox.java must call Host.rerender() in both selectAllBtn and addFilterChip");
  assert.doesNotMatch(
    inboxSrc,
    /addEventListener\("click"[\s\S]{0,400}renderSurface\(/,
    "click handlers must not bypass beginPanels/commitPanels by calling renderSurface directly"
  );

  // Lit md-*-button disabled state must sync both attribute and JS property
  assert.match(inboxSrc, /Js\.asPropertyMap\(approveBtn\)\.set\("disabled",\s*disabled\)/);
  assert.match(inboxSrc, /Js\.asPropertyMap\(deferBtn\)\.set\("disabled",\s*disabled\)/);

  // Button text must update .btn-label span instead of wiping <span slot="icon"> via button.textContent
  assert.match(inboxSrc, /approveLabel\.className\s*=\s*"btn-label"/);
  assert.match(inboxSrc, /deferLabel\.className\s*=\s*"btn-label"/);
  assert.match(inboxSrc, /approveLabel\.textContent\s*=/);
  assert.match(inboxSrc, /deferLabel\.textContent\s*=/);
  assert.doesNotMatch(inboxSrc, /\b(approveBtn|deferBtn|selectAllBtn)\.textContent\s*=/);

  // Batch payload emits canonical "option" key
  assert.match(inboxSrc, /item\.put\("option",\s*new JSONString\(optionId\)\)/);

  // Card checkbox integrates with host.selectedBatchKeys and host.syncBatchToolbar()
  assert.match(cardSrc, /inbox-batch-select/);
  assert.match(cardSrc, /host\.syncBatchToolbar\(\)/);
});

test("shell-ui exposes rerender() and resolveBatch() on NervConsole and Host.java bridge", () => {
  const navSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/05-core-routing-nav.js");
  const bootSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const hostSrc = read("clients/web/ui/nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");

  assert.match(navSrc, /function rerender\(\)/);
  assert.match(navSrc, /drawSnapshot\(lastRenderedDraw,\s*lastRenderedSource,\s*lastRenderedDetail,\s*false\)/);
  assert.match(bootSrc, /\bresolveBatch\b/);
  assert.match(bootSrc, /\brerender\b/);
  assert.match(hostSrc, /public static native void resolveBatch\(String itemsJson,\s*String mode\)/);
  assert.match(hostSrc, /public static native void rerender\(\)/);
});

test("inbox batch triage KO/EN i18n keys are symmetric and console assets include triage styles/symbols", () => {
  const inboxKo = JSON.parse(read("clients/web/ui/inbox-ui/src/main/i18n/language.ko.json"));
  const inboxEn = JSON.parse(read("clients/web/ui/inbox-ui/src/main/i18n/language.en.json"));
  const shellKo = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.ko.json"));
  const shellEn = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.en.json"));

  for (const key of [
    "inbox.triage.toolbarAria",
    "inbox.filter.all",
    "inbox.filter.casePropose",
    "inbox.filter.deployApprove",
    "inbox.filter.handoff",
    "inbox.filter.protectedPaths",
    "inbox.filter.other",
    "inbox.batch.selectAllLowRisk",
    "inbox.batch.clearSelection",
    "inbox.batch.approveSelected",
    "inbox.batch.deferSelected",
    "inbox.batch.selectCard",
    "inbox.batch.selectShort"
  ]) {
    assert.ok(inboxKo[key], `missing ko key: ${key}`);
    assert.ok(inboxEn[key], `missing en key: ${key}`);
  }
  for (const key of ["shell.done.batch_approve", "shell.done.batch_defer", "shell.done.batch_partial"]) {
    assert.ok(shellKo[key], `missing ko key: ${key}`);
    assert.ok(shellEn[key], `missing en key: ${key}`);
  }

  const consoleJs = read("clients/web/ui/shell-ui/src/main/webapp/console.js");
  const consoleCss = read("clients/web/ui/shell-ui/src/main/webapp/console.css");
  assert.match(consoleJs, /async function resolveBatch/);
  assert.match(consoleJs, /function rerender\(\)/);
  assert.match(consoleCss, /\.inbox-triage-toolbar/);
  assert.match(consoleCss, /\.inbox-batch-select/);
});
