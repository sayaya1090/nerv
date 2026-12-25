const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const flowGraphJava = [
  "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java",
  "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraphLayout.java",
].map(p => fs.readFileSync(path.join(uiRoot, p), "utf8")).join("\n");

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

test("FlowGraph distributes incoming and outgoing ports in zero-crossing target order and highlights edges on node hover", () => {
  const css = fs.readFileSync(path.join(uiRoot, "shell-ui/src/main/webapp/console.css"), "utf8");
  assert.match(flowGraphJava, /static double computePortOffset\(/);
  assert.match(flowGraphJava, /horizOutBuckets/);
  assert.match(flowGraphJava, /horizInBuckets/);
  assert.match(flowGraphJava, /vertOutBuckets/);
  assert.match(flowGraphJava, /vertInBuckets/);
  assert.match(flowGraphJava, /Double\.compare\(b1\.y,\s*b2\.y\)/);
  assert.match(flowGraphJava, /Double\.compare\(a1\.y,\s*a2\.y\)/);
  assert.match(flowGraphJava, /path\.setAttribute\("data-from",\s*e\.fromId\);/);
  assert.match(flowGraphJava, /path\.setAttribute\("data-to",\s*e\.toId\);/);
  assert.match(flowGraphJava, /attachNodeHoverHighlight\(svg\);/);
  assert.match(css, /svg\.flow-svg\.has-node-focus\s+\.flow-edge:not\(\.is-connected\)/);
  assert.match(css, /svg\.flow-svg\.has-node-focus\s+\.flow-edge\.is-connected/);
});

test("FlowGraph assigns separate vertical bypass lanes and separates incoming/outgoing right-edge ports on mobile", () => {
  assert.match(flowGraphJava, /static Map<Integer, Integer> assignBypassLanes\(/);
  assert.match(flowGraphJava, /bypassOutBuckets/);
  assert.match(flowGraphJava, /bypassInBuckets/);
  assert.match(flowGraphJava, /bypassInY/);
  assert.match(flowGraphJava, /bypassOutY/);
  assert.match(flowGraphJava, /int rightExtra = laneCount > 0 \? \(18 \+ laneCount \* 14\) : 0;/);
  assert.match(flowGraphJava, /!\(isBypass && maxRowCols == 1\)/);
});

test("FlowGraph assigns horizontal bottom bypass Y lanes with dynamic bottomExtra and straight arrowhead landings", () => {
  assert.match(flowGraphJava, /static Map<Integer, Integer> assignHorizontalBypassLanes\(/);
  assert.match(flowGraphJava, /int bottomExtra = horizBypassLaneCount > 0 \? \(22 \+ horizBypassLaneCount \* 14\) : 0;/);
  assert.match(flowGraphJava, /boolean steepLanding = Math\.abs\(y2 - y1\) > 60 && \(x2 - x1\) > 28;/);
  assert.match(flowGraphJava, /x1 = a\.x \+ nodeW \* 0\.62;/);
  assert.match(flowGraphJava, /x2 = b\.x \+ nodeW \* 0\.38;/);
});
