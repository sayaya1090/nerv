const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "..", "..", "..", "..");
const read = (rel) => fs.readFileSync(path.join(repoRoot, rel), "utf8");

function makeBtn() {
  const handlers = {};
  return {
    textContent: "",
    open: false,
    show() { this.open = true; },
    close() { this.open = false; },
    addEventListener(ev, fn) { (handlers[ev] ||= []).push(fn); },
    click() { for (const fn of (handlers.click || [])) fn(); }
  };
}

test("CASE-NERV-739: openStopTurnDialog populates companion, active phase, elapsed time and gates interruption on confirm", () => {
  const src = read("clients/web/ui/shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const start = src.indexOf("let stopTurnConfirmHandler = null;");
  const end = src.indexOf("function confirmStopDockMessage(");
  assert.ok(start > 0 && end > start, "openStopTurnDialog must exist in 50-agent-dock-ui-and-boot.js");

  const els = {
    "stop-turn-dialog": makeBtn(),
    "stop-turn-cancel": makeBtn(),
    "stop-turn-confirm": makeBtn(),
    "stop-turn-seat": { textContent: "" },
    "stop-turn-phase": { textContent: "" },
    "stop-turn-elapsed": { textContent: "" }
  };
  const ctx = {
    $: (id) => els[id] || null,
    dockSeatId: "seat-1",
    t: (_k, fb, vars) => {
      let out = fb;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) out = out.replace(new RegExp("\\{" + k + "\\}", "g"), String(v));
      }
      return out;
    },
    formatElapsedDuration: () => "18s"
  };
  vm.runInNewContext(
    `${src.slice(start, end)}
    this.openStopTurnDialog = openStopTurnDialog;
    this.describeTurnPhaseForStop = describeTurnPhaseForStop;`,
    ctx
  );

  let confirmed = 0;
  const phase = ctx.describeTurnPhaseForStop({ phase: "tool", activeToolName: "bash", runningTools: ["bash"] });
  assert.match(phase, /bash/);

  ctx.openStopTurnDialog({
    seatLabel: "CASE-739 · Gemini 4 Neon",
    phase,
    startedAt: new Date().toISOString(),
    onConfirm: () => { confirmed++; }
  });
  assert.equal(els["stop-turn-dialog"].open, true);
  assert.equal(els["stop-turn-seat"].textContent, "CASE-739 · Gemini 4 Neon");
  assert.equal(els["stop-turn-phase"].textContent, phase);
  assert.equal(els["stop-turn-elapsed"].textContent, "18s");

  // Cancel must NOT trigger onConfirm
  els["stop-turn-cancel"].click();
  assert.equal(els["stop-turn-dialog"].open, false);
  assert.equal(confirmed, 0);

  // Confirm MUST trigger onConfirm once
  ctx.openStopTurnDialog({
    seatLabel: "Gemini 4 Neon",
    phase: "생각 중",
    startedAt: new Date().toISOString(),
    onConfirm: () => { confirmed++; }
  });
  els["stop-turn-confirm"].click();
  assert.equal(els["stop-turn-dialog"].open, false);
  assert.equal(confirmed, 1);
});

test("CASE-NERV-739: StopDialog markup, /api/runs/{id}/interrupt & /steer, STEER badge, /cases/{id} Stop button, and KO/EN i18n are wired", () => {
  const html = read("clients/web/ui/shell-ui/src/main/webapp/index.html");
  const renderJs = read("clients/web/ui/shell-ui/src/main/webapp/js/48-agent-dock-render.js");
  const bootJs = read("clients/web/ui/shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const hostJava = read("clients/web/ui/nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  const outJava = read("clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseOutputRenderer.java");
  const consoleJs = read("clients/web/ui/shell-ui/src/main/webapp/console.js");
  const consoleCss = read("clients/web/ui/shell-ui/src/main/webapp/console.css");
  const shellKo = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.ko.json"));
  const shellEn = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.en.json"));
  const casesKo = JSON.parse(read("clients/web/ui/cases-ui/src/main/i18n/language.ko.json"));
  const casesEn = JSON.parse(read("clients/web/ui/cases-ui/src/main/i18n/language.en.json"));

  assert.match(html, /id="stop-turn-dialog"/);
  assert.match(html, /id="stop-turn-seat"/);
  assert.match(html, /id="stop-turn-phase"/);
  assert.match(html, /id="stop-turn-elapsed"/);
  assert.match(html, /id="stop-turn-confirm"/);
  assert.match(renderJs, /dock-steer-badge/);
  assert.match(renderJs, /confirmStopDockMessage\(/);
  assert.match(bootJs, /\/api\/runs\/"\s*\+\s*encodeURIComponent\([^)]+\)\s*\+\s*"\/interrupt/);
  assert.match(bootJs, /\/api\/runs\/"\s*\+\s*encodeURIComponent\([^)]+\)\s*\+\s*"\/steer/);
  assert.match(bootJs, /requestStopRun/);
  assert.match(hostJava, /public static native void requestStopRun\(/);
  assert.match(outJava, /case-live-stop-btn/);
  assert.match(outJava, /(?:Host|[A-Z][A-Za-z]+\.currentGateway)\.requestStopRun\(/);
  assert.match(consoleJs, /function openStopTurnDialog\(/);
  assert.match(consoleCss, /\.dock-steer-badge\s*\{/);
  assert.match(consoleCss, /\.case-live-stop-btn\s*\{/);

  for (const key of [
    "dock.stopDialog.title",
    "dock.stopDialog.desc",
    "dock.stopDialog.seat",
    "dock.stopDialog.phase",
    "dock.stopDialog.elapsed",
    "dock.stopDialog.confirm",
    "dock.stopDialog.phaseRunning"
  ]) {
    assert.ok(shellKo[key], `missing shell ko key: ${key}`);
    assert.ok(shellEn[key], `missing shell en key: ${key}`);
  }
  assert.ok(casesKo["cases.stopRun"]);
  assert.ok(casesEn["cases.stopRun"]);
});
