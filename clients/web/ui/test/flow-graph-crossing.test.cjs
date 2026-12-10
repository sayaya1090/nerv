const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const flowGraphJava = fs.readFileSync(
  path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java"),
  "utf8"
);

test("FlowGraph invokes orderRanksToMinimizeCrossings before layout", () => {
  assert.match(flowGraphJava, /orderRanksToMinimizeCrossings\(ranks,\s*maxRank,\s*edges\);/);
  assert.match(flowGraphJava, /static void orderRanksToMinimizeCrossings\(/);
  assert.match(flowGraphJava, /sortRankByBarycenter\(/);
  assert.match(flowGraphJava, /localRankCrossings\(/);
  assert.match(flowGraphJava, /static int countTotalCrossings\(/);
});

test("FlowGraph clusters connected components, places orphan nodes last, and sweeps forward/backward", () => {
  assert.match(flowGraphJava, /if \(ac != bc\) return ac \? -1 : 1;/);
  assert.match(flowGraphJava, /for \(int pass = 0; pass < 6; pass\+\+\)/);
  assert.match(flowGraphJava, /for \(int r = 1; r <= maxRank; r\+\+\)/);
  assert.match(flowGraphJava, /for \(int r = maxRank - 1; r >= 0; r--\)/);
});
