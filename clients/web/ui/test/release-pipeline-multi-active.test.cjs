'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const releasesJavaPath = path.resolve(
  __dirname,
  '../releases-ui/src/main/java/dev/sayaya/nerv/releases/Releases.java',
);
const graphJavaPath = path.resolve(
  __dirname,
  '../releases-ui/src/main/java/dev/sayaya/nerv/releases/ReleasePipelineGraph.java',
);

test('CASE-NERV-775: Releases.java prioritizes selected release and unlocked release over upstream-blocked newer release', () => {
  const src = fs.readFileSync(releasesJavaPath, 'utf8');
  assert.match(src, /String firstActiveStageForRelease\(JSONObject rel\)/);
  assert.match(src, /!isStageReleased\(rel, tid\)/);
  assert.match(src, /String stageId = firstActiveStageForRelease\(rel\);/);
  assert.match(
    src,
    /JSONObject findFirstPendingForStage\(List<JSONObject> rows, String stageId, Set<String> archivedIds, JSONObject stageProj, String preferredReleaseId\)/,
  );
  assert.match(src, /pendingUpstreamStages\(r, stageId, stageProj\)\.isEmpty\(\)/);
});

test('CASE-NERV-775: ReleasePipelineGraph.java passes stageProj and selectedGraphReleaseId to pipeline nodes and top CTA banner', () => {
  const src = fs.readFileSync(graphJavaPath, 'utf8');
  assert.match(
    src,
    /host\.findFirstPendingForStage\(rows, pid, archivedIds, proj, host\.selectedGraphReleaseId\)/,
  );
  assert.match(
    src,
    /host\.findFirstPendingForStage\(pRows, pid, archivedIds, proj, host\.selectedGraphReleaseId\)/,
  );
  assert.doesNotMatch(src, /host\.selectGraphRelease\(/);
  assert.match(src, /host\.findReleaseRowById\(selRows, scope\)/);
  assert.match(src, /if \(!scope\.isEmpty\(\) && !scope\.equals\(arId\)\) continue;/);
  assert.match(src, /host\.selectedGraphStage,\s*host\.selectedGraphReleaseId,\s*new ArrayList<>\(archivedIds\)/);
});
