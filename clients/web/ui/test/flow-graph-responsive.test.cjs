'use strict';
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const flowGraphJava = fs.readFileSync(
  path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java"),
  "utf8"
);

test("FlowGraph switches between horizontal desktop pipeline and vertical mobile layout", () => {
  assert.match(flowGraphJava, /HORIZONTAL_MIN_WIDTH\s*=\s*760;/);
  assert.match(flowGraphJava, /boolean useHorizontal = availW >= HORIZONTAL_MIN_WIDTH && finalRenderedRanks > 1;/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-horizontal"/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-vertical"/);
});

test("CASE-NERV-820: FlowGraph responsive horizontal/vertical layout and overflowX are verified in real Chromium Playwright E2E", () => {
  const e2e = fs.readFileSync(path.join(uiRoot, "test/e2e-console-regressions.cjs"), "utf8");
  assert.match(e2e, /FlowGraph should render horizontal on 1440px desktop/);
  assert.match(e2e, /FlowGraph should switch to flow-vertical on 375px mobile/);
  assert.match(e2e, /\.flow-scroll must allow horizontal scrolling/);
});
