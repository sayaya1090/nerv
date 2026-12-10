const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

const uiRoot = path.resolve(__dirname, "..");
const flowGraphJava = fs.readFileSync(
  path.join(uiRoot, "ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java"),
  "utf8"
);
const pipelineGraphJava = fs.readFileSync(
  path.join(uiRoot, "releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java"),
  "utf8"
);

test("FlowGraph aligns downward and bypass edge tangents with arrowhead markers", () => {
  assert.match(flowGraphJava, /double bendX = Math\.abs\(spanX\) > spanY \* 1\.1 \? spanX \* 0\.22 : 0;/);
  assert.match(flowGraphJava, /round\(x2 - bendX\)/);
  assert.match(flowGraphJava, /" Q " \+ round\(sideX\)/);
  assert.match(flowGraphJava, /m\.setAttribute\("orient",\s*"auto"\);/);
});

test("ReleasePipelineGraph caps horizontal control offset and blends vertical slope to prevent twisted arrowheads", () => {
  assert.match(pipelineGraphJava, /double dx = Math\.min\(spanX \* 0\.55,\s*Math\.max\(14,\s*spanX \* 0\.45\)\);/);
  assert.match(pipelineGraphJava, /double bendY = Math\.abs\(spanY\) > spanX \* 1\.1 \? spanY \* 0\.22 : 0;/);
  assert.match(pipelineGraphJava, /marker\.setAttribute\("orient",\s*"auto"\);/);
});
