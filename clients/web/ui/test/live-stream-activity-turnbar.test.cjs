const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const repoRoot = path.resolve(__dirname, "..", "..", "..", "..");
const read = (rel) => fs.readFileSync(path.join(repoRoot, rel), "utf8");

function loadParseLiveRunStream() {
  const src = read("clients/web/ui/shell-ui/src/main/webapp/js/30-agent-dock-core.js");
  const start = src.indexOf("function parseLiveRunStream(");
  const end = src.indexOf("function updateLiveDockMessage(");
  assert.ok(start > 0 && end > start, "parseLiveRunStream must exist in 30-agent-dock-core.js");
  const ctx = {};
  vm.runInNewContext(`${src.slice(start, end)}\nthis.parseLiveRunStream = parseLiveRunStream;`, ctx);
  return ctx.parseLiveRunStream;
}

test("CASE-NERV-737: parseLiveRunStream tracks tool running -> done/fail in-place by call_id and computes turnState", () => {
  const parseLiveRunStream = loadParseLiveRunStream();

  // 1. Mid-turn: tool running
  const mid = parseLiveRunStream([
    "[thinking] 먼저 소스를 확인합니다.",
    `[tool:start] read_file#call_1 | {"path":"server.go"}`,
    `[tool:start] bash#call_2 | {"command":"go test ./..."}`
  ].join("\n"));

  assert.equal(mid.turnState.phase, "tool");
  assert.deepEqual(Array.from(mid.turnState.runningTools), ["read_file", "bash"]);
  assert.equal(mid.turnState.activeToolName, "bash");
  const midToolBlk = mid.blocks.find(b => b.kind === "tool");
  assert.ok(midToolBlk && midToolBlk.items.length === 2);
  assert.equal(midToolBlk.items[0].status, "running");
  assert.equal(midToolBlk.items[1].status, "running");

  // 2. First tool completes with duration & output, second tool fails with error
  const done = parseLiveRunStream([
    "[thinking] 먼저 소스를 확인합니다.",
    `[tool:start] read_file#call_1 | {"path":"server.go"}`,
    `[tool:start] bash#call_2 | {"command":"go test ./..."}`,
    `[tool:done] read_file#call_1 (320ms) => 120 lines`,
    `[tool:fail] bash#call_2 (exit 1) (1.5s) => test failed`,
    `[council] 검증 범위를 좁혀서 재확인하세요`,
    `[harness] protected_paths: 보호 경로 쓰기 차단됨`,
    "수정 완료했습니다."
  ].join("\n"));

  const doneToolBlk = done.blocks.find(b => b.kind === "tool");
  assert.ok(doneToolBlk, "tool block must exist");
  // In-place transitions must NOT duplicate tool rows
  assert.equal(doneToolBlk.items.length, 2);
  assert.equal(doneToolBlk.items[0].name, "read_file");
  assert.equal(doneToolBlk.items[0].status, "done");
  assert.equal(doneToolBlk.items[0].duration, "320ms");
  assert.equal(doneToolBlk.items[0].out, "120 lines");
  assert.match(doneToolBlk.items[0].args, /server\.go/);

  assert.equal(doneToolBlk.items[1].name, "bash");
  assert.equal(doneToolBlk.items[1].status, "fail");
  assert.equal(doneToolBlk.items[1].failed, true);
  assert.equal(doneToolBlk.items[1].duration, "1.5s");
  assert.equal(doneToolBlk.items[1].out, "test failed");

  // Harness & council interventions are preserved in chronological order as dedicated harness blocks
  const harnessBlocks = done.blocks.filter(b => b.kind === "harness");
  assert.equal(harnessBlocks.length, 2);
  assert.equal(harnessBlocks[0].category, "council");
  assert.equal(harnessBlocks[0].text, "검증 범위를 좁혀서 재확인하세요");
  assert.equal(harnessBlocks[1].category, "harness");
  assert.match(harnessBlocks[1].text, /보호 경로 쓰기 차단됨/);

  // Turn state transitions to answering when all tools finished and text arrived
  assert.equal(done.turnState.phase, "answering");
  assert.equal(done.turnState.runningTools.length, 0);
});

test("CASE-NERV-737: Claude tool_result without tool name matches running tool by call_id", () => {
  const parseLiveRunStream = loadParseLiveRunStream();
  const parsed = parseLiveRunStream([
    `[tool:start] Bash#toolu_99 | {"command":"go test ./..."}`,
    `[tool:done] #toolu_99 => ok pkg`
  ].join("\n"));
  const toolBlk = parsed.blocks.find(b => b.kind === "tool");
  assert.equal(toolBlk.items.length, 1);
  assert.equal(toolBlk.items[0].name, "Bash");
  assert.equal(toolBlk.items[0].status, "done");
  assert.equal(toolBlk.items[0].out, "ok pkg");
});

test("CASE-NERV-737: real-time thinking streaming sets phase=thinking and accumulates chunks", () => {
  const parseLiveRunStream = loadParseLiveRunStream();
  const parsed = parseLiveRunStream([
    "[thinking] 첫 번째 가설 검토",
    "[thinking] 두 번째 가설 검증"
  ].join("\n"));
  assert.equal(parsed.turnState.phase, "thinking");
  assert.equal(parsed.thinking, "첫 번째 가설 검토\n두 번째 가설 검증");
  assert.equal(parsed.blocks.length, 1);
  assert.equal(parsed.blocks[0].kind, "thinking");
});

test("CASE-NERV-737: shared renderLiveActivityStream, Turnbar, Harness cards, and /cases/{id} bridge are wired", () => {
  const renderSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/48-agent-dock-render.js");
  const bootSrc = read("clients/web/ui/shell-ui/src/main/webapp/js/50-agent-dock-ui-and-boot.js");
  const hostJava = read("clients/web/ui/nerv-bridge/src/main/java/dev/sayaya/nerv/bridge/Host.java");
  const caseOutJava = read("clients/web/ui/cases-ui/src/main/java/dev/sayaya/nerv/cases/CaseOutputRenderer.java");
  const consoleJs = read("clients/web/ui/shell-ui/src/main/webapp/console.js");
  const consoleCss = read("clients/web/ui/shell-ui/src/main/webapp/console.css");
  const ko = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.ko.json"));
  const en = JSON.parse(read("clients/web/ui/shell-ui/src/main/i18n/language.en.json"));

  assert.match(renderSrc, /function renderTurnProgressBar\(/);
  assert.match(renderSrc, /function renderDockHarnessCard\(/);
  assert.match(renderSrc, /function renderLiveActivityStream\(/);
  assert.match(bootSrc, /renderLiveActivity:\s*renderLiveActivityStream/);
  assert.match(hostJava, /public static native void renderLiveActivity\(/);
  assert.match(caseOutJava, /Host\.renderLiveActivity\(/);
  assert.match(consoleJs, /function renderLiveActivityStream\(/);
  assert.match(consoleCss, /\.nerv-turnbar\s*\{/);
  assert.match(consoleCss, /\.dock-mk\.running\s*\{/);
  assert.match(consoleCss, /\.dock-harness-row\s*\{/);

  for (const key of [
    "dock.turnbar.thinking",
    "dock.turnbar.tool",
    "dock.turnbar.subagent",
    "dock.turnbar.compacting",
    "dock.turnbar.answering"
  ]) {
    assert.ok(ko[key], `missing ko key: ${key}`);
    assert.ok(en[key], `missing en key: ${key}`);
  }
});
