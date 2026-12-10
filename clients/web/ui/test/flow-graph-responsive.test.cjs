const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const flowGraphJava = fs.readFileSync(
  path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java"),
  "utf8"
);
const consoleCss = fs.readFileSync(
  path.join(uiRoot, "shell-ui/src/main/webapp/console.css"),
  "utf8"
);

test("FlowGraph switches between horizontal desktop pipeline and vertical mobile layout", () => {
  assert.match(flowGraphJava, /HORIZONTAL_MIN_WIDTH\s*=\s*760;/);
  assert.match(flowGraphJava, /boolean useHorizontal = availW >= HORIZONTAL_MIN_WIDTH && finalRenderedRanks > 1;/);
  assert.match(flowGraphJava, /int sig = \(useHorizontal \? 1 : 0\) \* 10000000 \+ maxPerRow \* 10000 \+ nodeW;/);
  assert.match(flowGraphJava, /useHorizontal\s*\?\s*buildHorizontalSvg\(/);
  assert.match(flowGraphJava, /:\s*buildVerticalSvg\(/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-horizontal"/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-vertical"/);
  assert.match(flowGraphJava, /svg\.appendChild\(renderNodeLayer\(byId,\s*positions,\s*nodeW,\s*nodeH\)\);/);
});

test("console.css allows horizontal FlowGraph SVGs to render at 1:1 scale inside .flow-scroll", () => {
  assert.match(consoleCss, /\.flow-scroll\s*\{[^}]*overflow-x:\s*auto;/);
  assert.match(consoleCss, /\.flow-svg\.flow-horizontal\s*\{\s*max-width:\s*none;\s*\}/);
});
