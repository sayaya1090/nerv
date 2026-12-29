'use strict';

// Consolidated static source regression guards for FlowGraph & ReleasePipelineGraph.
// Consolidates:
//   - flow-arrow-alignment.test.cjs
//   - flow-graph-dedup-edges.test.cjs
//   - flow-graph-responsive.test.cjs

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const uiRoot = path.resolve(__dirname, '..');
const flowGraphJava = fs.readFileSync(
  path.join(uiRoot, 'ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java'),
  'utf8'
);
const pipelineGraphJava = fs.readFileSync(
  path.join(uiRoot, 'releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java'),
  'utf8'
);

test('FlowGraph aligns downward and bypass edge tangents with arrowhead markers', () => {
  assert.match(flowGraphJava, /double bendX = Math\.abs\(spanX\) > spanY \* 1\.1 \? spanX \* 0\.22 : 0;/);
  assert.match(flowGraphJava, /round\(x2 - bendX\)/);
  assert.match(flowGraphJava, /" Q " \+ round\(sideX\)/);
  assert.match(flowGraphJava, /m\.setAttribute\("orient",\s*"auto"\);/);
});

test('ReleasePipelineGraph caps horizontal control offset and blends vertical slope to prevent twisted arrowheads', () => {
  assert.match(pipelineGraphJava, /double dx = Math\.min\(spanX \* 0\.55,\s*Math\.max\(14,\s*spanX \* 0\.45\)\);/);
  assert.match(pipelineGraphJava, /double bendY = Math\.abs\(spanY\) > spanX \* 1\.1 \? spanY \* 0\.22 : 0;/);
  assert.match(pipelineGraphJava, /marker\.setAttribute\("orient",\s*"auto"\);/);
});

test('CASE-243: ReleasePipelineGraph deduplicates bidirectional feedback->issue and case/issue->release edges', () => {
  assert.match(pipelineGraphJava, /Set<String> seenEdges = new LinkedHashSet<>\(\);/);
  assert.match(pipelineGraphJava, /addUniqueEdge\(edges, seenEdges, fid, "iss:" \+ linkedIss/);
  assert.match(pipelineGraphJava, /addUniqueEdge\(edges, seenEdges, "fb:" \+ fref\.isString\(\)\.stringValue\(\), nid/);
  assert.match(pipelineGraphJava, /private static void addUniqueEdge\(/);
});

test('CASE-243: FlowGraph deduplicates identical (fromId, toId) edges before layout and SVG rendering', () => {
  assert.match(
    flowGraphJava,
    /Set<String> seenEdgeKeys = new LinkedHashSet<>\(\);[\s\S]*?if \(seenEdgeKeys\.add\(e\.fromId \+ "\\u0000" \+ e\.toId\)\) \{\s*edges\.add\(e\);\s*\}/
  );
});

test('CASE-NERV-250: ReleasePipelineGraph omits redundant issue->release direct edge when issue already routes via visible case', () => {
  assert.match(pipelineGraphJava, /Map<String, String> issueVisibleCase = new LinkedHashMap<>\(\);/);
  assert.match(pipelineGraphJava, /issueVisibleCase\.put\(iid, activeCase\);/);
  assert.match(
    pipelineGraphJava,
    /for \(JSONValue iref : values\(r, "included_issues"\)\) \{[\s\S]*?String viaCase = issueVisibleCase\.get\(iid\);[\s\S]*?if \(viaCase != null && hasEdge\(seenEdges, "case:" \+ viaCase, nid\)\) \{\s*continue;\s*\}[\s\S]*?addUniqueEdge\(edges, seenEdges, "iss:" \+ iid, nid, "normal", ""\);/
  );
  assert.match(pipelineGraphJava, /private static boolean hasEdge\(Set<String> seenEdges, String from, String to\)/);
});

test('FlowGraph switches between horizontal desktop pipeline and vertical mobile layout', () => {
  assert.match(flowGraphJava, /HORIZONTAL_MIN_WIDTH\s*=\s*760;/);
  assert.match(flowGraphJava, /boolean useHorizontal = availW >= HORIZONTAL_MIN_WIDTH && finalRenderedRanks > 1;/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-horizontal"/);
  assert.match(flowGraphJava, /createSvgShell\(heading,\s*"flow-vertical"/);
});

test('CASE-NERV-820: FlowGraph responsive horizontal/vertical layout and overflowX are verified in real Chromium Playwright E2E', () => {
  const e2e = fs.readFileSync(path.join(uiRoot, 'test/e2e-console-regressions.cjs'), 'utf8');
  assert.match(e2e, /FlowGraph should render horizontal on 1440px desktop/);
  assert.match(e2e, /FlowGraph should switch to flow-vertical on 375px mobile/);
  assert.match(e2e, /\.flow-scroll must allow horizontal scrolling/);
});
