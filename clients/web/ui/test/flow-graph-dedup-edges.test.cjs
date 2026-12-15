const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.resolve(__dirname, '..', '..', '..', '..');
const pipelineGraphPath = path.join(
    root,
    'clients/web/ui/releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java'
);
const flowGraphPath = path.join(
    root,
    'clients/web/ui/ui-components/src/main/java/dev/sayaya/nerv/components/FlowGraph.java'
);

test('CASE-243: ReleasePipelineGraph deduplicates bidirectional feedback->issue and case/issue->release edges', () => {
    const src = fs.readFileSync(pipelineGraphPath, 'utf8');
    assert.match(src, /Set<String> seenEdges = new LinkedHashSet<>\(\);/);
    assert.match(src, /addUniqueEdge\(edges, seenEdges, fid, "iss:" \+ linkedIss/);
    assert.match(src, /addUniqueEdge\(edges, seenEdges, "fb:" \+ fref\.isString\(\)\.stringValue\(\), nid/);
    assert.match(src, /private static void addUniqueEdge\(/);
});

test('CASE-243: FlowGraph deduplicates identical (fromId, toId) edges before layout and SVG rendering', () => {
    const src = fs.readFileSync(flowGraphPath, 'utf8');
    assert.match(
        src,
        /Set<String> seenEdgeKeys = new LinkedHashSet<>\(\);[\s\S]*?if \(seenEdgeKeys\.add\(e\.fromId \+ "\\u0000" \+ e\.toId\)\) \{\s*edges\.add\(e\);\s*\}/
    );
});
